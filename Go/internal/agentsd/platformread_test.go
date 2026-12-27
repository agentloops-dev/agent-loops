package agentsd

import (
	"context"
	"encoding/json"
	"errors"
	"strconv"
	"testing"
	"time"

	"github.com/agentloops-dev/agent-loops/Go/internal/userconnector"
	"github.com/agentloops-dev/agent-loops/Go/wire"
)

// #10628: the leader (h-1) answers a sealed platform connector read from h-2 from a reader that
// a connector registered, checks the generation and the level again, and reports a connector it
// has no reader for as no credential. A fake reader stands in for a provider.
func (r *userCallRig) readCheck() wire.ConnectorActionCheck {
	return wire.ConnectorActionCheck{Project: "p1", Connector: "whatsapp", Revision: 1,
		Action:     wire.ConnectorActionUse{ID: "s1", Kind: "session", Operation: wire.ConnectorActionOperation{Name: "read_messages"}},
		Containers: []string{}}
}

func (r *userCallRig) read(t *testing.T, request string, mutate func(*wire.UserConnectorCall, *userconnector.Body, *wire.ConnectorActionCheck)) (wire.UserConnectorCall, wire.UserConnectorReply) {
	t.Helper()
	check := r.readCheck()
	call := wire.UserConnectorCall{Scope: r.scope, Connector: "whatsapp", Request: request, Generation: 7, Caller: "h-2", Leader: "h-1"}
	body := userconnector.Body{Tool: "read_messages", Person: "sam", Kind: userconnector.SessionKind, Session: "s1", At: time.Now().Unix()}
	if mutate != nil {
		mutate(&call, &body, &check)
	}
	args, err := json.Marshal(platformReadBody{Check: check, Arguments: json.RawMessage(`{"limit":3}`)})
	if err != nil {
		t.Fatal(err)
	}
	body.Arguments = args
	if err := userconnector.SealCall(r.peer, memberOf(t, r.state, "h-1").SealingKey, &call, &body); err != nil {
		t.Fatal(err)
	}
	reply := r.d.leaderPlatformRead(t.Context(), &call)
	return call, reply
}

func newPlatformReadRig(t *testing.T) (*userCallRig, *[]wire.UserConnectorRefusalReason) {
	t.Helper()
	r := newUserCallRig(t)
	var refusals []wire.UserConnectorRefusalReason
	r.d.userCalls.record = func(_ context.Context, set *wire.UserConnectorRefusalSet) error {
		refusals = append(refusals, set.Reason)
		return nil
	}
	r.d.platformReads.leader = func(context.Context, string) (string, int64, error) { return "h-1", 7, nil }
	r.d.platformReads.level = func(context.Context, *wire.ConnectorActionCheck) (wire.ConnectorToolLevel, error) {
		return wire.ConnectorToolLevelAllow, nil
	}
	return r, &refusals
}

func TestTheLeaderAnswersAPlatformReadFromItsReaderSealedToTheCaller(t *testing.T) {
	r, _ := newPlatformReadRig(t)
	var gotOp string
	var gotArgs json.RawMessage
	r.d.RegisterPlatformReader("whatsapp", func(_ context.Context, op string, args json.RawMessage) (json.RawMessage, error) {
		gotOp, gotArgs = op, args
		return json.RawMessage(`[{"text":"hi"}]`), nil
	})
	call, reply := r.read(t, "pr1", nil)
	if reply.Status != wire.UserConnectorStatusOk || reply.Sealed == nil || gotOp != "read_messages" || string(gotArgs) != `{"limit":3}` {
		t.Fatalf("%+v %q %s", reply, gotOp, gotArgs)
	}
	leader := &wire.UserConnectorGrant{Leader: wire.UserConnectorLeader{Machine: "h-1", Key: memberOf(t, r.state, "h-1").Key}}
	result, err := userconnector.OpenResultFrom(rawKey(r.peer), &call, leader, &reply)
	if err != nil || string(result.Content) != `[{"text":"hi"}]` {
		t.Fatalf("%+v %v", result, err)
	}
	// The same read ID is taken once.
	if _, again := r.read(t, "pr1", nil); again.Status != wire.UserConnectorStatusUnavailable {
		t.Fatalf("a repeated read ID ran: %+v", again)
	}
}

func TestALeaderWithoutAReaderReportsNoCredential(t *testing.T) {
	r, refusals := newPlatformReadRig(t)
	r.d.RegisterPlatformReader("whatsapp", nil) // the daemon's own WhatsApp reader is not under test here
	if _, reply := r.read(t, "nc1", nil); reply.Status != wire.UserConnectorStatusUnavailable || reply.Message == nil ||
		*reply.Message == "" || len(*refusals) != 1 || (*refusals)[0] != wire.UserConnectorRefusalReasonNoCredential {
		t.Fatalf("%+v %v", reply, *refusals)
	}
	// A reader that lacks the credential or history says so the same way.
	r.d.RegisterPlatformReader("whatsapp", func(context.Context, string, json.RawMessage) (json.RawMessage, error) {
		return nil, ErrNoPlatformCredential
	})
	if _, reply := r.read(t, "nc2", nil); reply.Status != wire.UserConnectorStatusUnavailable || len(*refusals) != 2 || (*refusals)[1] != wire.UserConnectorRefusalReasonNoCredential {
		t.Fatalf("%+v %v", reply, *refusals)
	}
}

func TestTheLeaderReadsNothingTheRouteOrTheLevelRefuses(t *testing.T) {
	r, _ := newPlatformReadRig(t)
	reads := 0
	r.d.RegisterPlatformReader("whatsapp", func(context.Context, string, json.RawMessage) (json.RawMessage, error) {
		reads++
		return json.RawMessage(`[]`), nil
	})
	cases := map[string]func(*wire.UserConnectorCall, *userconnector.Body, *wire.ConnectorActionCheck){
		"an old generation": func(c *wire.UserConnectorCall, _ *userconnector.Body, _ *wire.ConnectorActionCheck) { c.Generation = 6 },
		"another leader":    func(c *wire.UserConnectorCall, _ *userconnector.Body, _ *wire.ConnectorActionCheck) { c.Leader = "h-2" },
		"a stale read": func(_ *wire.UserConnectorCall, b *userconnector.Body, _ *wire.ConnectorActionCheck) {
			b.At = time.Now().Add(-time.Hour).Unix()
		},
		"another project": func(_ *wire.UserConnectorCall, _ *userconnector.Body, k *wire.ConnectorActionCheck) { k.Project = "p2" },
		"another connector": func(_ *wire.UserConnectorCall, _ *userconnector.Body, k *wire.ConnectorActionCheck) {
			k.Connector = "slack"
		},
		"a write": func(_ *wire.UserConnectorCall, _ *userconnector.Body, k *wire.ConnectorActionCheck) {
			k.Action.Operation.Writes = true
		},
		"another tool": func(_ *wire.UserConnectorCall, b *userconnector.Body, _ *wire.ConnectorActionCheck) { b.Tool = "send" },
		"a grant":      func(c *wire.UserConnectorCall, _ *userconnector.Body, _ *wire.ConnectorActionCheck) { c.Grant = "g1" },
	}
	n := 0
	for name, mutate := range cases {
		n++
		if _, reply := r.read(t, "x"+strconv.Itoa(n), mutate); reply.Status != wire.UserConnectorStatusUnavailable {
			t.Errorf("%s: %+v", name, reply)
		}
	}
	// The leader moved on: the control plane names another machine, or another generation.
	r.d.platformReads.leader = func(context.Context, string) (string, int64, error) { return "h-2", 7, nil }
	if _, reply := r.read(t, "moved", nil); reply.Status != wire.UserConnectorStatusUnavailable {
		t.Errorf("a former leader answered: %+v", reply)
	}
	r.d.platformReads.leader = func(context.Context, string) (string, int64, error) { return "h-1", 8, nil }
	if _, reply := r.read(t, "newer", nil); reply.Status != wire.UserConnectorStatusUnavailable {
		t.Errorf("a leader answered a read for an older generation: %+v", reply)
	}
	// The level is Ask or Off, or cannot be read.
	r.d.platformReads.leader = func(context.Context, string) (string, int64, error) { return "h-1", 7, nil }
	for i, level := range []wire.ConnectorToolLevel{wire.ConnectorToolLevelAsk, wire.ConnectorToolLevelOff} {
		r.d.platformReads.level = func(context.Context, *wire.ConnectorActionCheck) (wire.ConnectorToolLevel, error) { return level, nil }
		if _, reply := r.read(t, "lvl"+strconv.Itoa(i), nil); reply.Status != wire.UserConnectorStatusUnavailable {
			t.Errorf("level %s read: %+v", level, reply)
		}
	}
	r.d.platformReads.level = func(context.Context, *wire.ConnectorActionCheck) (wire.ConnectorToolLevel, error) {
		return wire.ConnectorToolLevelAllow, errors.New("down")
	}
	if _, reply := r.read(t, "down", nil); reply.Status != wire.UserConnectorStatusUnavailable {
		t.Errorf("an unreadable level read: %+v", reply)
	}
	if reads != 0 {
		t.Fatalf("%d refused reads ran", reads)
	}
}

func TestAReadOnTheLeaderAnswersLocallyAndElsewhereGoesThroughTheRelay(t *testing.T) {
	r, _ := newPlatformReadRig(t)
	r.d.RegisterPlatformReader("whatsapp", func(_ context.Context, op string, _ json.RawMessage) (json.RawMessage, error) {
		return json.RawMessage(`"` + op + `"`), nil
	})
	scope, check := r.scope, r.readCheck()
	// This machine is the leader here (h-1 is its own id in the rig).
	if me := r.d.ownHostID(); me != "h-1" {
		t.Skipf("the rig's machine is %q", me)
	}
	out, err := r.d.PlatformRead(t.Context(), scope, &check, json.RawMessage(`{}`))
	if err != nil || out.Status != wire.UserConnectorStatusOk || string(out.Result) != `"read_messages"` {
		t.Fatalf("%+v %v", out, err)
	}
	// A leader that is another machine: no relay answer is unknown, and never sent twice.
	r.d.platformReads.leader = func(context.Context, string) (string, int64, error) { return "h-2", 7, nil }
	sent := 0
	r.d.platformReads.send = func(context.Context, *wire.UserConnectorCall, *wire.ConnectorActionCheck) (wire.UserConnectorReply, error) {
		sent++
		return wire.UserConnectorReply{}, errors.New("timed out")
	}
	out, err = r.d.PlatformRead(t.Context(), scope, &check, nil)
	if err == nil && out.Status != wire.UserConnectorStatusUnknown && out.Status != wire.UserConnectorStatusUnavailable {
		t.Fatalf("%+v", out)
	}
	if sent > 1 {
		t.Fatalf("sent %d times", sent)
	}
}
