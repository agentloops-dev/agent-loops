package controlplane

// The observability walk (#3417): a scratch control plane sends to real tools that
// Go/internal/controlplane/walk/observability starts in containers. The report figures go to an OpenTelemetry
// Collector with Prometheus behind it, and the read API is left up for Grafana's
// Infinity source to read. It runs only when walk.sh sets AGENTS_WALK_OBSERVABILITY to
// its folder; the checks of what arrived are walk.sh's.

import (
	"context"
	"encoding/json"
	"os"
	"path/filepath"
	"strconv"
	"testing"
	"time"

	"github.com/agentloops-dev/agent-loops/Go/internal/controllink"
	"github.com/agentloops-dev/agent-loops/Go/internal/controlplane/store"
	"github.com/agentloops-dev/agent-loops/Go/wire"
)

func TestWalkObservability(t *testing.T) {
	folder := os.Getenv("AGENTS_WALK_OBSERVABILITY")
	if folder == "" {
		t.Skip("AGENTS_WALK_OBSERVABILITY is not set: walk.sh runs this")
	}
	env := func(name, otherwise string) string {
		if v := os.Getenv(name); v != "" {
			return v
		}
		return otherwise
	}
	// The plane is "walk" on the tools' network, so Grafana can reach the read API; its
	// own address stays loopback, which is all a code may name over http.
	keeper := withKeeper(newKeeperKey())
	port := ""
	p := startPlaneWith(t, store.NewMemory(), controllink.NewPrivateKey(), func(c *Config) {
		keeper(c)
		c.Bind, port = "0.0.0.0", itoa(c.Port)
	})
	_, admin := p.client("Walk window")
	host := p.host("WALK-MAC")

	sendUsage(t, p, host.member.Host,
		wire.UsageRollupRow{Folder: "walk", Runtime: "claude", Cost: map[string]float64{"USD": 2.5}, InputTokens: 1200,
			OutputTokens: 300, Turns: 4, WorkingSeconds: 90},
		wire.UsageRollupRow{Folder: "walk", Runtime: "codex", Cost: map[string]float64{"USD": 0.75}, InputTokens: 400,
			OutputTokens: 100, Turns: 2, WorkingSeconds: 30})
	p.s.ExportOTLP(OTLPConfig{Endpoint: env("WALK_OTLP", "http://collector:4318/v1/metrics"), Every: time.Hour})
	if err := p.s.sendOTLP(context.Background(), p.s.otlp, time.Now()); err != nil {
		t.Fatalf("OTLP: %v", err)
	}

	var made wire.ReadTokenMade
	must(t, json.Unmarshal(call(t, admin, "", "readApi/make", wire.ReadTokenMake{Name: "Grafana"}), &made))
	var listed wire.ReadAPI
	must(t, json.Unmarshal(call(t, admin, "", "readApi/list", wire.Empty{}), &listed))
	t.Logf("read API: %s", mustMarshal(listed))
	out, _ := json.Marshal(map[string]string{"url": "http://" + env("WALK_PLANE_HOST", "walk") + ":" + port,
		"made": made.URL, "token": made.Value, "tokenId": made.Token.ID})
	if err := os.WriteFile(filepath.Join(folder, "plane.json"), out, 0o600); err != nil {
		t.Fatal(err)
	}

	// walk.sh reads the tools, then revokes the token by writing revoke, and the plane
	// waits for done.
	stay, _ := strconv.Atoi(env("WALK_MINUTES", "10"))
	deadline := time.Now().Add(time.Duration(stay) * time.Minute)
	revoked := false
	for time.Now().Before(deadline) {
		if _, err := os.Stat(filepath.Join(folder, "done")); err == nil {
			return
		}
		if _, err := os.Stat(filepath.Join(folder, "revoke")); err == nil && !revoked {
			call(t, admin, "", "readApi/revoke", wire.ReadTokenRevoke{ID: made.Token.ID})
			must(t, os.WriteFile(filepath.Join(folder, "revoked"), nil, 0o600)) //nolint:gosec // G703: the walk's own folder, from its own variable
			revoked = true
		}
		time.Sleep(500 * time.Millisecond)
	}
}
