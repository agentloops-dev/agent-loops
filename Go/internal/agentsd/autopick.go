package agentsd

import (
	"context"
	"maps"
	"math/rand/v2"
	"reflect"
	"slices"
	"strings"

	"github.com/agentloops-dev/agent-loops/Go/internal/hostsetup"
	"github.com/agentloops-dev/agent-loops/Go/internal/policylayers"
	"github.com/agentloops-dev/agent-loops/Go/wire"
)

// Auto (#2658): a runtime choice that is not a runtime. At agents/start the daemon picks the
// runtime from the person's order or by weight. It must be included, installed, signed in, have allowance,
// honour every value asked for and takes what is attached (#3162); a rate-limited one is tried
// after the others (FR-006).
// The pick and the native settings it gave are kept on the agent, and its runtime never
// changes in the session (FR-007, FR-008).

const autoRuntimeID = "auto"

// autoSettings is auto.json, with the runtimes this host knows.
func (d *Daemon) autoSettings() wire.AutoSettings {
	var s wire.AutoSettings
	d.readSetting("auto.json", &s)
	if s.Order == nil {
		s.Order = []string{}
	}
	if s.Excluded == nil {
		s.Excluded = []string{}
	}
	if s.Overrides == nil {
		s.Overrides = []wire.AutoOverride{}
	}
	return s
}

// setAutoSettings is auto/set: runtimes this host does not know are kept, so a Mac that
// sends the same file to each machine does not lose a server's runtime (FR-017).
func (d *Daemon) setAutoSettings(in wire.AutoSettings) (wire.AutoSettings, error) { //nolint:gocritic // hugeParam: the body changes its own copy
	if err := wire.ValidateAutoSelection(in.SelectionMode, in.Weights); err != nil {
		return wire.AutoSettings{}, Invalid("%s", err)
	}
	if in.AllowanceContinuation != nil && !wire.ValidAllowanceContinuation(*in.AllowanceContinuation) {
		return wire.AutoSettings{}, Invalid("Invalid allowance continuation.")
	}
	in = normalAuto(in)
	if err := d.writeSetting("auto.json", in); err != nil {
		return wire.AutoSettings{}, &Error{Code: wire.FailureCouldNotSave, Message: "auto.json: " + err.Error()}
	}
	st := d.autoSettings()
	Broadcast(d, wire.NotifyAutoChanged, st)
	// A cell that moved changes which value a running agent's own settings are (#5730).
	d.goJob("rematch levels", d.rematchLevels)
	return st, nil
}

// normalAuto is Auto's settings as auto.json keeps them: no setBy, each runtime once, and
// only the cells a field has.
func normalAuto(in wire.AutoSettings) wire.AutoSettings { //nolint:gocritic // hugeParam: the body changes its own copy
	in.SetBy = nil
	seen := map[string]bool{}
	order := []string{}
	for _, id := range in.Order {
		if id != "" && id != autoRuntimeID && !seen[id] {
			seen[id] = true
			order = append(order, id)
		}
	}
	in.Order = order
	if in.Excluded == nil {
		in.Excluded = []string{}
	}
	overrides := []wire.AutoOverride{}
	for _, o := range in.Overrides {
		if slices.Contains(levelsOf(o.Field), o.Level) {
			overrides = append(overrides, o)
		}
	}
	in.Overrides = overrides
	return in
}

// autoOrder is every runtime this host knows, in the person's order, then the shipped one.
func (d *Daemon) autoOrder(s *wire.AutoSettings) []string {
	var out []string
	add := func(id string) {
		if runtimeByID(id) != nil && !slices.Contains(out, id) {
			out = append(out, id)
		}
	}
	for _, id := range s.Order {
		add(id)
	}
	for _, id := range autoShippedOrder {
		add(id)
	}
	for _, r := range catalog {
		add(r.ID)
	}
	return out
}

// autoLevels is the levels a start asks for, with the defaults Auto uses for a value not
// given: Balanced, and the effective permissionMode rule (#2957, FR-008), else Approve for me (#8294).
func (d *Daemon) autoLevels(l *wire.Levels) wire.Levels {
	out := wire.Levels{}
	if l != nil {
		out = *l
	}
	if out.Model == nil {
		m := wire.ModelLevelBalanced
		out.Model = &m
	}
	if out.Permission == nil {
		p := wire.PermissionLevelApproveForMe
		if v, _, ok := d.effectivePermissionMode(); ok {
			p = v
		}
		out.Permission = &p
	}
	return out
}

// permissionLevelCeiling caps or refuses levels.Permission against the effective
// permissionMode rule (#2957, FR-008): a person's own choice looser than the ceiling is
// refused; an agent's, a helper's or a workflow's own falls to the ceiling, with a note for
// the new agent's chat. levels is changed in place when it falls.
func (d *Daemon) permissionLevelCeiling(levels *wire.Levels, by startedBy) (note string, err error) {
	if levels.Permission == nil {
		return "", nil
	}
	ceiling, layer, ok := d.effectivePermissionMode()
	if !ok || policylayers.PermissionModeOrder(*levels.Permission) >= policylayers.PermissionModeOrder(ceiling) {
		return "", nil
	}
	if by.owner == wire.SessionLabelOwnerPerson && by.agent == nil {
		return "", policyRefusal("policy", "permissionMode", "Your policy allows at most "+permissionWord(ceiling)+".", nil, *layer)
	}
	asked := permissionWord(*levels.Permission)
	levels.Permission = &ceiling
	return "It asked for " + asked + ". " + layer.Name + " allows at most " + permissionWord(ceiling) + ". It runs within that.", nil
}

// levelCells is the cells a start's levels and sandbox ask for on one runtime.
func levelCells(runtimeID string, l wire.Levels, sandbox *wire.SandboxChoice, settings *wire.AutoSettings, offers []wire.ConfigOption) []wire.AutoMapping {
	var cells []wire.AutoMapping
	if l.Model != nil {
		cells = append(cells, cellMapping(runtimeID, wire.AutoFieldModel, string(*l.Model), settings, offers))
	}
	if l.Permission != nil {
		cells = append(cells, cellMapping(runtimeID, wire.AutoFieldPermission, string(*l.Permission), settings, offers))
	}
	if l.PermissionRequests != nil {
		cells = append(cells, cellMapping(runtimeID, wire.AutoFieldPermissionRequests, string(*l.PermissionRequests), settings, offers))
	}
	if sandbox != nil {
		cells = append(cells, cellMapping(runtimeID, wire.AutoFieldSandbox, string(*sandbox), settings, offers))
	}
	return cells
}

// nativeOf is the native setting the cells give together.
func nativeOf(cells []wire.AutoMapping) wire.NativeSetting {
	var n wire.NativeSetting
	for _, c := range cells {
		if c.Native == nil {
			continue
		}
		for k, v := range c.Native.Options {
			if n.Options == nil {
				n.Options = map[string]wire.JSONValue{}
			}
			n.Options[k] = v
		}
		if c.Native.Sandbox != nil {
			n.Sandbox = c.Native.Sandbox
		}
		if c.Native.ClientPermission != nil {
			n.ClientPermission = c.Native.ClientPermission
		}
	}
	return n
}

// cantHonour is why a runtime cannot give one of the cells, in short, or "".
// cellsFor is the runtime's cells for the levels, and why it cannot honour them, or "". With a
// folder, a Model cell that the cached offer drops is checked again with a fresh offer (#6891).
func (d *Daemon) cellsFor(rt *runtimeDef, l wire.Levels, sandbox *wire.SandboxChoice, settings wire.AutoSettings, cwd wire.URL) ([]wire.AutoMapping, string) { //nolint:gocritic // hugeParam: the body takes the address of its own copy
	cells := levelCells(rt.ID, l, sandbox, &settings, d.runtimeOffers(rt.ID))
	why := cantHonour(cells)
	if why == "" || cwd == "" || !droppedModel(cells) {
		return cells, why
	}
	fresh, err := d.refreshOffers(rt, cwd)
	if err != nil {
		_, msg := errMessage(err)
		return cells, "could not read its models (" + msg + ")"
	}
	cells = levelCells(rt.ID, l, sandbox, &settings, fresh)
	return cells, cantHonour(cells)
}

// droppedModel is whether the Model cell is dropped: a model the cached offer lacks.
func droppedModel(cells []wire.AutoMapping) bool {
	return slices.ContainsFunc(cells, func(c wire.AutoMapping) bool {
		return c.Field == wire.AutoFieldModel && c.Mark == wire.AutoMarkDropped
	})
}

func cantHonour(cells []wire.AutoMapping) string {
	for _, c := range cells {
		switch c.Mark {
		case wire.AutoMarkNotPossible:
			return "no " + levelWords[c.Level]
		case wire.AutoMarkDropped:
			return levelWords[c.Level] + " no longer offered"
		case wire.AutoMarkAutoMapped, wire.AutoMarkNearestSafer, wire.AutoMarkYours:
			// Nothing to do for these.
		}
	}
	return ""
}

// credentialState is the allowance of the credential a new session on the runtime spends.
func (d *Daemon) credentialState(runtimeID string) (wire.AllowanceState, bool) {
	key := ownKey(runtimeID)
	if def := d.defaultAccount(runtimeID); def != nil {
		key = accountKey(runtimeID, &def.ID)
	}
	d.allowMu.Lock()
	defer d.allowMu.Unlock()
	s, ok := d.allowancesLocked()[key]
	return s, ok
}

// needsOf is what attachments need the runtime to take (#3162): a picture, audio or a file's
// contents.
func needsOf(attachments []wire.Attachment) wire.ACPPromptCapabilities {
	var n wire.ACPPromptCapabilities
	yes := true
	for _, a := range attachments {
		switch a.Block.Type {
		case "image":
			n.Image = &yes
		case "audio":
			n.Audio = &yes
		case "resource":
			n.EmbeddedContext = &yes
		}
	}
	return n
}

// refusesNeeds is why a runtime will not take what the attachments need, in short, or "". Only
// what the runtime said at its last start counts: one not started yet is not passed by on a guess.
func (d *Daemon) refusesNeeds(id string, needs wire.ACPPromptCapabilities) string {
	d.allowMu.Lock()
	a, ok := d.accounts[id]
	d.allowMu.Unlock()
	if !ok {
		return ""
	}
	said := a.PromptCapabilities
	no := func(need, takes *bool) bool { return need != nil && *need && (takes == nil || !*takes) }
	switch {
	case no(needs.Image, said.Image):
		return "takes no pictures"
	case no(needs.Audio, said.Audio):
		return "takes no audio"
	case no(needs.EmbeddedContext, said.EmbeddedContext):
		return "takes no file contents"
	}
	return ""
}

// pickRuntime is Auto's pick for the levels, sandbox and what the attachments need, or "" and
// why each runtime was not used. A helper of a sandboxed agent still gets no No sandbox, at its
// start (FR-021). With a folder (a start, not a preview), a model its cached offer lacks is
// asked of the runtime again before the runtime is passed by (#6891).
func (d *Daemon) pickRuntime(l wire.Levels, sandbox *wire.SandboxChoice, needs wire.ACPPromptCapabilities, cwd wire.URL, settings wire.AutoSettings, smoke bool, draw func(int64) int64) (string, wire.NativeSetting, []wire.AutoSkip) { //nolint:gocritic // hugeParam: callers pass values that have no address
	weighted := settings.SelectionMode != nil && *settings.SelectionMode == wire.AutoSelectionModeWeighted
	order := settings.Order
	var policy *wire.OrgPolicy
	if weighted {
		order = nil
		policy = d.orgPolicy()
	}
	skipped := []wire.AutoSkip{}
	var ready, limited []autoCandidate
	skip := func(id, why string) { skipped = append(skipped, wire.AutoSkip{RuntimeID: id, Reason: why}) }
	for _, id := range d.autoOrder(&wire.AutoSettings{Order: order}) {
		weight := int64(1)
		if configured, ok := settings.Weights[id]; weighted && ok {
			weight = configured
		}
		if why := d.autoRuntimeRefusal(id, weight, settings.Excluded, weighted, policy, needs); why != "" {
			skip(id, why)
			continue
		}
		rt := runtimeByID(id)
		cells, why := d.cellsFor(rt, l, sandbox, settings, cwd)
		if why != "" {
			skip(id, why)
			continue
		}
		// The effective sandbox rule (#998, #2957): a runtime that cannot turn its own on
		// is not used.
		if _, ok := requiredSandbox(id); !ok && d.sandboxRequired() {
			skip(id, "no sandbox, which your policy requires")
			continue
		}
		allowance, _ := d.credentialState(id)
		if isOutState(&allowance) {
			skip(id, "out")
			continue
		}
		native := nativeOf(cells)
		if why := d.autoNativeRefusal(rt, cwd, smoke, weighted, policy, &native); why != "" {
			skip(id, why)
			continue
		}
		candidate := autoCandidate{id: id, native: native, weight: weight}
		if allowance.Status.RateLimited != nil {
			limited = append(limited, candidate)
			continue
		}
		if !weighted {
			return id, candidate.native, skipped
		}
		ready = append(ready, candidate)
	}
	if len(ready) == 0 {
		ready = limited
	}
	if len(ready) == 0 {
		return "", wire.NativeSetting{}, skipped
	}
	// Preview keeps a compatible runtime for clients that use it to check availability.
	// Only a start draws by weight.
	if !weighted || draw == nil {
		return ready[0].id, ready[0].native, skipped
	}
	pick := drawAutoCandidate(ready, draw)
	return pick.id, pick.native, skipped
}

// autoRuntimeRefusal checks the eligibility rules that do not need a runtime's mappings.
func (d *Daemon) autoRuntimeRefusal(id string, weight int64, excluded []string, weighted bool, policy *wire.OrgPolicy, needs wire.ACPPromptCapabilities) string {
	if slices.Contains(excluded, id) {
		return "left out"
	}
	if weight == 0 {
		return "weight is 0"
	}
	if path, _, _ := d.locate(runtimeByID(id)); path == "" {
		return "not installed"
	}
	if d.joinedControl.Load() || macToolsHome != "" || !headlessRuntimes[id] {
		if signIn := d.runtimeSignIn(id); signIn != nil && !signIn.SignedIn {
			return "not signed in"
		}
	}
	if (weighted && d.runtimeRefusal(policy, id) != nil) || d.accountRefusal(id, d.defaultAccount(id)) != nil {
		return "not allowed"
	}
	return d.refusesNeeds(id, needs)
}

// autoNativeRefusal applies the setup smoke model before checking the candidate's model.
func (d *Daemon) autoNativeRefusal(rt *runtimeDef, cwd wire.URL, smoke, weighted bool, policy *wire.OrgPolicy, native *wire.NativeSetting) string {
	if why := d.setSmokeModel(rt, cwd, smoke, native); why != "" {
		return why
	}
	if weighted && hasModelRule(policy, rt.ID) &&
		d.modelRefusal(policy, rt.ID, stringValue(native.Options["model"]), d.runtimeOffers(rt.ID)) != nil {
		return "model not allowed"
	}
	return ""
}

type autoCandidate struct {
	id     string
	native wire.NativeSetting
	weight int64
}

// Each candidate occupies an interval of its weight in a uniform integer draw.
func drawAutoCandidate(candidates []autoCandidate, draw func(int64) int64) autoCandidate {
	var total int64
	for _, c := range candidates {
		total += c.weight
	}
	ticket := draw(total)
	for _, c := range candidates {
		if ticket < c.weight {
			return c
		}
		ticket -= c.weight
	}
	panic("Auto draw outside the weight interval")
}

// setSmokeModel keeps the OpenCode smoke prompt on OpenCode’s own models.
func (d *Daemon) setSmokeModel(rt *runtimeDef, cwd wire.URL, smoke bool, native *wire.NativeSetting) string {
	if !smoke || rt.ID != "opencode" {
		return ""
	}
	offers, err := d.refreshOffers(rt, cwd)
	if err != nil {
		_, message := errMessage(err)
		return "could not read its models (" + message + ")"
	}
	model := hostsetup.OpenCodeSmokeModel(offers)
	if model == nil {
		return "offers none of its own models"
	}
	if native.Options == nil {
		native.Options = map[string]wire.JSONValue{}
	}
	native.Options["model"] = jsonString(*model)
	return ""
}

// noRuntime is autoNoRuntime: the prompt stays, and the reasons say why (FR-011).
func noRuntime(skipped []wire.AutoSkip) error {
	parts := make([]string, 0, len(skipped))
	for _, s := range skipped {
		parts = append(parts, runtimeName(s.RuntimeID)+": "+s.Reason)
	}
	msg := "No runtime can take this session."
	if len(parts) > 0 {
		msg = "No runtime can take this session. " + strings.Join(parts, "; ") + "."
	}
	return &Error{Code: wire.FailureAutoNoRuntime, Message: msg, Data: map[string]any{"skipped": skipped}}
}

// applyLevels folds the levels into a start on a named or picked runtime: the model and mode
// cells' options where the start set none of its own (a native value wins, the ⋯ own menu),
// and the answer to permission requests. The permission mode's cell answers them on Auto and
// on a named runtime (FR-010, FR-018); an explicit Permission requests choice wins over it.
func applyLevels(runtimeID string, l wire.Levels, values map[string]wire.JSONValue, settings *wire.AutoSettings, offers []wire.ConfigOption) (map[string]wire.JSONValue, *wire.ClientPermissionMode) {
	out := maps.Clone(values)
	if out == nil {
		out = map[string]wire.JSONValue{}
	}
	var client *wire.ClientPermissionMode
	fill := func(m wire.AutoMapping) {
		if m.Native == nil || m.Mark == wire.AutoMarkNotPossible || m.Mark == wire.AutoMarkDropped {
			return
		}
		for k, v := range m.Native.Options {
			if _, set := values[k]; !set {
				out[k] = v
			}
		}
		if m.Native.ClientPermission != nil {
			client = m.Native.ClientPermission
		}
	}
	if l.Model != nil {
		fill(cellMapping(runtimeID, wire.AutoFieldModel, string(*l.Model), settings, offers))
	}
	if l.Permission != nil {
		fill(cellMapping(runtimeID, wire.AutoFieldPermission, string(*l.Permission), settings, offers))
	}
	if l.PermissionRequests != nil && clientAnswered[runtimeID] {
		c := *l.PermissionRequests
		client = &c
	}
	return out, client
}

// matchLevels is the values an agent runs with now, where its own settings match a cell of
// its runtime: Custom (absent) where none does. Choosing, when given, is the level just chosen
// for it: two cells can set the same native options, so the new choice stays ticked (#6822).
func (d *Daemon) matchLevels(a *wire.Agent, choosing ...wire.Levels) *wire.Levels {
	return d.matchLevelsWith(a, d.autoSettings(), choosing...)
}

// StartRematchLevels matches the levels that a host before this one kept, or that Auto
// settings since changed (#5730), as a job after start (#10268). At the start it held
// daemon.sock back: it saves each record that moved, and with 5,000 sessions that took
// 12 s to 27 s. The list is whole without it; a level that moves comes as an ordinary
// change. Called once SettingsDir is the person's, as StartWake is.
func (d *Daemon) StartRematchLevels() { d.goJob("rematch levels", d.rematchLevels) }

// rematchLevels matches every live agent's levels again, with the Auto settings now
// (#5730): a record keeps the levels it was given when it last changed, so a mapping the
// person changed since, or a record from before levels were kept, said Custom for a mode
// that a cell gives.
//
// The settings read at the start only say which records may have moved. Each change reads
// them again, under the save's lock (#6432): an auto/set while this pass runs starts a pass
// of its own, and when that one ends first, a level made from the settings this pass read
// would put the old mapping back, with nothing to match it again.
func (d *Daemon) rematchLevels() {
	settings := d.autoSettings()
	for _, a := range d.Store.LiveAgents() { //nolint:gocritic // rangeValCopy: the body passes the address of its own copy
		// A queued record's mode is in its QueuedStart until it starts, and matched then.
		if a.RuntimeID == autoRuntimeID || a.State == wire.AgentStateQueued || reflect.DeepEqual(a.Levels, d.matchLevelsWith(&a, settings)) {
			continue
		}
		d.changeAgent(a.ID, false, func(a *wire.Agent) { a.Levels = d.matchLevels(a) })
	}
}

func (d *Daemon) matchLevelsWith(a *wire.Agent, settings wire.AutoSettings, choosing ...wire.Levels) *wire.Levels { //nolint:gocritic // hugeParam: the body takes the address of its own copy
	offers := a.AdvertisedOptions
	if len(offers) == 0 {
		offers = d.runtimeOffers(a.RuntimeID)
	}
	matches := func(m wire.AutoMapping, field wire.AutoField) bool {
		return agentMatchesMapping(a, offers, &m, field, nil)
	}
	preferred := wire.Levels{}
	if a.Levels != nil {
		preferred = *a.Levels
	}
	if len(choosing) > 0 {
		if l := choosing[0].Model; l != nil {
			preferred.Model = l
		}
		if l := choosing[0].Permission; l != nil {
			preferred.Permission = l
		}
	}
	out := wire.Levels{}
	// The more particular cells first: Fast and Smart set a model, Balanced may set none.
	for _, l := range preferLevel([]string{"fast", "smart", "balanced"}, preferred.Model) {
		if matches(cellMapping(a.RuntimeID, wire.AutoFieldModel, l, &settings, offers), wire.AutoFieldModel) {
			m := wire.ModelLevel(l)
			out.Model = &m
			break
		}
	}
	out.Permission = matchPermission(a, offers, &settings, preferred.Permission, d.agentAnswer(a))
	if a.Auto != nil && a.Auto.Levels.Permission != nil && out.Permission != nil &&
		*out.Permission == wire.PermissionLevelAsk && *a.Auto.Levels.Permission == wire.PermissionLevelPlan {
		out.Permission = a.Auto.Levels.Permission
	}
	if clientAnswered[a.RuntimeID] && a.ClientPermission != nil {
		c := *a.ClientPermission
		out.PermissionRequests = &c
	}
	return &out
}

// matchPermission is the permission level whose cell agent a has, the person's own level
// first. Ask and Approve for me can differ only in how the app answers requests (Grok,
// #8988), so the answer is compared first. When no cell has the agent's options and its
// answer (a cell the person moved), the options alone decide, as before.
func matchPermission(a *wire.Agent, offers []wire.ConfigOption, settings *wire.AutoSettings, preferred *wire.PermissionLevel,
	answer *wire.ClientPermissionMode) *wire.PermissionLevel {
	for _, answer := range []*wire.ClientPermissionMode{answer, nil} {
		for _, l := range preferLevel(permissionLevels, preferred) {
			m := cellMapping(a.RuntimeID, wire.AutoFieldPermission, l, settings, offers)
			if m.Mark == wire.AutoMarkNearestSafer && l == string(wire.PermissionLevelPlan) {
				// A runtime with no plan mode: its Ask cell is the same, and says it truly.
				continue
			}
			if answer != nil && m.Mark == wire.AutoMarkNearestSafer && (preferred == nil || string(*preferred) != l) {
				// A cell that copies another (OpenCode's Bypass is its Approve for me) is not a
				// level the person chose; the answer alone does not make it one.
				continue
			}
			if agentMatchesMapping(a, offers, &m, wire.AutoFieldPermission, answer) {
				p := wire.PermissionLevel(l)
				return &p
			}
		}
	}
	return nil
}

// preferLevel puts a kept level first in the order (#6822): two cells can set the same native
// options, and the person's choice stays ticked. The level is still matched to its cell above,
// so a level a mapping no longer gives rematches when the settings change (#5730).
func preferLevel[T ~string](levels []string, preferred *T) []string {
	if preferred == nil || !slices.Contains(levels, string(*preferred)) {
		return levels
	}
	name := string(*preferred)
	out := make([]string, 0, len(levels))
	out = append(out, name)
	for _, l := range levels {
		if l != name {
			out = append(out, l)
		}
	}
	return out
}

// agentOptionValue is the value of the option id on agent a: its start value, else the
// value the runtime says now, else "".
func agentOptionValue(a *wire.Agent, id string) string {
	if v, ok := a.StartOptions.Values[id]; ok {
		return stringValue(v)
	}
	for _, o := range a.AdvertisedOptions {
		if o.ID == id {
			return stringValue(o.CurrentValue)
		}
	}
	return ""
}

// agentAnswer is how the app answers agent a's permission requests now: its own answer, else
// the person's in Settings, as agentAlwaysApproves says it. It is nil on a runtime whose
// requests the app does not answer.
func (d *Daemon) agentAnswer(a *wire.Agent) *wire.ClientPermissionMode {
	if !clientAnswered[a.RuntimeID] {
		return nil
	}
	if d.agentAlwaysApproves(a) {
		return yesToAll
	}
	return requestCards
}

// agentMatchesMapping says if agent a has the native setting of cell mapping m for field.
// answer is how the app answers a's permission requests (agentAnswer); a permission cell
// that sets an answer matches only that answer (#8988). With answer nil, the answer is not
// compared.
func agentMatchesMapping(a *wire.Agent, offers []wire.ConfigOption, m *wire.AutoMapping, field wire.AutoField, answer *wire.ClientPermissionMode) bool {
	if m.Native == nil || m.Mark == wire.AutoMarkNotPossible {
		return false
	}
	if len(m.Native.Options) == 0 && field == wire.AutoFieldModel {
		// The runtime's own default: the agent set no model of its own.
		_, set := a.StartOptions.Values[modelOptionID(offers)]
		return !set
	}
	for k, v := range m.Native.Options {
		if agentOptionValue(a, k) != stringValue(v) {
			return false
		}
	}
	if field == wire.AutoFieldPermission && m.Native.ClientPermission != nil && answer != nil {
		return *answer == *m.Native.ClientPermission
	}
	return true
}

// setLevels is agents/setLevels: a running agent's model level or permission mode, mapped
// on its own runtime and set through agents/setOption, from its next step (Story 2).
func (d *Daemon) setLevels(ctx context.Context, r wire.SetLevelsRequest) (wire.Agent, error) {
	a := d.Store.Agent(r.AgentID)
	if a == nil {
		return wire.Agent{}, &Error{Code: CodeNoSuchAgent, Message: "That agent is not here."}
	}
	// The effective permissionMode rule (#2957, FR-008): a direct choice looser than the
	// ceiling is refused, as this call always is the person's or an agent's own, not a
	// helper or workflow's start that could fall to it instead (resolveLevels).
	if r.Levels.Permission != nil {
		if ceiling, layer, ok := d.effectivePermissionMode(); ok &&
			policylayers.PermissionModeOrder(*r.Levels.Permission) < policylayers.PermissionModeOrder(ceiling) {
			return wire.Agent{}, policyRefusal("policy", "permissionMode", "Your policy allows at most "+permissionWord(ceiling)+".", nil, *layer)
		}
	}
	settings := d.autoSettings()
	offers := a.AdvertisedOptions
	if len(offers) == 0 {
		offers = d.runtimeOffers(a.RuntimeID)
	}
	cells := levelCells(a.RuntimeID, wire.Levels{Model: r.Levels.Model, Permission: r.Levels.Permission}, nil, &settings, offers)
	if why := cantHonour(cells); why != "" {
		return wire.Agent{}, Invalid("%s has %s.", runtimeName(a.RuntimeID), why)
	}
	n := nativeOf(cells)
	// The mode cell answers permission requests on a named runtime too (FR-018); an explicit
	// per-agent Permission requests choice wins over the mapped answer.
	client := n.ClientPermission
	if r.Levels.PermissionRequests != nil && clientAnswered[a.RuntimeID] {
		c := *r.Levels.PermissionRequests
		client = &c
	}
	if client != nil && *client == wire.ClientPermissionModeAlwaysApprove {
		if err := d.alwaysApproveRefusal(); err != nil {
			return wire.Agent{}, err
		}
	}
	for _, k := range slices.Sorted(maps.Keys(n.Options)) {
		if _, err := d.setOption(ctx, wire.SetOptionRequest{AgentID: a.ID, OptionID: k, Value: n.Options[k]}); err != nil {
			return wire.Agent{}, err
		}
	}
	if client != nil {
		c := *client
		d.change(a.ID, func(a *wire.Agent) { a.ClientPermission = &c })
	}
	d.change(a.ID, func(a *wire.Agent) {
		if a.Auto != nil {
			if r.Levels.Model != nil {
				a.Auto.Levels.Model = r.Levels.Model
			}
			if r.Levels.Permission != nil {
				a.Auto.Levels.Permission = r.Levels.Permission
			}
		}
		a.Levels = d.matchLevels(a, r.Levels)
	})
	return *d.Store.Agent(a.ID), nil
}

// setClientPermission is agents/setClientPermission: the agent's own answer to permission
// requests, nil to follow Settings (FR-019).
func (d *Daemon) setClientPermission(r wire.SetClientPermissionRequest) (wire.Agent, error) {
	a := d.Store.Agent(r.AgentID)
	if a == nil {
		return wire.Agent{}, &Error{Code: CodeNoSuchAgent, Message: "That agent is not here."}
	}
	if !clientAnswered[a.RuntimeID] {
		return wire.Agent{}, Invalid("%s asks by its permission mode; the app does not answer its requests.", runtimeName(a.RuntimeID))
	}
	if r.Mode != nil && clientPermissionMode(string(*r.Mode)) == wire.ClientPermissionModeAlwaysApprove {
		if err := d.alwaysApproveRefusal(); err != nil {
			return wire.Agent{}, err
		}
	}
	d.change(a.ID, func(a *wire.Agent) {
		if r.Mode == nil {
			a.ClientPermission = nil
		} else {
			m := clientPermissionMode(string(*r.Mode))
			a.ClientPermission = &m
		}
		a.Levels = d.matchLevels(a)
	})
	return *d.Store.Agent(a.ID), nil
}

// autoPreview is auto/preview: what Auto would pick now, for the chooser's "Picks Claude
// now" and the menus' "Balanced: Sonnet on Claude".
func (d *Daemon) autoPreview(r wire.AutoPreviewRequest) wire.AutoPreview {
	var needs wire.ACPPromptCapabilities
	if r.Needs != nil {
		needs = *r.Needs
	}
	id, native, skipped := d.pickRuntime(d.autoLevels(r.Levels), r.Sandbox, needs, "", d.autoSettings(), false, nil)
	out := wire.AutoPreview{Skipped: skipped}
	if id != "" {
		out.RuntimeID, out.Native = &id, &native
	}
	return out
}

func (d *Daemon) registerAuto() {
	On(d, wire.CallAutoState, func(ctx context.Context, c *Client, _ wire.Empty) (wire.AutoSettings, error) {
		return d.autoSettings(), nil
	})
	On(d, wire.CallAutoSet, func(ctx context.Context, c *Client, s wire.AutoSettings) (wire.AutoSettings, error) {
		d.settingsMu.Lock()
		defer d.settingsMu.Unlock()
		here := d.autoSettings()
		s.SelectionMode, s.Weights, s.SelectionRevision = here.SelectionMode, here.Weights, here.SelectionRevision
		s.AllowanceContinuation = here.AllowanceContinuation
		return d.setAutoSettings(s)
	})
	On(d, wire.CallAutoMappings, func(ctx context.Context, c *Client, _ wire.Empty) (wire.AutoMappings, error) {
		return d.autoMappings(), nil
	})
	On(d, wire.CallAutoPreview, func(ctx context.Context, c *Client, r wire.AutoPreviewRequest) (wire.AutoPreview, error) {
		return d.autoPreview(r), nil
	})
	On(d, wire.CallAgentsSetLevels, func(ctx context.Context, c *Client, r wire.SetLevelsRequest) (wire.Agent, error) {
		return d.setLevels(ctx, r)
	})
	On(d, wire.CallAgentsSetClientPermission, func(ctx context.Context, c *Client, r wire.SetClientPermissionRequest) (wire.Agent, error) {
		return d.setClientPermission(r)
	})
}

// autoNote is the line an Auto agent's chat starts with: what it picked, and why not the
// runtimes before it.
func autoNote(p *wire.AutoPick) string {
	s := "Auto picked " + runtimeName(p.RuntimeID) + "."
	parts := make([]string, 0, len(p.Skipped))
	for _, k := range p.Skipped {
		parts = append(parts, runtimeName(k.RuntimeID)+": "+k.Reason)
	}
	if len(parts) > 0 {
		s += " Not used: " + strings.Join(parts, "; ") + "."
	}
	return s
}

// resolveLevels is a start's levels made the runtime's own settings (#2658): on Auto, the
// runtime is picked first (FR-006); then the model and mode cells fill the options the start
// did not set itself. It returns the pick, for an Auto start, the agent's own answer to
// permission requests, when the start gives one, and a note for the chat when the
// effective permissionMode rule (#2957, FR-008) capped a looser choice.
func (d *Daemon) resolveLevels(r *wire.StartRequest, by startedBy) (pick *wire.AutoPick, client *wire.ClientPermissionMode, note string, err error) {
	auto := r.RuntimeID == autoRuntimeID
	if !auto && r.Levels == nil {
		return nil, nil, "", nil
	}
	settings := d.autoSettings()
	if by.replaces != nil {
		settings.Excluded = append(slices.Clone(settings.Excluded), by.replaces.RuntimeID)
	}
	levels := wire.Levels{}
	if r.Levels != nil {
		levels = *r.Levels
	}
	askOnly := false
	if auto {
		levels = d.autoLevels(r.Levels)
		// On Auto, permission requests follow the permission mode (FR-010), but no further
		// than a start that asks for Request cards (a helper whose starter asks).
		askOnly = levels.PermissionRequests != nil && *levels.PermissionRequests == wire.ClientPermissionModeDefault
		levels.PermissionRequests = nil
	}
	note, err = d.permissionLevelCeiling(&levels, by)
	if err != nil {
		return nil, nil, "", err
	}
	if !auto {
		// The ceiling can lower what was asked for: keep the effective levels on the request,
		// so the new agent starts at the level it will run with (#6822).
		r.Levels = &levels
	}
	if auto {
		smoke := r.Prompt == hostsetup.SmokePrompt
		id, native, skipped := d.pickRuntime(levels, r.Sandbox, needsOf(r.Attachments), r.Cwd, settings, smoke, rand.Int64N)
		if id == "" {
			return nil, nil, "", noRuntime(skipped)
		}
		r.RuntimeID = id
		if smoke && id == "opencode" {
			r.StartOptions.Values = map[string]wire.JSONValue{"model": native.Options["model"]}
		}
		if r.Sandbox != nil && native.Sandbox != nil {
			s := *native.Sandbox
			r.Sandbox = &s
		}
		pick = &wire.AutoPick{RuntimeID: id, Levels: levels, Native: native, Skipped: skipped}
	}
	if pick != nil && settings.SelectionMode != nil && *settings.SelectionMode == wire.AutoSelectionModeWeighted {
		values := maps.Clone(pick.Native.Options)
		if values == nil {
			values = map[string]wire.JSONValue{}
		}
		maps.Copy(values, r.StartOptions.Values)
		r.StartOptions.Values, client = values, pick.Native.ClientPermission
	} else {
		r.StartOptions.Values, client = applyLevels(r.RuntimeID, levels, r.StartOptions.Values, &settings, d.runtimeOffers(r.RuntimeID))
	}
	if askOnly && client != nil {
		client = requestCards
	}
	return pick, client, note, nil
}

// The words in workflow files and start_session (#2658): the shared values in lower case
// with hyphens.
var (
	modelLevelWords      = map[string]wire.ModelLevel{"fast": wire.ModelLevelFast, "balanced": wire.ModelLevelBalanced, "smart": wire.ModelLevelSmart}
	permissionLevelWords = map[string]wire.PermissionLevel{"plan": wire.PermissionLevelPlan, "ask": wire.PermissionLevelAsk, "approve-for-me": wire.PermissionLevelApproveForMe, "bypass-permissions": wire.PermissionLevelBypassPermissions}
	requestWords         = map[string]wire.ClientPermissionMode{"request-cards": wire.ClientPermissionModeDefault, "yes-to-all": wire.ClientPermissionModeAlwaysApprove}
	sandboxWords         = map[string]wire.SandboxChoice{"default": wire.SandboxChoiceRuntime, "runtime": wire.SandboxChoiceOn, "none": wire.SandboxChoiceOff}
	// A runtime's own permission modes that Auto takes as a level (#2873), so a file
	// written for Claude runs the same on Auto.
	permissionAliases = map[string]wire.PermissionLevel{"default": wire.PermissionLevelAsk, "auto": wire.PermissionLevelApproveForMe, "bypassPermissions": wire.PermissionLevelBypassPermissions}
)

// permissionWord is a permission level in a file's words.
func permissionWord(p wire.PermissionLevel) string {
	for w, l := range permissionLevelWords {
		if l == p {
			return w
		}
	}
	return string(p)
}

// fileLevels is a workflow's or a helper's model, permission mode, permission requests and
// sandbox: the shared words become levels, and anything else stays the runtime's own value.
// On Auto a runtime's own model or mode is refused: Auto cannot map one runtime's name onto
// another (Story 5). The exceptions are the modes in permissionAliases (#2873).
func fileLevels(runtimeID, model string, mode *string, requests, sandbox string) (levels *wire.Levels, nativeModel string, nativeMode *string, box *wire.SandboxChoice, err error) {
	auto := runtimeID == autoRuntimeID
	l := wire.Levels{}
	set := false
	if model != "" {
		if m, ok := modelLevelWords[model]; ok {
			l.Model, set = &m, true
		} else if auto {
			return nil, "", nil, nil, Invalid("`runtime: auto` takes `model: fast`, `balanced` or `smart`, not %s", model)
		} else {
			nativeModel = model
		}
	}
	if mode != nil && *mode != "" {
		if p, ok := permissionLevelWords[*mode]; ok {
			l.Permission, set = &p, true
		} else if p, ok := permissionAliases[*mode]; ok && auto {
			l.Permission, set = &p, true
		} else if auto {
			return nil, "", nil, nil, Invalid("`runtime: auto` takes `permission-mode: plan`, `ask`, `approve-for-me` or `bypass-permissions`, not %s", *mode)
		} else {
			nativeMode = mode
		}
	}
	if requests != "" {
		r, ok := requestWords[requests]
		if !ok {
			return nil, "", nil, nil, Invalid("`permission-requests:` is `request-cards` or `yes-to-all`, not %s", requests)
		}
		l.PermissionRequests, set = &r, true
	}
	if sandbox != "" {
		s, ok := sandboxWords[sandbox]
		if !ok {
			return nil, "", nil, nil, Invalid("`sandbox:` is `default`, `runtime` or `none`, not %s", sandbox)
		}
		box = &s
	}
	if set || auto {
		levels = &l
	}
	return levels, nativeModel, nativeMode, box, nil
}

// effortOptionID is the runtime's effort option, from what it last offered.
func effortOptionID(offers []wire.ConfigOption) string {
	for _, o := range offers {
		if o.Type == "select" && o.Category != nil && *o.Category == "thought_level" {
			return o.ID
		}
	}
	return ""
}
