// Package userconnector is the sealed call of a person's user connector through the project
// leader machine (#10232, specs/10129-connector-levels, "Recipient and call authorisation").
//
// A user connector is an MCP server the owner runs on the leader machine. An interactive
// session of the owner on another project machine calls its tools through the control plane.
// The control plane relays the call and sees only what routes it. The arguments and the result
// are sealed to the other end with the existing HPKE seal (controllink.Seal), and each carries
// its sender's signature, so a control plane that can seal to any public key cannot make a
// call or a result up.
//
// Authority comes from what each end already trusts: the lock of the owner's machines. The
// owner signs a grant with a key of that lock. The grant binds the project, the connector's
// entry revision, the callers, the operations and the leader machine's key. The caller takes
// the leader's key from its own lock and checks it is the grant's. The leader checks the
// grant, the call ID and the current leader generation again before it starts a call. A key
// that a relay supplies alone is never enough.
package userconnector

import (
	"bytes"
	"crypto/ecdsa"
	"crypto/sha256"
	"encoding/json"
	"errors"
	"fmt"
	"slices"
	"time"

	"github.com/agentloops-dev/agent-loops/Go/internal/controllink"
	"github.com/agentloops-dev/agent-loops/Go/internal/machinelock"
	"github.com/agentloops-dev/agent-loops/Go/wire"
)

const (
	// Purpose is HPKE's info for a sealed call and a sealed result.
	Purpose = "com.alexecollins.agents.userconnector.v1"
	// SessionKind is the only caller a user connector serves: an interactive session.
	SessionKind = "session"
	// ArgumentsMost is the most a sealed call or result carries.
	ArgumentsMost = 256 << 10
	// CallLife is how long a call stays valid after its caller signed it.
	CallLife = 2 * time.Minute

	grantDomain = "agents-user-connector-grant/1\n"
	keyBytes    = 65
	sigBytes    = 64
)

// Refusals. The leader answers a refused call as unavailable, and says which in words.
var (
	ErrGrant      = errors.New("no current owner grant covers this call")
	ErrExpired    = errors.New("the call is too old, or from the future")
	ErrGeneration = errors.New("the call is for another leader generation")
	ErrReplayed   = errors.New("the call ID was taken before")
	ErrNotSession = errors.New("a user connector serves interactive sessions only")
	ErrForged     = errors.New("the call or result is not signed by a machine of the lock")
	ErrOutcome    = errors.New("the result is not for this call")
)

// Body is what a sealed call holds. The sender signs it with the headers' associated data.
type Body struct {
	// Tool is the connector's tool name. Arguments are its JSON arguments.
	Tool      string          `json:"tool"`
	Arguments json.RawMessage `json:"arguments,omitempty"`
	// List asks for the tools the grant names, with their descriptions and input schemas (#10305),
	// in place of running one. Tool is empty then.
	List bool `json:"list,omitempty"`
	// Person and Kind name the caller. Session is the interactive session's ID.
	Person  string `json:"person"`
	Kind    string `json:"kind"`
	Session string `json:"session"`
	// At is when the caller signed it, in Unix seconds.
	At int64 `json:"at"`
}

// Result is what a sealed reply holds.
type Result struct {
	Content json.RawMessage `json:"content,omitempty"`
	IsError bool            `json:"isError,omitempty"`
}

// GrantBytes is what the owner signs: the domain and the grant's JSON with no approval.
func GrantBytes(g *wire.UserConnectorGrant) []byte {
	bare := *g
	bare.Approval = wire.UserConnectorApproval{}
	b, _ := json.Marshal(&bare)
	sum := sha256.Sum256(b)
	return append([]byte(grantDomain), sum[:]...)
}

// SignGrant has the owner's machine key approve g.
func SignGrant(signer *ecdsa.PrivateKey, g *wire.UserConnectorGrant) error {
	sig, err := machinelock.SignData(signer, GrantBytes(g))
	if err != nil {
		return err
	}
	g.Approval = wire.UserConnectorApproval{Key: machinelock.PublicKey(signer), Sig: sig}
	return nil
}

// CheckGrant says whether g is an approval by a machine or client of the owner's lock, still
// in force at now. state is the lock this machine holds: the control plane's word is not taken.
func CheckGrant(state *machinelock.State, g *wire.UserConnectorGrant, now time.Time) error {
	if state == nil || g == nil || g.ID == "" || g.Owner == "" || state.Person != g.Owner {
		return ErrGrant
	}
	if g.Expires != nil && !now.Before(g.Expires.Time()) {
		return ErrGrant
	}
	if !machinelock.VerifyData(g.Approval.Key, GrantBytes(g), g.Approval.Sig) {
		return fmt.Errorf("%w: its signature does not check", ErrGrant)
	}
	m, ok := state.Member(g.Approval.Key)
	if !ok || m.Kind != wire.LockEntryKindAddMachine && !m.Client() {
		return fmt.Errorf("%w: no key of the owner's lock signed it", ErrGrant)
	}
	return nil
}

// CoversList says whether g lets person's interactive session use connector at its revision in a
// project scope. A call also needs its tool in g's operations; a list gets only the tools g names.
func CoversList(g *wire.UserConnectorGrant, scope wire.ProjectDeliveryScope, connector, revision, person string) bool {
	return g.Scope == scope && g.Connector == connector && g.Revision == revision &&
		slices.Contains(g.Callers, person)
}

// callAD is the associated data of a sealed call: every routing member the relay reads, and
// the leader and caller machines. The sealed body does not open if the relay changes one.
func callAD(c *wire.UserConnectorCall) []byte {
	return fmt.Appendf(nil, "usercall.v1|%s|%s|%s|%s|%s|%d|%s|%s", c.Scope.OrganisationId, c.Scope.ProjectId,
		c.Connector, c.Grant, c.Request, c.Generation, controllink.MachineRecipient(c.Caller), controllink.MachineRecipient(c.Leader))
}

// replyAD is the associated data of a sealed result: the call's, and the status it answers.
func replyAD(c *wire.UserConnectorCall) []byte {
	return append([]byte("userreply.v1|"), callAD(c)...)
}

func signed(ad, body []byte) []byte {
	sum := sha256.Sum256(body)
	return fmt.Appendf(nil, "userconnector.v1|%x|%x", sha256.Sum256(ad), sum)
}

func seal(signer *ecdsa.PrivateKey, to []byte, ad, body []byte) (wire.SealedEnvelope, error) {
	if len(body) == 0 || len(body) > ArgumentsMost {
		return wire.SealedEnvelope{}, errors.New("the call or result is empty or too large")
	}
	sig, err := machinelock.SignData(signer, signed(ad, body))
	if err != nil {
		return wire.SealedEnvelope{}, err
	}
	plain := make([]byte, 0, keyBytes+sigBytes+len(body))
	plain = append(append(append(plain, machinelock.PublicKey(signer)...), sig...), body...)
	return controllink.Seal(to, Purpose, ad, plain)
}

// open opens a sealed call or result. trusted says whether a machine key may sign it: the lock's
// machines, and, at a leader, the machines of other members that the owner's grant names.
func open(trusted func(key []byte) bool, private []byte, ad []byte, sealed wire.SealedEnvelope) (key, body []byte, err error) {
	plain, err := controllink.Open(private, Purpose, ad, sealed)
	if err != nil {
		return nil, nil, errors.New("it does not open with this machine's key")
	}
	if len(plain) < keyBytes+sigBytes || len(plain) > keyBytes+sigBytes+ArgumentsMost {
		return nil, nil, errors.New("it is not a sealed call")
	}
	key, sig, body := plain[:keyBytes], plain[keyBytes:keyBytes+sigBytes], plain[keyBytes+sigBytes:]
	if !machinelock.VerifyData(key, signed(ad, body), sig) {
		return nil, nil, fmt.Errorf("%w: its signature does not check", ErrForged)
	}
	if !trusted(key) {
		return nil, nil, ErrForged
	}
	return bytes.Clone(key), bytes.Clone(body), nil
}

// SealCall seals body to the leader's sealing key, signed by the caller machine. It fills
// call.Sealed. The caller has set every other member of call first.
func SealCall(signer *ecdsa.PrivateKey, leaderSealingKey []byte, call *wire.UserConnectorCall, body *Body) error {
	raw, err := json.Marshal(body)
	if err != nil {
		return err
	}
	call.Sealed, err = seal(signer, leaderSealingKey, callAD(call), raw)
	return err
}

// OpenCall opens a call at the leader and returns its body and the calling machine's key. It
// checks that a machine of this lock signed it.
func OpenCall(state *machinelock.State, private []byte, call *wire.UserConnectorCall) (*Body, []byte, error) {
	return OpenCallFrom(state, private, call, nil)
}

// OpenCallFrom is OpenCall that also takes a call signed by a machine that members name (#10248).
// members are the machines of a grant the owner signed, and the caller of this function has
// checked that grant with CheckGrant: a key the relay supplies is never one of them. The caller
// settles with LeaderCheck.Admit that the machine is the grant's for the person the body names.
func OpenCallFrom(state *machinelock.State, private []byte, call *wire.UserConnectorCall, members []wire.UserConnectorMember) (*Body, []byte, error) {
	named := func(key []byte) *wire.UserConnectorMember { return memberByKey(members, call.Caller, key) }
	trusted := func(key []byte) bool {
		if m, ok := state.Member(key); ok && m.Kind == wire.LockEntryKindAddMachine && m.ID == call.Caller {
			return true
		}
		return named(key) != nil
	}
	key, raw, err := open(trusted, private, callAD(call), call.Sealed)
	if err != nil {
		return nil, nil, err
	}
	var body Body
	if json.Unmarshal(raw, &body) != nil || (body.Tool == "") == !body.List {
		// A call names a tool, or asks for the list and names none.
		return nil, nil, errors.New("it is not a sealed call")
	}
	return &body, key, nil
}

// memberByKey is the machine of members with that ID and key, or nil.
func memberByKey(members []wire.UserConnectorMember, machine string, key []byte) *wire.UserConnectorMember {
	for i := range members {
		if members[i].Machine == machine && bytes.Equal(members[i].Key, key) {
			return &members[i]
		}
	}
	return nil
}

// CallerSealingKey is the key a result goes to: the sealing key of the lock's machine, or of the
// machine that the grant names. It is nil when neither names the caller.
func CallerSealingKey(state *machinelock.State, g *wire.UserConnectorGrant, call *wire.UserConnectorCall, key []byte) []byte {
	if m, ok := state.Member(key); ok && m.Kind == wire.LockEntryKindAddMachine && m.ID == call.Caller {
		return m.SealingKey
	}
	if g != nil {
		if m := memberByKey(g.Members, call.Caller, key); m != nil {
			return m.SealingKey
		}
	}
	return nil
}

// SealResult seals a result to the calling machine, signed by the leader.
func SealResult(signer *ecdsa.PrivateKey, callerSealingKey []byte, call *wire.UserConnectorCall, result *Result) (wire.SealedEnvelope, error) {
	raw, err := json.Marshal(result)
	if err != nil {
		return wire.SealedEnvelope{}, err
	}
	return seal(signer, callerSealingKey, replyAD(call), raw)
}

// OpenResult opens a reply at the caller. The leader's key must be the grant's: the relay
// cannot answer with a result of its own.
func OpenResult(state *machinelock.State, private []byte, call *wire.UserConnectorCall, grant *wire.UserConnectorGrant, reply *wire.UserConnectorReply) (*Result, error) {
	if reply.Request != call.Request {
		return nil, ErrOutcome
	}
	if reply.Sealed == nil {
		return nil, ErrOutcome
	}
	key, raw, err := open(func(key []byte) bool {
		m, ok := state.Member(key)
		return ok && m.Kind == wire.LockEntryKindAddMachine
	}, private, replyAD(call), *reply.Sealed)
	if err != nil {
		return nil, err
	}
	if !bytes.Equal(key, grant.Leader.Key) {
		return nil, fmt.Errorf("%w: it is not signed by the leader the owner approved", ErrForged)
	}
	var result Result
	if json.Unmarshal(raw, &result) != nil {
		return nil, errors.New("it is not a sealed result")
	}
	return &result, nil
}

// OpenResultFrom opens a reply at a caller that holds no lock naming the leader: another project
// member's machine (#10248). It trusts the one key that the grant names for the leader. The caller
// must have checked the grant against a trust anchor of its own first.
func OpenResultFrom(private []byte, call *wire.UserConnectorCall, grant *wire.UserConnectorGrant, reply *wire.UserConnectorReply) (*Result, error) {
	if reply.Request != call.Request || reply.Sealed == nil {
		return nil, ErrOutcome
	}
	_, raw, err := open(func(key []byte) bool { return bytes.Equal(key, grant.Leader.Key) }, private, replyAD(call), *reply.Sealed)
	if err != nil {
		return nil, err
	}
	var result Result
	if json.Unmarshal(raw, &result) != nil {
		return nil, errors.New("it is not a sealed result")
	}
	return &result, nil
}

// LeaderCheck is what the leader settles before it starts a call, from what it holds now:
// the owner's grants (each checked against its lock), its own machine and the generation of
// its lease. It gives the grant that covers the call.
type LeaderCheck struct {
	State   *machinelock.State
	Grants  []wire.UserConnectorGrant
	Machine string
	Key     []byte
	// Caller is the key that signed the call, as OpenCallFrom gave it.
	Caller     []byte
	Generation int64
	Now        time.Time
}

// Admit checks call and its body. It checks the call's age and generation, that the caller is
// the owner's interactive session, and that a current grant covers the project, connector
// revision, caller, tool and this leader's key. Replay is the caller's to check last, with
// Seen, so a refused call does not use up its ID.
func (c *LeaderCheck) Admit(call *wire.UserConnectorCall, body *Body, revision string) (*wire.UserConnectorGrant, error) {
	if call.Leader != c.Machine || call.Generation != c.Generation {
		return nil, ErrGeneration
	}
	if body.Kind != SessionKind || body.Session == "" {
		return nil, ErrNotSession
	}
	at := time.Unix(body.At, 0)
	if c.Now.Sub(at) > CallLife || at.Sub(c.Now) > time.Minute {
		return nil, ErrExpired
	}
	for i := range c.Grants {
		g := &c.Grants[i]
		covers := CoversList(g, call.Scope, call.Connector, revision, body.Person)
		if covers && !body.List {
			covers = slices.Contains(g.Operations, body.Tool) && DestinationsCover(g.Destinations, body.Arguments)
		}
		if g.ID != call.Grant || !covers ||
			g.Leader.Machine != c.Machine || !bytes.Equal(g.Leader.Key, c.Key) || g.Owner != c.State.Person {
			continue
		}
		if err := CheckGrant(c.State, g, c.Now); err != nil {
			return nil, err
		}
		if err := c.checkCaller(g, call, body); err != nil {
			return nil, err
		}
		return g, nil
	}
	return nil, ErrGrant
}

// checkCaller says the call's machine is the person's. The owner's own session comes from a
// machine of the owner's lock. Another member's comes from a machine of the grant (#10248):
// the owner's signature names its key, so the leader needs no key that a relay supplies.
func (c *LeaderCheck) checkCaller(g *wire.UserConnectorGrant, call *wire.UserConnectorCall, body *Body) error {
	if body.Person == g.Owner {
		if m, ok := c.State.Member(c.Caller); !ok || m.Kind != wire.LockEntryKindAddMachine || m.ID != call.Caller {
			return ErrForged
		}
		return nil
	}
	m := memberByKey(g.Members, call.Caller, c.Caller)
	if m == nil || m.Person != body.Person {
		return fmt.Errorf("%w: the owner's grant does not name this machine for %s", ErrGrant, body.Person)
	}
	return nil
}

// Seen is the call IDs a leader took, bounded. It holds the newest Most and refuses any ID it
// holds, and any call signed before the leader started (Since), as a restart forgets IDs.
type Seen struct {
	Since time.Time
	Most  int
	ids   map[string]time.Time
	order []string
}

// Take notes id as used at signed. It says false for an ID taken before or a call signed
// before Since.
func (s *Seen) Take(id string, signed time.Time) bool {
	if signed.Before(s.Since) {
		return false
	}
	if s.ids == nil {
		s.ids = map[string]time.Time{}
	}
	if _, taken := s.ids[id]; taken {
		return false
	}
	s.ids[id] = signed
	s.order = append(s.order, id)
	for most := max(s.Most, 1); len(s.order) > most; {
		delete(s.ids, s.order[0])
		s.order = s.order[1:]
	}
	return true
}

// Outcome is the status of a call whose run ended in err. The leader cannot tell a read from
// a write of an outside server, so a call that started and did not finish has an unknown
// outcome, and is never retried under a new key. A call that did not start is unavailable.
func Outcome(started bool, err error) wire.UserConnectorStatus {
	switch {
	case err == nil:
		return wire.UserConnectorStatusOk
	case started:
		return wire.UserConnectorStatusUnknown
	default:
		return wire.UserConnectorStatusUnavailable
	}
}
