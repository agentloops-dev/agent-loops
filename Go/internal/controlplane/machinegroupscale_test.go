package controlplane

import (
	"context"
	"fmt"
	"os"
	"strconv"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/agentloops-dev/agent-loops/Go/internal/controllink"
	"github.com/agentloops-dev/agent-loops/Go/internal/controlplane/records"
	"github.com/agentloops-dev/agent-loops/Go/internal/controlplane/store"
	"github.com/agentloops-dev/agent-loops/Go/wire"
)

// The scale review of machine groups (#8120, stage 8 of epic #6840): how many provider
// calls and store reads each data path makes at the volumes of the data model, so a
// change that makes one of them grow faster than the groups or the members fails here.

// groupCountingStore counts the reads and writes of the machine group records.
type groupCountingStore struct {
	store.Store
	mu                  sync.Mutex
	gets, puts          int
	readBytes, putBytes int
}

func (c *groupCountingStore) Get(ctx context.Context, key string) (*store.Object, error) {
	object, err := c.Store.Get(ctx, key)
	if strings.Contains(key, "machine-group") {
		c.mu.Lock()
		c.gets++
		if object != nil {
			c.readBytes += len(object.Data)
		}
		c.mu.Unlock()
	}
	return object, err
}

func (c *groupCountingStore) Put(ctx context.Context, key string, data []byte, when store.Condition) (string, error) {
	if strings.Contains(key, "machine-group") {
		c.mu.Lock()
		c.puts++
		c.putBytes += len(data)
		c.mu.Unlock()
	}
	return c.Store.Put(ctx, key, data, when)
}

func (c *groupCountingStore) reset() {
	c.mu.Lock()
	defer c.mu.Unlock()
	c.gets, c.puts, c.readBytes, c.putBytes = 0, 0, 0, 0
}

func (c *groupCountingStore) counts() (gets, puts, readBytes, putBytes int) {
	c.mu.Lock()
	defer c.mu.Unlock()
	return c.gets, c.puts, c.readBytes, c.putBytes
}

// countingPools counts the provider calls of fakeGroupPools.
type countingPools struct {
	*fakeGroupPools
	mu             sync.Mutex
	lists, members int
}

func (c *countingPools) ListGroups(ctx context.Context, person string, provider wire.ProviderID, cursor string) (wire.ProviderGroupsPage, error) {
	c.mu.Lock()
	c.lists++
	c.mu.Unlock()
	return c.fakeGroupPools.ListGroups(ctx, person, provider, cursor)
}

func (c *countingPools) ListGroupMembers(ctx context.Context, owner string, provider wire.ProviderID, pool, cursor string) (wire.ProviderGroupMembersPage, error) {
	c.mu.Lock()
	c.members++
	c.mu.Unlock()
	return c.fakeGroupPools.ListGroupMembers(ctx, owner, provider, pool, cursor)
}

func (c *countingPools) reset() {
	c.mu.Lock()
	defer c.mu.Unlock()
	c.lists, c.members = 0, 0
}

// scalePlane is a control plane whose machine groups are on a folder store, as a real one
// keeps them, with groups pools of members each.
func scalePlane(t *testing.T, groups, members int) (*plane, *groupCountingStore, *countingPools) {
	t.Helper()
	p := startPlane(t, store.NewMemory(), controllink.NewPrivateKey())
	counted := &groupCountingStore{Store: store.NewFolder(t.TempDir())}
	p.s.machineGroups = records.NewMachineGroups(counted)
	fake := newFakePools()
	fake.pools = nil
	for g := range groups {
		pool := fmt.Sprintf("pool-%02d", g)
		fake.pools = append(fake.pools, wire.ProviderMachineGroup{ID: pool, Name: "pool " + pool, State: "active"})
		ids := make([]string, 0, members)
		for m := range members {
			ids = append(ids, strconv.Itoa(100000+g*1000+m))
		}
		fake.set(pool, ids...)
	}
	pools := &countingPools{fakeGroupPools: fake}
	p.s.groupSource = pools
	for g := range groups {
		_, err := p.s.methods.registerMachineGroup(t.Context(), wire.MachineGroupRegister{Provider: "do",
			ProviderGroup: fmt.Sprintf("pool-%02d", g), Environment: wire.MachineEnvironmentStaging}, "alex")
		must(t, err)
	}
	return p, counted, pools
}

func TestMachineGroupScaleSync(t *testing.T) {
	sizes := []struct{ groups, members int }{{5, 50}, {10, 200}, {20, 500}}
	if os.Getenv("AGENTS_RUN_PERF") == "" {
		sizes = sizes[:2]
	}
	for _, size := range sizes {
		t.Run(fmt.Sprintf("%dx%d", size.groups, size.members), func(t *testing.T) {
			p, counted, pools := scalePlane(t, size.groups, size.members)
			counted.reset()
			pools.reset()
			start := time.Now()
			p.s.syncAllMachineGroups(t.Context())
			took := time.Since(start)
			gets, puts, readBytes, putBytes := counted.counts()
			t.Logf("one list of %d groups of %d: %d pool lists, %d member lists; %d store reads (%d KiB), %d writes (%d KiB); %v",
				size.groups, size.members, pools.lists, pools.members, gets, readBytes>>10, puts, putBytes>>10, took)
			if pools.lists != 1 || pools.members != size.groups {
				t.Errorf("provider calls: %d pool lists and %d member lists, want 1 and %d", pools.lists, pools.members, size.groups)
			}
			// Each group: its own read and write, the index, and the other groups once.
			if most := 8 * size.groups; gets > most {
				t.Errorf("%d store reads for one list of %d groups, want at most %d: the reads grow with the square of the groups", gets, size.groups, most)
			}
		})
	}
}

func TestMachineGroupScaleInstall(t *testing.T) {
	// The members' install steps are written in batches (#8126): the group's writes and
	// reads grow with the time the install takes, not with each member's step.
	sizes := []int{100, 500}
	if os.Getenv("AGENTS_RUN_PERF") == "" {
		sizes = sizes[:1]
	}
	for _, members := range sizes {
		t.Run(strconv.Itoa(members), func(t *testing.T) {
			p, counted, _ := scalePlane(t, 1, members)
			installer := &countingInstaller{}
			p.s.groupInstaller = installer
			batch := 50 * time.Millisecond
			p.s.groupInstallBatch = batch
			groups, err := p.s.machineGroups.List(t.Context())
			must(t, err)
			group := groups[0]
			uncounted := records.NewMachineGroups(counted.Store)
			counted.reset()
			start := time.Now()
			_, err = p.s.methods.approveMachineGroupInstall(t.Context(), wire.MachineGroupApproveInstall{ID: group.ID, Rev: group.Rev,
				SSH: wire.MachineGroupSSH{User: "root"}}, "alex")
			must(t, err)
			for done := false; !done; {
				if time.Since(start) > 2*time.Minute {
					t.Fatal("the installs never all ended")
				}
				time.Sleep(20 * time.Millisecond)
				now, err := uncounted.Get(t.Context(), group.ID)
				must(t, err)
				done = true
				for _, member := range now.Members {
					done = done && installState(&member) == memberInstallInstalled
				}
			}
			took := time.Since(start)
			gets, puts, readBytes, putBytes := counted.counts()
			t.Logf("install on %d members: %d installs; %d store reads (%d KiB), %d writes (%d KiB); %v",
				members, installer.count(), gets, readBytes>>10, puts, putBytes>>10, took)
			if installer.count() != members {
				t.Errorf("%d installs, want %d", installer.count(), members)
			}
			// The approval, its queue, and one batch in each batch time; the reads of a
			// write and of the view in each.
			batches := int(took/batch) + 1
			if most := 2 + batches; puts > most {
				t.Errorf("%d writes in %v, want at most %d: each member's step writes the group", puts, took, most)
			}
			if most := 6 + 6*batches; gets > most {
				t.Errorf("%d reads in %v, want at most %d: each member's step reads the group", gets, took, most)
			}
		})
	}
}

// countingInstaller installs at once, and joins nothing.
type countingInstaller struct {
	mu    sync.Mutex
	calls int
}

func (c *countingInstaller) GroupCarrier(wire.ProviderID) string { return "carrier" }

func (c *countingInstaller) InstallGroupMember(context.Context, string, wire.ProviderID, string, string, string, bool) error {
	c.mu.Lock()
	defer c.mu.Unlock()
	c.calls++
	return nil
}

func (c *countingInstaller) count() int {
	c.mu.Lock()
	defer c.mu.Unlock()
	return c.calls
}
