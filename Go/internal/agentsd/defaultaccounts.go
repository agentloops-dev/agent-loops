package agentsd

import (
	"fmt"
	"maps"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"sync"

	"github.com/agentloops-dev/agent-loops/Go/internal/agentsd/store"
	"github.com/agentloops-dev/agent-loops/Go/internal/controllink"
	"github.com/agentloops-dev/agent-loops/Go/wire"
)

// Each runtime's default account (Reaches the Model By, FR-016), the policy's reach of an
// account (FR-015), and this machine's identity for the secrets sealed to it (#3397). Org
// routes, which these once served too, were removed (#10658).

// accountState is the person's default accounts and this machine's identity.
type accountState struct {
	accountStateMu     sync.Mutex
	orgIdentity    *machineIdentity
	orgDefaultRead bool
	orgDefaults    map[string]string
}

// machineIdentity is what a person's secrets are sealed to: this machine's id and private key.
type machineIdentity struct {
	host    string
	private []byte
}

// identity is this machine's id and key, from the root it joined with; nil before it joined.
func (d *Daemon) identityLocked() *machineIdentity {
	if d.orgIdentity != nil {
		return d.orgIdentity
	}
	root := d.Store.Loc.Root
	member, err := controllink.LoadMembership(root)
	if err != nil || member.Host == "" {
		return nil
	}
	private, ok, err := d.HostKey.Load()
	if err != nil || !ok {
		return nil
	}
	d.orgIdentity = &machineIdentity{host: member.Host, private: private}
	return d.orgIdentity
}

// MARK: Reaches the Model By (FR-016)

const defaultAccountsFile = "default-accounts.json"

// The most default accounts, and the largest. One more is refused: the person chose them.
const (
	defaultAccountsMost = 100
	defaultAccountBytes = 1 << 10
)

// ownSignIn is the id a person names the runtime's own sign-in by.
const ownSignIn = "default"

func (d *Daemon) defaultAccountsPath() string {
	return filepath.Join(d.SettingsDir, defaultAccountsFile)
}

func (d *Daemon) defaultsLocked() map[string]string {
	if !d.orgDefaultRead {
		d.orgDefaultRead = true
		d.orgDefaults = map[string]string{}
		if d.SettingsDir != "" {
			readStore(d.defaultAccountsPath(), &d.orgDefaults, "each runtime starts on its default account")
		}
	}
	return d.orgDefaults
}

// chosenDefault is the account the person chose for a runtime's new sessions: an id,
// ownSignIn, or "" when they chose none.
func (d *Daemon) chosenDefault(runtimeID string) string {
	d.accountStateMu.Lock()
	defer d.accountStateMu.Unlock()
	return d.defaultsLocked()[runtimeID]
}

// writeDefaultAccounts keeps the person's choices, on this machine. Carrying them in the
// runtimes part of the person's settings (#1760, FR-016) is the team area's.
func (d *Daemon) writeDefaultAccounts(m map[string]string) error {
	d.accountStateMu.Lock()
	defer d.accountStateMu.Unlock()
	old := d.defaultsLocked()
	if len(m) > defaultAccountsMost && len(m) > len(old) {
		return fmt.Errorf("the default account is not kept: %d are, and that is the most: %w", defaultAccountsMost, store.ErrLimit)
	}
	for runtime, id := range m {
		if size := jsonSize(runtime) + jsonSize(id); size > defaultAccountBytes && old[runtime] != id {
			return fmt.Errorf("the default account is not kept: it is %d bytes, at most %d: %w", size, defaultAccountBytes, store.ErrLimit)
		}
	}
	if d.SettingsDir != "" {
		if err := os.MkdirAll(d.SettingsDir, 0o755); err != nil {
			return err
		}
		// store-bounds: kind=key-value; count=100; size=1KiB a runtime; age=until-deleted; applied=on write (refused)
		if err := writeStore(d.defaultAccountsPath(), m); err != nil {
			return err
		}
	}
	d.orgDefaults = cloneDefaults(m)
	return nil
}

func (d *Daemon) defaultAccounts() map[string]string {
	d.accountStateMu.Lock()
	defer d.accountStateMu.Unlock()
	return cloneDefaults(d.defaultsLocked())
}

// cloneDefaults is a copy of the person's choices, never nil.
func cloneDefaults(m map[string]string) map[string]string {
	out := make(map[string]string, len(m))
	maps.Copy(out, m)
	return out
}

// defaultAccount is the account a new session of a runtime uses when it names none: the
// person's choice, when there is one and the policy allows it; else the runtime's own
// sign-in (nil).
func (d *Daemon) defaultAccount(runtimeID string) *wire.AccountProfile {
	p := d.orgPolicy()
	if chosen := d.chosenDefault(runtimeID); chosen != "" {
		var account *wire.AccountProfile
		if chosen != ownSignIn {
			account = d.accountProfile(runtimeID, chosen)
		}
		if (chosen == ownSignIn || account != nil) && reachRefusal(p, runtimeID, account, nil) == nil {
			return account
		}
	}
	return nil
}

// setDefaultAccount is runtimes/setDefaultAccount.
func (d *Daemon) setDefaultAccount(r wire.DefaultAccountRequest) error {
	rt := runtimeByID(r.RuntimeID)
	if rt == nil {
		return &Error{Code: CodeRuntimeNotFound, Message: "There is no runtime called " + r.RuntimeID + "."}
	}
	id := ownSignIn
	var account *wire.AccountProfile
	if r.AccountID != nil && *r.AccountID != "" && *r.AccountID != ownSignIn {
		id = *r.AccountID
		if account = d.accountProfile(r.RuntimeID, id); account == nil {
			return Invalid("%s has no such account. It may have been removed.", rt.Name)
		}
	}
	if err := reachRefusal(d.orgPolicy(), r.RuntimeID, account, d.reachWordsFor(r.RuntimeID)); err != nil {
		return err
	}
	m := d.defaultAccounts()
	m[r.RuntimeID] = id
	if err := d.writeDefaultAccounts(m); err != nil {
		return err
	}
	d.tellAccountProfiles()
	return nil
}

// MARK: the policy's reach (FR-015)

// accountReach is the way an account reaches the model, as the policy names it: every
// account is a sign-in since org routes were removed (#10658).
func accountReach(*wire.AccountProfile) wire.PolicyReach { return wire.PolicyReachSignIn }

// reachAllows says the policy lets a runtime reach the model this way.
func reachAllows(p *wire.OrgPolicy, runtimeID string, reach wire.PolicyReach) bool {
	if p == nil || p.Runtimes == nil {
		return true
	}
	rule, ok := p.Runtimes[runtimeID]
	if !ok || rule.Reach == nil {
		return true
	}
	return slices.Contains(rule.Reach, reach)
}

// reachRefusal is why the policy does not let a session of a runtime use this account
// (nil for the own sign-in), or nil. words is the line, from reachWordsFor.
func reachRefusal(p *wire.OrgPolicy, runtimeID string, account *wire.AccountProfile, words *string) error {
	if reachAllows(p, runtimeID, accountReach(account)) {
		return nil
	}
	line := "Your organisation does not allow " + runtimeName(runtimeID) + " to reach the model this way."
	if words != nil {
		line = *words
	}
	return policyRefusal("policy", "runtimes."+runtimeID+".reach", line, nil, orgLayerRef(p))
}

// reachWordsFor is the line of a refused account (contract "Errors").
func (d *Daemon) reachWordsFor(runtimeID string) *string {
	p := d.orgPolicy()
	if !reachAllows(p, runtimeID, wire.PolicyReachSignIn) {
		s := "Your organisation requires " + runtimeName(runtimeID) + " to use its own way to the model."
		return &s
	}
	return nil
}

// accountRefusal is the policy's reach applied to a session's account, or nil.
func (d *Daemon) accountRefusal(runtimeID string, account *wire.AccountProfile) error {
	p := d.orgPolicy()
	if reachRefusal(p, runtimeID, account, nil) == nil {
		return nil
	}
	return reachRefusal(p, runtimeID, account, d.reachWordsFor(runtimeID))
}

// runtimeVariables are the names a runtime's own way to the model is set by, beyond its
// passed names: what a person's pass-through or login environment could point it with
// (D9, FR-013).
var runtimeVariables = []string{"ANTHROPIC_", "CLAUDE_CODE_USE_", "CLAUDE_CODE_SKIP_", "CLAUDE_CONFIG_DIR", "CLOUD_ML_REGION",
	"AWS_", "OPENAI_", "AZURE_", "CODEX_HOME", "CODEX_CA_CERTIFICATE", "GEMINI_", "GOOGLE_", "OPENCODE_CONFIG", "XAI_",
	"VERTEX_", "NODE_EXTRA_CA_CERTS"}

// withoutRuntimeVariables takes each of runtimeVariables out of env.
func withoutRuntimeVariables(env []string) []string {
	return slices.DeleteFunc(env, func(kv string) bool {
		name, _, _ := strings.Cut(kv, "=")
		return slices.ContainsFunc(runtimeVariables, func(v string) bool {
			return name == v || strings.HasSuffix(v, "_") && strings.HasPrefix(name, v)
		})
	})
}

// markAccounts marks each account the policy refuses, and the default (FR-015, FR-016).
func (d *Daemon) markAccounts(list []wire.AccountProfile) []wire.AccountProfile {
	p := d.orgPolicy()
	defaults := map[string]string{}
	for i := range list {
		a := &list[i]
		if _, ok := defaults[a.RuntimeID]; !ok {
			defaults[a.RuntimeID] = ""
			if def := d.defaultAccount(a.RuntimeID); def != nil {
				defaults[a.RuntimeID] = def.ID
			}
		}
	}
	for i := range list {
		list[i].SetBy, list[i].IsDefault = nil, nil
		if err := reachRefusal(p, list[i].RuntimeID, &list[i], d.reachWordsFor(list[i].RuntimeID)); err != nil {
			r := err.(*Error).Data.(wire.PolicyRefusal)
			layer := orgLayerRef(p)
			if r.Layer != nil {
				layer = *r.Layer
			}
			list[i].SetBy = setBy(layer, *r.Rule, r.Words)
		}
		if defaults[list[i].RuntimeID] == list[i].ID {
			list[i].IsDefault = new(true)
		}
	}
	return list
}

// signInRefusedHere says the policy refuses the runtime's own sign-in, so nothing of the
// person's own way to the model may reach it (D9).
func (d *Daemon) signInRefusedHere(runtimeID string) bool {
	return !reachAllows(d.orgPolicy(), runtimeID, wire.PolicyReachSignIn)
}
