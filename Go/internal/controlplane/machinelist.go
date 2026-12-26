package controlplane

import (
	"encoding/base64"
	"slices"
	"sort"
	"strconv"
	"strings"
	"time"
	"unicode"

	"golang.org/x/mod/semver"

	"github.com/agentloops-dev/agent-loops/Go/internal/controlplane/records"
	"github.com/agentloops-dev/agent-loops/Go/wire"
)

// machineListCap is the most machines or kept requests one answer holds (#5283).
const machineListCap = 200

// machineFacts is what machines/list filters and sorts a machine by, read without building
// its whole row; the row is built only for the machines on the page.
type machineFacts struct {
	record    records.MachineRecord
	state     string
	os        string
	arch      string
	provider  string
	labels    []string
	automatic []string
	version   string
	lastSeen  time.Time
	// pool is the warm pool that holds it until a claim (#10625).
	pool *wire.MachineWarmPool
}

func (m *Methods) machineFactsOf(h *records.MachineRecord, groupName string) machineFacts {
	state, _ := m.router.Described(h.ID)["state"].(string)
	f := machineFacts{record: *h, state: state, version: h.Version, lastSeen: m.router.LastSeen(h.ID)}
	f.os, f.arch = h.OSArch()
	f.automatic = autoLabels(h, groupName)
	f.labels = machineLabels(h, f.automatic)
	f.provider = machineProvider(h)
	return f
}

// machineFilter is the filters of a machines/list query, ready to match.
type machineFilter struct {
	query, state, provider, os, arch, version string
	group                                     string
	environment                               wire.MachineEnvironment
	labels                                    []string
}

func newMachineFilter(q *wire.MachineListQuery) machineFilter {
	f := machineFilter{query: strings.ToLower(strings.TrimSpace(deref(q.Query)))}
	f.state, f.provider, f.version = deref(q.State), deref(q.Provider), deref(q.Version)
	f.os, f.arch = factFilter(deref(q.Os), wire.NormalOS), factFilter(deref(q.Arch), wire.NormalArch)
	f.labels = q.Labels
	f.group, f.environment = deref(q.Group), deref(q.Environment)
	return f
}

func (f *machineFilter) matches(m *machineFacts, except string) bool {
	if f.group != "" && deref(m.record.Group) != f.group {
		return false
	}
	if f.environment != "" && m.record.EffectiveEnvironment() != f.environment {
		return false
	}
	if except != "state" && f.state != "" && m.state != f.state {
		return false
	}
	if except != "provider" && f.provider != "" && !strings.EqualFold(m.provider, f.provider) {
		return false
	}
	if except != "os" && f.os != "" && f.os != factOrUnknown(m.os) {
		return false
	}
	if except != "arch" && f.arch != "" && f.arch != factOrUnknown(m.arch) {
		return false
	}
	if except != "version" && f.version != "" && m.version != f.version {
		return false
	}
	if except != "labels" {
		for _, want := range f.labels {
			if !hasLabel(m.labels, want) {
				return false
			}
		}
	}
	if f.query != "" && !m.matchesQuery(f.query) {
		return false
	}
	return true
}

// factFilter is an os or arch filter in its normal form: macos is darwin, x86_64 is amd64.
// unknown stays unknown; a value that is no os or arch at all is kept, so it matches nothing.
func factFilter(value string, normal func(string) string) string {
	if value == "" || strings.EqualFold(value, wire.UnknownFact) {
		return strings.ToLower(value)
	}
	if n := normal(value); n != "" {
		return n
	}
	return value
}

// factOrUnknown is an os or arch as its facet and filter name it: unknown when not known.
func factOrUnknown(value string) string {
	if value == "" {
		return wire.UnknownFact
	}
	return value
}

func hasLabel(labels []string, want string) bool {
	want = labelAlias(want)
	for _, l := range labels {
		if strings.EqualFold(l, want) {
			return true
		}
	}
	return false
}

func (m *machineFacts) matchesQuery(q string) bool {
	if strings.Contains(strings.ToLower(m.record.Name), q) || strings.Contains(strings.ToLower(m.record.ID), q) {
		return true
	}
	for _, l := range m.labels {
		if strings.Contains(strings.ToLower(l), q) {
			return true
		}
	}
	return false
}

// listMachines answers machines/list (#5283). With no filter, sort, limit or cursor it is the
// plain array of up to machineListCap machines by name, as it was; otherwise a MachineList.
func (m *Methods) listMachines(facts []machineFacts, q *wire.MachineListQuery) (any, error) {
	plain := q.Query == nil && q.State == nil && len(q.Labels) == 0 && q.Provider == nil && q.Os == nil && q.Arch == nil &&
		q.Group == nil && q.Environment == nil && q.Version == nil && q.Sort == nil && q.Limit == nil && q.Cursor == nil
	if q.Environment != nil && !records.ValidMachineEnvironment(*q.Environment) {
		return nil, fail(invalidParams, "Choose development, test, staging or production.")
	}
	sortKey := deref(q.Sort)
	if sortKey == "" {
		sortKey = "name"
	}
	if !slicesContains([]string{"name", "state", "lastSeen", "version", "os", "arch", "provider"}, sortKey) {
		return nil, fail(invalidParams, "machines/list: sort is name, state, lastSeen, version, os, arch or provider.")
	}
	limit := machineListCap
	if q.Limit != nil && *q.Limit >= 1 && *q.Limit < machineListCap {
		limit = int(*q.Limit)
	}
	offset, err := pageOffset(q.Cursor)
	if err != nil {
		return nil, err
	}
	filter := newMachineFilter(q)
	var shown []machineFacts
	for i := range facts {
		f := &facts[i]
		if filter.matches(f, "") {
			shown = append(shown, *f)
		}
	}
	sortMachines(shown, sortKey)
	page := shown[min(offset, len(shown)):]
	var next *string
	if len(page) > limit {
		page = page[:limit]
		c := pageCursor(offset + limit)
		next = &c
	}
	rows := make([]wire.ControlMachine, 0, len(page))
	for i := range page {
		f := &page[i]
		row := m.hostRowWithLabels(&f.record, f.labels, f.automatic)
		if f.pool != nil {
			// Its set-up's steps are the claim's, not yet run: the row says the pool's
			// state instead (#7110).
			row.WarmPool, row.Setup = f.pool, nil
		}
		rows = append(rows, row)
	}
	if plain {
		return rows, nil
	}
	return wire.MachineList{Machines: rows, Next: next, Total: int64(len(shown)), Counts: filter.counts(facts)}, nil
}

// counts applies the other filters to each facet so its alternatives stay visible.
func (filter *machineFilter) counts(facts []machineFacts) wire.MachineCounts {
	counts := wire.MachineCounts{State: map[string]int64{}, Labels: map[string]int64{}, Provider: map[string]int64{},
		Os: map[string]int64{}, Arch: map[string]int64{}, Version: map[string]int64{}}
	for i := range facts {
		f := &facts[i]
		if filter.matches(f, "state") && f.state != "" {
			counts.State[f.state]++
		}
		if filter.matches(f, "labels") {
			for _, l := range f.labels {
				counts.Labels[l]++
			}
		}
		if filter.matches(f, "provider") && f.provider != "" {
			counts.Provider[f.provider]++
		}
		if filter.matches(f, "os") {
			counts.Os[factOrUnknown(f.os)]++
		}
		if filter.matches(f, "arch") {
			counts.Arch[factOrUnknown(f.arch)]++
		}
		if filter.matches(f, "version") && f.version != "" {
			counts.Version[f.version]++
		}
	}
	return counts
}

func slicesContains(list []string, s string) bool {
	for _, x := range list {
		if x == s {
			return true
		}
	}
	return false
}

// stateRank puts the machines that need a look first, when sorted by state.
func stateRank(state string) int {
	switch state {
	case "failed":
		return 0
	case "needsUpdate":
		return 1
	case "offline":
		return 2
	case "connecting":
		return 3
	case "online":
		return 4
	}
	return 5
}

func sortMachines(list []machineFacts, by string) {
	byName := func(a, b machineFacts) int {
		if c := strings.Compare(strings.ToLower(a.record.Name), strings.ToLower(b.record.Name)); c != 0 {
			return c
		}
		return strings.Compare(a.record.ID, b.record.ID)
	}
	sort.SliceStable(list, func(i, j int) bool {
		a, b := list[i], list[j]
		switch by {
		case "state":
			if ra, rb := stateRank(a.state), stateRank(b.state); ra != rb {
				return ra < rb
			}
		case "lastSeen":
			if !a.lastSeen.Equal(b.lastSeen) {
				return a.lastSeen.After(b.lastSeen)
			}
		case "version":
			if c := compareVersions(a.version, b.version); c != 0 {
				return c < 0
			}
		case "os":
			if c := compareKnownFirst(a.os, b.os); c != 0 {
				return c < 0
			}
		case "arch":
			if c := compareKnownFirst(a.arch, b.arch); c != 0 {
				return c < 0
			}
		case "provider":
			if c := compareKnownFirst(a.provider, b.provider); c != 0 {
				return c < 0
			}
		}
		return byName(a, b) < 0
	})
}

// compareKnownFirst orders two values a to z, with "" (not known, or none) last.
func compareKnownFirst(a, b string) int {
	switch {
	case a == b:
		return 0
	case a == "":
		return 1
	case b == "":
		return -1
	}
	return strings.Compare(a, b)
}

// compareVersions sorts other build strings first, then SemVer, then empty strings.
func compareVersions(a, b string) int {
	if a == b {
		return 0
	}
	if a == "" {
		return 1
	}
	if b == "" {
		return -1
	}
	va, vb := "v"+strings.TrimPrefix(a, "v"), "v"+strings.TrimPrefix(b, "v")
	if semver.IsValid(va) || semver.IsValid(vb) {
		return semver.Compare(va, vb)
	}
	if c := slices.Compare(versionParts(a), versionParts(b)); c != 0 {
		return c
	}
	return strings.Compare(a, b)
}

func versionParts(v string) []int {
	fields := strings.FieldsFunc(v, func(r rune) bool { return !unicode.IsDigit(r) })
	out := make([]int, 0, len(fields))
	for _, field := range fields {
		n, _ := strconv.Atoi(field)
		out = append(out, n)
	}
	return out
}

// pageCursor and pageOffset make and read the opaque cursor of a page: where it starts.
func pageCursor(offset int) string {
	return base64.RawURLEncoding.EncodeToString([]byte(strconv.Itoa(offset)))
}

func pageOffset(cursor *string) (int, error) {
	if cursor == nil || *cursor == "" {
		return 0, nil
	}
	raw, err := base64.RawURLEncoding.DecodeString(*cursor)
	if err == nil {
		if n, convErr := strconv.Atoi(string(raw)); convErr == nil && n >= 0 {
			return n, nil
		}
	}
	return 0, fail(invalidParams, "That page cursor is not one this control plane gave.")
}
