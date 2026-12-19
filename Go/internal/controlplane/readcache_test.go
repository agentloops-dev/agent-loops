package controlplane

import (
	"context"
	"encoding/json"
	"fmt"
	"strconv"
	"sync/atomic"
	"testing"
	"time"

	"github.com/agentloops-dev/agent-loops/Go/internal/controllink"
	"github.com/agentloops-dev/agent-loops/Go/internal/controlplane/store"
	"github.com/agentloops-dev/agent-loops/Go/wire"
)

// getCounting counts the reads of a store.
type getCounting struct {
	store.Store
	gets atomic.Int64
}

func (g *getCounting) Get(ctx context.Context, key string) (*store.Object, error) {
	g.gets.Add(1)
	return g.Store.Get(ctx, key)
}

// #2054, #2056: a key is read from the store once until its tag moves, and a key the
// store no longer lists is let go.
func TestStoreReadsAreReadOnceByTag(t *testing.T) {
	t.Parallel()
	ctx := context.Background()
	st := &getCounting{Store: store.NewMemory()}
	for i := range 30 {
		if _, err := st.Put(ctx, fmt.Sprintf("v1/x/%02d.json", i), []byte(strconv.Itoa(i)), store.Always); err != nil {
			t.Fatal(err)
		}
	}
	var c readCache
	readAll := func() [][]byte {
		keys, _ := st.List(ctx, "v1/x/")
		out, err := c.read(ctx, st, "v1/x/", keys, keys)
		if err != nil {
			t.Fatal(err)
		}
		return out
	}
	if got := readAll(); len(got) != 30 || string(got[7]) != "7" || st.gets.Load() != 30 {
		t.Fatalf("%d reads", st.gets.Load())
	}
	readAll()
	if st.gets.Load() != 30 {
		t.Fatalf("read again: %d", st.gets.Load())
	}
	if _, err := st.Put(ctx, "v1/x/07.json", []byte("seven"), store.Always); err != nil {
		t.Fatal(err)
	}
	must(t, st.Delete(ctx, "v1/x/08.json"))
	if got := readAll(); string(got[7]) != "seven" || st.gets.Load() != 31 {
		t.Fatalf("%q, %d reads", got[7], st.gets.Load())
	}
	if len(c.held) != 29 {
		t.Fatalf("%d held", len(c.held))
	}
	// #3650: the bytes held are counted, as the keys are.
	sum := 0
	for _, held := range c.held {
		sum += len(held.data)
	}
	if c.bytes != sum {
		t.Fatalf("%d bytes counted, %d held", c.bytes, sum)
	}
}

// #2056: past the most claims read in a week, the newest are counted, not the oldest. The
// bound is 40 here, not mostRunsRead: 5000 reads through the store took more than the
// call's 10 s on a loaded runner with -race (#7061).
func TestTeamWorkflowsCountsTheNewestRuns(t *testing.T) {
	t.Parallel()
	const most = 40
	p := startPlaneWith(t, store.NewMemory(), controllink.NewPrivateKey(), func(c *Config) {
		c.ProviderHome, c.runsRead = t.TempDir(), most
	})
	_, admin := p.client("Alex's Mac")
	var made wire.BotMade
	var platform wire.Group
	must(t, json.Unmarshal(call(t, admin, "", "groups/set", wire.GroupSet{Name: "Platform"}), &platform))
	must(t, json.Unmarshal(call(t, admin, "", "bots/make", wire.BotMake{Name: "review-bot", Group: platform.ID}), &made))
	host := p.botMachine(admin, made.User, "MACHINE-B1").member.Host

	ctx := context.Background()
	now := time.Now()
	old := now.Add(-3 * 24 * time.Hour)
	for i := range most {
		if _, err := p.s.claimRun(ctx, host, wire.WorkflowClaim{Workflow: "old", Trigger: strconv.Itoa(i)}, old); err != nil {
			t.Fatal(err)
		}
	}
	for i := range 3 {
		if _, err := p.s.claimRun(ctx, host, wire.WorkflowClaim{Workflow: "new", Trigger: strconv.Itoa(i)}, now); err != nil {
			t.Fatal(err)
		}
	}
	var board wire.TeamWorkflows
	raw := call(t, admin, "", "console/teamWorkflows", map[string]any{})
	must(t, json.Unmarshal(raw, &board))
	runs := map[string]int64{}
	for _, b := range board.Bots {
		for _, w := range b.Workflows {
			runs[w.Workflow] = w.Runs
		}
	}
	if runs["new"] != 3 || runs["old"] != most-3 {
		t.Fatalf("%v", runs)
	}
}
