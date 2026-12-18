// Package lineage is the graph of the SDLC (#2348, spec 2348-lineage): typed nodes (an
// issue, a pull request, a session, a workflow run, a commit, ...) and typed links between
// them (works-on, opens, fixes, ...). Many-to-many needs nothing more: a node is in the
// graph while a link names it.
//
// A session node also has a state (#4274): working, waiting, needs-you, stopped, archived or
// deleted, each change with its time, so the graph says what each session is doing now.
//
// Store is the one way in, for reads and writes, so a graph database can replace the files
// later (Alex, 2026-10-22). Files is today's store: an append-only <root>/lineage.jsonl.
// On open, one read of that log builds three maps in memory (#7701, the decision on #7698):
// the latest snapshot of each ref, the edges from each ref, and the edges to each ref. The
// maps are a cache. They are not a file of their own. Rebuild reads the log again and calls
// no forge.
package lineage

import (
	"bytes"
	"cmp"
	"errors"
	"fmt"
	"log"
	"os"
	"path/filepath"
	"regexp"
	"slices"
	"sort"
	"sync"
	"time"

	"github.com/agentloops-dev/agent-loops/Go/internal/agentsd/diskjson"
	"github.com/agentloops-dev/agent-loops/Go/internal/agentsd/store"
	"github.com/agentloops-dev/agent-loops/Go/internal/repoalias"
	"github.com/agentloops-dev/agent-loops/Go/wire"
)

// The kinds of node and the relationships and sources this build makes. The lists are
// open: a kind, relationship or source from a newer build is kept as it is.
const (
	KindIssue       = "issue"
	KindPR          = "pr"
	KindSession     = "session"
	KindWorkflowRun = "workflow-run"
	KindCommit      = "commit"
	KindFile        = "file"
	KindBranch      = "branch"
	KindWorkflow    = "workflow"
	KindRelease     = "release"
	KindArtifact    = "artifact"
	// KindDoc is a doc behind the work (#3308): a file under specs/ or docs/, or a docs page.
	KindDoc  = "doc"
	KindGoal = "goal"
	KindLane = "lane"
	// KindCIRun is a forge's CI run (#3581): a GitHub Actions run or a GitLab pipeline. Not
	// KindWorkflowRun, which is an Agents workflow's run.
	KindCIRun = "ci-run"
	// KindHealth is a health signal (#3585): a Sentry issue, sentry:<org>/<issue id>.
	KindHealth = "health"
	// KindDeploy is one try to put a version into an environment (#5241, spec 5239-deploy-model):
	// github:deploy:<owner>/<repo>#<deployment id>, from the deploy.* events. Its artifact, state,
	// start and end are details, not links. KindEnvironment is where it went:
	// github:environment:<owner>/<repo>#<name>. Before #5241 a deploy node was an artifact
	// (testflight:<bundle id>/<build>, appstore:<bundle id>/<version>, #3584, #3657), part-of a
	// KindTarget, target:testflight:<bundle id>; those are still read until they age out.
	KindDeploy      = "deploy"
	KindEnvironment = "environment"
	KindTarget      = "target"

	RelWorksOn = "works-on"
	RelOpens   = "opens"
	RelFixes   = "fixes"
	RelStarted = "started"
	RelReviews = "reviews"
	RelCloses  = "closes"
	RelPartOf  = "part-of"
	// RelBlockedBy is an issue blocked by another issue, and RelReferences is an issue or a
	// pull request that names an issue, a pull request, a goal or a lane (#7698). The index stores
	// them as it stores any other link: it does not give them a map of their own.
	RelBlockedBy  = "blocked-by"
	RelReferences = "references"
	// RelReads and RelLinksTo are a session that read a doc, or named it in what it said (#3308).
	RelReads   = "reads"
	RelLinksTo = "links-to"
	// RelBuilds is a CI run that builds a PR, or the release of the tag it ran on (#3581).
	RelBuilds = "builds"
	// RelSeenIn is a health signal seen in a release or a deploy (#3585).
	RelSeenIn = "seen-in"
	// RelDeploys is a deploy that puts out a release, or a commit when no v* tag names it (#5241).
	// The deploy is part-of its environment, and the CI run that ran it builds it.
	RelDeploys   = "deploys"
	RelBuiltFrom = "built-from"
	RelUsedBy    = "used-by"
	// RelBrings is a deploy that brings a PR (#5241): the PRs between the last deploy that
	// succeeded in the same environment and this one. Computed for a walk's answer, never stored.
	RelBrings = "brings"
	// RelLive and RelNext are an environment's deploys whose versions run there now (at is
	// since when), and that wait or run to go there next (at is when they began), as GitOps
	// Promoter's active and proposed (#5246). Computed for a walk's answer, never stored.
	RelLive = "live"
	RelNext = "next"
	// RelDeployedAs is the old link of a release to a deploy (#3584), and of a TestFlight build to
	// its App Store version (#3657). Nothing makes it since #5241; it is read until it ages out.
	RelDeployedAs = "deployed-as"
	// RelReports is an issue filed for a health signal, or commented on for it (#3586).
	RelReports = "reports"

	SourceStart  = "start"
	SourceBranch = "branch"
	SourcePRBody = "pr-body"
	SourceHelper = "helper"
	SourceAgent  = "agent"
	SourcePerson = "person"
	// SourceForge is a link the forge says, such as an issue part-of its parent epic (#3582).
	SourceForge = "forge"
	// SourceHealth is a link a health source says, such as Sentry's release of an issue (#3585).
	SourceHealth = "health"
	// SourceComputed is a link the host works out for an answer and never stores (#5241).
	SourceComputed = "computed"
)

// The bounds (#2348; "Bound data, not concurrency"). An ended link is kept KeepEnded after
// its end; at most MostLinks are kept, the oldest ended ones going first, then the oldest
// active ones. A change of state is kept KeepEnded too, except each node's latest; at most
// MostStates are kept, the oldest that are not a node's latest going first (#4274). An
// answer holds at most MostAnswer links or states, and a walk reaches at most MostNodes
// nodes, at most MostDepth links away.
const (
	KeepEnded     = 90 * 24 * time.Hour
	MostLinks     = 20_000
	MostStates    = 20_000
	MostSnapshots = 20_000
	MostAnswer    = 500
	MostNodes     = 500
	MostDepth     = 4
	DefaultDepth  = 2
	// rewriteMargin is how many lines past the links kept the file may grow before it is
	// written again whole.
	rewriteMargin = 2_000
)

// Store is the lineage graph, for reads and writes.
type Store interface {
	Snapshot(ref string) (Snapshot, bool)
	Snapshots() []Snapshot
	Reverse(n wire.LineageNode) []wire.LineageLink
	PutSnapshot(s Snapshot) error
	MergeSnapshot(s Snapshot, edges []wire.LineageLinkRequest, at time.Time) ([]wire.LineageLink, error)

	// Link starts a link at at. When the same link (from, to, rel) is active already, it
	// is the answer, unchanged.
	Link(r wire.LineageLinkRequest, at time.Time) (wire.LineageLink, error)
	// End ends the active link from, to, rel at at, and says it; none when it was not active.
	End(r wire.LineageEndRequest, at time.Time) ([]wire.LineageLink, error)
	// Links is a node's links, either way, newest first, at most MostAnswer.
	Links(n wire.LineageNode) wire.LineageLinks
	// ActiveFrom is the active links from a node with relation rel, newest start first, out
	// of all its links, not only the newest MostAnswer (#6530): an issue of a long lane has
	// more, and its part-of link is among the oldest.
	ActiveFrom(n wire.LineageNode, rel string) []wire.LineageLink
	// Walk is the graph within depth links of a node, either way, with the state now of
	// each node in it that has one.
	Walk(n wire.LineageNode, depth int) wire.LineageGraph
	// SetState records that a node's state changed to state at at (#4274), unless it is in
	// that state already, and says whether it recorded it. Links says a node's changes.
	SetState(n wire.LineageNode, state wire.LineageSessionStateName, at time.Time) (bool, error)
	// All is every link and every change of state kept, each oldest first: a machine's
	// whole send to its control plane (#4275).
	All() ([]wire.LineageLink, []wire.LineageStateChange)
	// Prune drops what is past the bounds now, not only at open or on a long append
	// (#3649), and says how many links it dropped.
	Prune() int
	// Canon is a node as the store names it (#4800): the full ref form, and an agents node
	// (a session, a workflow, a workflow's run) with the topic the store has for its id.
	Canon(n wire.LineageNode) wire.LineageNode
	// Close writes what is left and lets the file go.
	Close() error
}

// Topics is the topic of an agents node whose old form did not say it (#4800): the project
// repo of a session, by its id, or of a workflow, by its folder and name. "" when it is not
// known. Open asks it only for the lines it reads in the old form.
type Topics func(kind, id string) string

// Full is a node in the full ref form (#4800, spec 4724-event-bus, "A ref"): a ref in the old
// form is read through wire.RefFromLineage, with topic as the project of an agents node; a
// form it does not know is kept as it is.
func Full(n wire.LineageNode, topic string) wire.LineageNode {
	if r, ok := wire.RefFromLineage(n.Kind, n.Ref, wire.RefContext{Topic: topic}); ok {
		n.Ref = r.String()
	}
	return n
}

// ParseNode is a node's ref, parsed; ok is false for a ref that is not in the full form.
func ParseNode(n wire.LineageNode) (wire.Ref, bool) {
	r, err := wire.ParseRef(n.Ref)
	return r, err == nil
}

// agentsKey is an agents node's identity: its type and id. Its topic is not part of it, so
// a session written with its project and read without one is one node.
func agentsKey(r wire.Ref) string { return r.Type + "#" + r.ID }

var (
	kindPattern = regexp.MustCompile(`^[a-z][a-z0-9-]{0,39}$`)
	refPattern  = regexp.MustCompile(`^[a-z][a-z0-9-]{0,19}:\S`)
)

// maxRef bounds a ref, so one line stays small.
const maxRef = 512

// lineMost is the most one line of the file is, its new line not counted (#7247). A larger change
// is refused, and a larger line read is one that cannot be read.
const lineMost = 4 << 10

// CheckNode says what is wrong with a node's kind or ref, or nil.
func CheckNode(n wire.LineageNode) error { return checkNode(n) }

// CheckWord says what is wrong with a relationship or a source, or nil.
func CheckWord(what, w string) error { return checkWord(what, w) }

func checkNode(n wire.LineageNode) error {
	if !kindPattern.MatchString(n.Kind) {
		return fmt.Errorf("kind %q: want lower case letters, digits and -, such as issue or workflow-run", n.Kind)
	}
	if len(n.Ref) > maxRef || !refPattern.MatchString(n.Ref) {
		return fmt.Errorf("ref %q: want provider:type:topic#id, such as github:issue:alexec/agents#123", n.Ref)
	}
	return nil
}

func checkWord(what, w string) error {
	if !kindPattern.MatchString(w) {
		return fmt.Errorf("%s %q: want lower case letters, digits and -, such as works-on", what, w)
	}
	return nil
}

// line is one line of lineage.jsonl: a link started, a link ended, a node's change of
// state (with At), or a copied node's snapshot. A snapshot line carries no edges (#7698).
type line struct {
	Link     *wire.LineageLink       `json:"link,omitempty"`
	End      *wire.LineageEndRequest `json:"end,omitempty"`
	State    *stateLine              `json:"state,omitempty"`
	Snapshot *Snapshot               `json:"snapshot,omitempty"`
	At       *wire.Date              `json:"at,omitempty"`
}

type stateLine struct {
	Node  wire.LineageNode             `json:"node"`
	State wire.LineageSessionStateName `json:"state"`
}

// change is a node's change of state, as Files keeps it.
type change struct {
	node wire.LineageNode
	wire.LineageSessionState
}

type key struct {
	from, to wire.LineageNode
	rel      string
}

func keyOf(l *wire.LineageLink) key { return key{l.From, l.To, l.Rel} }

// Files is the store as files: every change is one line appended to path, and the file is
// written again whole, through a temporary file and a rename, when it has grown well past
// what is kept.
type Files struct {
	mu   sync.Mutex
	path string
	// links is every link kept, oldest start first.
	links []wire.LineageLink
	// active is the index in links of each active link.
	active map[key]int
	// snapshots, forward and reverse are the in-memory index (#7701). snapshots is the
	// latest copied node for each ref. forward is the indexes in links of the edges from a
	// ref, oldest first; reverse is the edges to it. Delete them and Rebuild reads the log
	// again. Nothing writes the maps as a file.
	snapshots map[string]Snapshot
	forward   map[string][]int
	reverse   map[string][]int
	// states is every change of state kept, oldest first; stateOf is the indexes in states
	// of each node's changes.
	states  []change
	stateOf map[wire.LineageNode][]int
	// agentsTopic is the topic of each agents node in links and states, by agentsKey.
	agentsTopic map[string]string
	// topics is how OpenWith reads an agents node in the old ref form. Rebuild uses it.
	topics   Topics
	appended int
	file     *os.File
	now      func() time.Time
}

// Open reads path, keeping what it can: a line it cannot read is left out and the file set
// aside beside it, and a torn last line is dropped.
//
// A line in the old ref form (before #4800) is read in the full form, topics saying the
// project of an agents node, and the file is written again in it.
func Open(path string, now func() time.Time) *Files { return OpenWith(path, now, nil) }

// OpenWith is Open, with topics for the agents nodes of lines in the old form.
func OpenWith(path string, now func() time.Time, topics Topics) *Files {
	f := &Files{path: path, now: now, topics: topics, agentsTopic: map[string]string{}}
	f.rebuildLocked()
	return f
}

// Rebuild drops the in-memory index and builds it again from one read of the log. It
// calls no forge. The answers match an open of the same file.
func (f *Files) Rebuild() {
	f.mu.Lock()
	defer f.mu.Unlock()
	f.rebuildLocked()
}

// rebuildLocked is Open's read. Under mu, or before the store is shared. It reads the
// log once, keeps the latest snapshot of each ref, and indexes the edges both ways.
func (f *Files) rebuildLocked() {
	data, err := os.ReadFile(f.path)
	if err != nil && !errors.Is(err, os.ErrNotExist) {
		log.Printf("%s: %v; starting with no links", filepath.Base(f.path), err)
	}
	// A fresh read names agents nodes as the file does, not as an older index did.
	f.agentsTopic = map[string]string{}
	ld := fileLoad{f: f, topics: f.topics, active: map[key]int{}}
	raws := bytes.Split(data, []byte("\n"))
	for len(raws) > 0 && len(raws[len(raws)-1]) == 0 {
		raws = raws[:len(raws)-1]
	}
	for i, raw := range raws {
		if len(raw) > 0 {
			ld.read(raw, i == len(raws)-1)
		}
	}
	if ld.unreadable > 0 {
		aside := fmt.Sprintf("%s.unreadable-%d", f.path, f.now().Unix())
		// store-bounds: kind=blob; size=100MiB of a file's copies (the newest stays whatever its size); count=3; age=90d; applied=on write and hourly sweep
		if err := os.WriteFile(aside, data, 0o644); err != nil { //nolint:gosec // G306: the same mode as the lineage file it keeps
			log.Printf("%s: could not keep the unreadable file as %s: %v", filepath.Base(f.path), filepath.Base(aside), err)
		}
		store.TrimSetAsides(f.path)
		log.Printf("%s: %d lines could not be read; the file is kept as %s", filepath.Base(f.path), ld.unreadable, filepath.Base(aside))
	}
	f.links, f.states, f.snapshots = ld.links, ld.states, ld.snapshots
	f.appended = len(raws)
	if f.prune() || ld.unreadable > 0 || ld.converted {
		f.rewrite()
	} else {
		f.index()
	}
}

// fileLoad is what a read of a lineage file has so far: the links (the open ones by key
// in active), the latest snapshot of each ref, the session states, the unreadable lines,
// and whether a node was converted to its full form.
type fileLoad struct {
	f          *Files
	topics     Topics
	converted  bool
	links      []wire.LineageLink
	states     []change
	snapshots  map[string]Snapshot
	active     map[key]int
	unreadable int
}

// read reads one line of the file. An unreadable line counts, except the last, which a
// write cut short.
func (ld *fileLoad) read(raw []byte, last bool) {
	var l line
	bad := len(raw) > lineMost || diskjson.Unmarshal(raw, &l) != nil
	if !bad {
		ld.fullLine(&l)
	}
	if (bad || !ld.apply(l)) && !last {
		ld.unreadable++
	}
}

// fullLine puts the nodes of a line in their full form.
func (ld *fileLoad) fullLine(l *line) {
	switch {
	case l.Link != nil:
		ld.full(&l.Link.From)
		ld.full(&l.Link.To)
	case l.End != nil:
		ld.full(&l.End.From)
		ld.full(&l.End.To)
	case l.State != nil:
		ld.full(&l.State.Node)
	case l.Snapshot != nil:
		n := wire.LineageNode{Kind: l.Snapshot.Type, Ref: l.Snapshot.Ref}
		ld.full(&n)
		l.Snapshot.Type, l.Snapshot.Ref = n.Kind, n.Ref
	}
}

// full puts a node in its full form. A node named again only by a repo's move (#4957) does
// not write the file again.
func (ld *fileLoad) full(n *wire.LineageNode) {
	f := ld.f
	if _, ok := ParseNode(*n); ok {
		if m := f.canonLocked(*n); m != *n {
			ld.converted = ld.converted || f.unaliasedLocked(*n) != *n
			*n = m
		}
		f.noteTopic(*n)
		return
	}
	topic := ""
	if r, ok := wire.RefFromLineage(n.Kind, n.Ref, wire.RefContext{}); ok && r.Provider == "agents" && ld.topics != nil {
		topic = ld.topics(n.Kind, r.ID)
	}
	if m := f.canonLocked(Full(*n, topic)); m != *n {
		*n, ld.converted = m, true
	}
	f.noteTopic(*n)
}

// apply applies a read line: a link, the end of an open link, a session's state, or a
// copied node's snapshot. It returns false for a line that is none of them. A later
// snapshot for the same ref replaces the one kept.
func (ld *fileLoad) apply(l line) bool {
	switch {
	case l.Link != nil && checkNode(l.Link.From) == nil && checkNode(l.Link.To) == nil:
		// A rewritten file holds ended links whole.
		k := keyOf(l.Link)
		if l.Link.EndedAt == nil {
			if _, on := ld.active[k]; on {
				return true
			}
			ld.active[k] = len(ld.links)
		}
		ld.links = append(ld.links, *l.Link)
	case l.End != nil && l.At != nil:
		k := key{l.End.From, l.End.To, l.End.Rel}
		if i, on := ld.active[k]; on {
			at := *l.At
			ld.links[i].EndedAt = &at
			delete(ld.active, k)
		}
	case l.State != nil && l.At != nil && checkNode(l.State.Node) == nil:
		ld.states = append(ld.states, change{l.State.Node, wire.LineageSessionState{State: l.State.State, At: *l.At}})
	case l.Snapshot != nil && knownSnapshotState(l.Snapshot.State) &&
		checkNode(wire.LineageNode{Kind: l.Snapshot.Type, Ref: l.Snapshot.Ref}) == nil:
		s := *l.Snapshot
		s.Title = BoundSnapshotTitle(s.Title)
		s.Labels = boundLabels(s.Labels)
		if ld.snapshots == nil {
			ld.snapshots = map[string]Snapshot{}
		}
		ld.snapshots[s.Ref] = s
	default:
		return false
	}
	return true
}

// index makes active, the forward and reverse edges, and stateOf again from links and
// states. snapshots is left as the read or the writes left it: it is not built from links.
func (f *Files) index() {
	f.active = map[key]int{}
	f.forward = map[string][]int{}
	f.reverse = map[string][]int{}
	f.stateOf = map[wire.LineageNode][]int{}
	f.agentsTopic = map[string]string{}
	for i, c := range f.states {
		f.stateOf[c.node] = append(f.stateOf[c.node], i)
		f.noteTopic(c.node)
	}
	for ref := range f.snapshots {
		f.noteTopic(wire.LineageNode{Kind: f.snapshots[ref].Type, Ref: f.snapshots[ref].Ref})
	}
	for i, l := range f.links {
		if l.EndedAt == nil {
			f.active[keyOf(&l)] = i
		}
		f.addEdge(i, &l)
		f.noteTopic(l.From)
		f.noteTopic(l.To)
	}
}

// noteTopic keeps the topic of n when it is an agents node the store has none for. Under mu.
func (f *Files) noteTopic(n wire.LineageNode) {
	if r, ok := ParseNode(n); ok && r.Provider == "agents" {
		if _, known := f.agentsTopic[agentsKey(r)]; !known {
			f.agentsTopic[agentsKey(r)] = r.Topic
		}
	}
}

// Canon is n in the full form, with the topic the store has for an agents node's id.
func (f *Files) Canon(n wire.LineageNode) wire.LineageNode {
	f.mu.Lock()
	defer f.mu.Unlock()
	return f.canonLocked(n)
}

// canonLocked is Canon, under mu: a ref in the old form is read in the full form, and an
// agents node takes the topic the store has for its id, so it is one node whatever topic it
// is named with.
//
// A repo whose owner moved (#4957) is named by its name now, so a node stored before the
// move and one named after it are one node.
func (f *Files) canonLocked(n wire.LineageNode) wire.LineageNode { return f.canonWith(n, true) }

// unaliasedLocked is canonLocked with no repo's move: what the file would say.
func (f *Files) unaliasedLocked(n wire.LineageNode) wire.LineageNode { return f.canonWith(n, false) }

func (f *Files) canonWith(n wire.LineageNode, alias bool) wire.LineageNode {
	n = Full(n, "")
	r, ok := ParseNode(n)
	if !ok {
		return n
	}
	if moved := repoalias.Ref(r); alias && moved != r && moved.Check() == nil {
		r = moved
		n.Ref = r.String()
	}
	if r.Provider != "agents" {
		return n
	}
	if topic, known := f.agentsTopic[agentsKey(r)]; known && topic != r.Topic {
		if alias {
			topic = repoalias.Topic(r.Provider, topic)
		} else if topic == repoalias.Topic(r.Provider, r.Topic) {
			return n // only the move names it apart
		}
		r.Topic = topic
		n.Ref = r.String()
	}
	return n
}

// Realias names every node again by its repo's name now, in memory only, after the book of
// moved repos changed (#4957): links that are then the same link are one.
func (f *Files) Realias() {
	f.mu.Lock()
	defer f.mu.Unlock()
	f.agentsTopic = map[string]string{}
	for i := range f.states {
		f.states[i].node = f.canonLocked(f.states[i].node)
	}
	seen := map[key]bool{}
	links := f.links[:0]
	for _, l := range f.links {
		l.From, l.To = f.canonLocked(l.From), f.canonLocked(l.To)
		if l.EndedAt == nil {
			if seen[keyOf(&l)] {
				continue
			}
			seen[keyOf(&l)] = true
		}
		links = append(links, l)
	}
	f.links = links
	f.snapshots = f.aliasedSnapshots()
	f.index()
}

// aliasedSnapshots names each snapshot by its repo's name now. Two that become one ref
// keep the later forge time.
func (f *Files) aliasedSnapshots() map[string]Snapshot {
	if len(f.snapshots) == 0 {
		return f.snapshots
	}
	next := make(map[string]Snapshot, len(f.snapshots))
	for ref := range f.snapshots {
		s := f.snapshots[ref]
		n := f.canonLocked(wire.LineageNode{Kind: s.Type, Ref: s.Ref})
		s.Type, s.Ref = n.Kind, n.Ref
		if have, ok := next[s.Ref]; ok && have.UpdatedAt > s.UpdatedAt {
			continue
		}
		next[s.Ref] = s
	}
	return next
}

// removedKindMilestone is the kind of a forge milestone's node, which #3878 removed: prune
// drops each link from or to one, and a milestone's shipped-in link to its release.
const removedKindMilestone = "milestone"

// prune drops what Bound drops, and the states past their bounds. It says whether it
// dropped any.
func (f *Files) prune() bool {
	kept := Bound(f.links, f.now())
	dropped := len(kept) != len(f.links)
	f.links = kept
	statesDropped := f.pruneStates()
	snapshotsDropped := f.pruneSnapshots()
	return dropped || statesDropped || snapshotsDropped
}

// pruneSnapshots keeps the most recent copied nodes. Older refs remain resolvable on demand.
func (f *Files) pruneSnapshots() bool {
	over := len(f.snapshots) - MostSnapshots
	if over <= 0 {
		return false
	}
	oldest := make([]Snapshot, 0, len(f.snapshots))
	for ref := range f.snapshots {
		oldest = append(oldest, f.snapshots[ref])
	}
	slices.SortFunc(oldest, func(a, b Snapshot) int {
		return cmp.Or(cmp.Compare(a.UpdatedAt, b.UpdatedAt), cmp.Compare(a.Ref, b.Ref))
	})
	for ix := range oldest[:over] {
		s := &oldest[ix]
		delete(f.snapshots, s.Ref)
	}
	return true
}

// Bound is links, oldest start first, within the bounds at now: the links of a removed
// kind go, the ended links past KeepEnded, then the oldest past MostLinks, ended ones
// first. The control plane's copy of a machine's links (#4275) is bounded by it too. links
// is not changed.
func Bound(links []wire.LineageLink, now time.Time) []wire.LineageLink {
	oldest := wire.DateOf(now.Add(-KeepEnded))
	kept := links[:0:0]
	for _, l := range links {
		if l.From.Kind == removedKindMilestone || l.To.Kind == removedKindMilestone {
			continue
		}
		if l.EndedAt == nil || *l.EndedAt >= oldest {
			kept = append(kept, l)
		}
	}
	if over := len(kept) - MostLinks; over > 0 {
		gone := map[int]bool{}
		for i := 0; i < len(kept) && len(gone) < over; i++ {
			if kept[i].EndedAt != nil {
				gone[i] = true
			}
		}
		for i := 0; i < len(kept) && len(gone) < over; i++ {
			gone[i] = true
		}
		var left []wire.LineageLink
		for i, l := range kept {
			if !gone[i] {
				left = append(left, l)
			}
		}
		kept = left
	}
	return kept
}

// pruneStates drops the changes of state past KeepEnded that are not their node's latest,
// then the oldest past MostStates, those that are not a node's latest first. It says
// whether it dropped any.
func (f *Files) pruneStates() bool {
	oldest := wire.DateOf(f.now().Add(-KeepEnded))
	latest := map[wire.LineageNode]int{}
	for i, c := range f.states {
		latest[c.node] = i
	}
	gone := map[int]bool{}
	for i, c := range f.states {
		if c.At < oldest && latest[c.node] != i {
			gone[i] = true
		}
	}
	over := len(f.states) - len(gone) - MostStates
	for i := 0; i < len(f.states) && over > 0; i++ {
		if !gone[i] && latest[f.states[i].node] != i {
			gone[i] = true
			over--
		}
	}
	for i := 0; i < len(f.states) && over > 0; i++ {
		if !gone[i] {
			gone[i] = true
			over--
		}
	}
	if len(gone) == 0 {
		return false
	}
	kept := make([]change, 0, len(f.states)-len(gone))
	for i, c := range f.states {
		if !gone[i] {
			kept = append(kept, c)
		}
	}
	f.states = kept
	return true
}

func encode(l line) []byte {
	b, err := diskjson.Marshal(l)
	if err != nil {
		log.Printf("lineage: encode: %v", err)
		return nil
	}
	return append(b, '\n')
}

// rewrite writes every link kept, ended ones whole, then every change of state kept, then
// one snapshot line per ref, and indexes them again. The maps themselves are not a file.
func (f *Files) rewrite() {
	var buf bytes.Buffer
	for _, l := range f.links {
		buf.Write(encode(line{Link: &l}))
	}
	for _, c := range f.states {
		at := c.At
		buf.Write(encode(line{State: &stateLine{c.node, c.State}, At: &at}))
	}
	refs := make([]string, 0, len(f.snapshots))
	for ref := range f.snapshots {
		refs = append(refs, ref)
	}
	sort.Strings(refs)
	for _, ref := range refs {
		s := f.snapshots[ref]
		buf.Write(encode(line{Snapshot: &s}))
	}
	if f.file != nil {
		f.file.Close()
		f.file = nil
	}
	// store-bounds: not a store: the file written again, declared where its lines are appended
	if err := store.WriteAtomically(f.path, buf.Bytes(), 0o644); err != nil {
		log.Printf("%s: could not rewrite: %v", filepath.Base(f.path), err)
	}
	f.appended = len(f.links) + len(f.states) + len(f.snapshots)
	f.index()
}

// append writes one line with one write on an O_APPEND descriptor, so it lands whole; a
// file left ending in a torn line is given a newline first. The change is in links before,
// so a file written again whole here holds it.
func (f *Files) append(l line) error { return f.appendLine(l, true) }

func (f *Files) appendLine(l line, compact bool) error {
	// A poll can append past the maintenance threshold, but must leave compaction
	// to the existing store maintenance.
	if !compact && f.appended >= MostLinks+MostStates+MostSnapshots+2*rewriteMargin {
		return fmt.Errorf("lineage poll must wait for store maintenance: %w", store.ErrLimit)
	}
	b := encode(l)
	if b == nil {
		return errors.New("could not encode the link")
	}
	if len(b)-1 > lineMost {
		return fmt.Errorf("a line of %s is at most %d bytes: %w", filepath.Base(f.path), lineMost, store.ErrLimit)
	}
	if f.file == nil {
		if err := os.MkdirAll(filepath.Dir(f.path), 0o755); err != nil { //nolint:gosec // G301: as readable as the lineage file in it
			return err
		}
		// store-bounds: kind=graph; size=251MiB; age=until-deleted; applied=on write (line size and poll append ceiling refused), at open and hourly sweep
		file, err := os.OpenFile(f.path, os.O_WRONLY|os.O_APPEND|os.O_CREATE, 0o644)
		if err != nil {
			return err
		}
		if endsTorn(f.path) {
			if _, err := file.WriteString("\n"); err != nil {
				_ = file.Close() // the write failed already; that is the error to give
				return err
			}
		}
		f.file = file
	}
	if _, err := f.file.Write(b); err != nil {
		f.file.Close()
		f.file = nil
		return err
	}
	f.appended++
	kept := len(f.links) + len(f.states) + len(f.snapshots)
	if compact && (f.appended > kept+rewriteMargin || len(f.links) > MostLinks+rewriteMargin/2 ||
		len(f.states) > MostStates+rewriteMargin/2 || len(f.snapshots) > MostSnapshots+rewriteMargin/2) {
		f.prune()
		f.rewrite()
	}
	return nil
}

// Prune says how many links it dropped; changes of state it drops are not counted.
func (f *Files) Prune() int {
	f.mu.Lock()
	defer f.mu.Unlock()
	before := len(f.links)
	if !f.prune() && f.appended <= len(f.links)+len(f.states)+len(f.snapshots)+rewriteMargin {
		return 0
	}
	f.rewrite()
	return before - len(f.links)
}

func endsTorn(path string) bool {
	r, err := os.Open(path)
	if err != nil {
		return false
	}
	defer r.Close()
	st, err := r.Stat()
	if err != nil || st.Size() == 0 {
		return false
	}
	last := make([]byte, 1)
	_, err = r.ReadAt(last, st.Size()-1)
	return err == nil && last[0] != '\n'
}

func (f *Files) Link(r wire.LineageLinkRequest, at time.Time) (wire.LineageLink, error) { //nolint:gocritic // hugeParam: the Store interface takes the request as a value
	if err := checkNode(r.From); err != nil {
		return wire.LineageLink{}, err
	}
	if err := checkNode(r.To); err != nil {
		return wire.LineageLink{}, err
	}
	if err := checkWord("rel", r.Rel); err != nil {
		return wire.LineageLink{}, err
	}
	if err := checkWord("source", r.Source); err != nil {
		return wire.LineageLink{}, err
	}
	f.mu.Lock()
	defer f.mu.Unlock()
	return f.linkLocked(&r, at, true)
}

func (f *Files) linkLocked(r *wire.LineageLinkRequest, at time.Time, compact bool) (wire.LineageLink, error) {
	r.From, r.To = f.canonLocked(r.From), f.canonLocked(r.To)
	l := wire.LineageLink{From: r.From, To: r.To, Rel: r.Rel, Source: r.Source, At: wire.DateOf(at).Millis()}
	k := keyOf(&l)
	if i, on := f.active[k]; on {
		return f.links[i], nil
	}
	i := len(f.links)
	f.links = append(f.links, l)
	f.active[k] = i
	f.addEdge(i, &l)
	f.noteTopic(l.From)
	f.noteTopic(l.To)
	if err := f.appendLine(line{Link: &l}, compact); err != nil {
		// Not written, so not kept: the write failed before any rewrite.
		f.links = f.links[:i]
		f.index()
		return wire.LineageLink{}, err
	}
	return l, nil
}

func (f *Files) End(r wire.LineageEndRequest, at time.Time) ([]wire.LineageLink, error) { //nolint:gocritic // hugeParam: the Store interface takes the request as a value
	f.mu.Lock()
	defer f.mu.Unlock()
	return f.endLocked(&r, at, true)
}

func (f *Files) endLocked(r *wire.LineageEndRequest, at time.Time, compact bool) ([]wire.LineageLink, error) {
	r.From, r.To = f.canonLocked(r.From), f.canonLocked(r.To)
	k := key{r.From, r.To, r.Rel}
	i, on := f.active[k]
	if !on {
		return []wire.LineageLink{}, nil
	}
	end := wire.DateOf(at)
	f.links[i].EndedAt = &end
	delete(f.active, k)
	ended := f.links[i]
	if err := f.appendLine(line{End: r, At: &end}, compact); err != nil {
		f.links[i].EndedAt = nil
		f.active[k] = i
		return nil, err
	}
	return []wire.LineageLink{ended}, nil
}

func (f *Files) SetState(n wire.LineageNode, state wire.LineageSessionStateName, at time.Time) (bool, error) {
	if err := checkNode(n); err != nil {
		return false, err
	}
	f.mu.Lock()
	defer f.mu.Unlock()
	n = f.canonLocked(n)
	if s, ok := f.stateNow(n); ok && s.State == state {
		return false, nil
	}
	c := change{n, wire.LineageSessionState{State: state, At: wire.DateOf(at)}}
	i := len(f.states)
	f.states = append(f.states, c)
	f.stateOf[n] = append(f.stateOf[n], i)
	f.noteTopic(n)
	if err := f.append(line{State: &stateLine{n, state}, At: &c.At}); err != nil {
		f.states = f.states[:i]
		f.index()
		return false, err
	}
	return true, nil
}

// stateNow is a node's latest change of state. Under mu.
func (f *Files) stateNow(n wire.LineageNode) (wire.LineageSessionState, bool) {
	idx := f.stateOf[n]
	if len(idx) == 0 {
		return wire.LineageSessionState{}, false
	}
	return f.states[idx[len(idx)-1]].LineageSessionState, true
}

// linksOf is the indexes in links of a node's links, newest start first, read from the
// forward and reverse indexes. Under mu. A link counts when this node is one of its ends,
// so another kind that shares the ref is not this node.
func (f *Files) linksOf(n wire.LineageNode) []int {
	raw := mergeNewest(f.forward[n.Ref], f.reverse[n.Ref])
	out := make([]int, 0, len(raw))
	for _, i := range raw {
		if l := f.links[i]; l.From == n || l.To == n {
			out = append(out, i)
		}
	}
	return out
}

func (f *Files) Links(n wire.LineageNode) wire.LineageLinks {
	f.mu.Lock()
	defer f.mu.Unlock()
	n = f.canonLocked(n)
	idx := f.linksOf(n)
	out := wire.LineageLinks{Links: make([]wire.LineageLink, 0, min(len(idx), MostAnswer))}
	for _, i := range idx[:min(len(idx), MostAnswer)] {
		out.Links = append(out.Links, f.links[i])
	}
	if len(idx) > MostAnswer {
		t := true
		out.Limited = &t
	}
	states := f.stateOf[n]
	for i := len(states) - 1; i >= 0 && len(out.States) < MostAnswer; i-- {
		out.States = append(out.States, f.states[states[i]].LineageSessionState)
	}
	return out
}

func (f *Files) ActiveFrom(n wire.LineageNode, rel string) []wire.LineageLink {
	f.mu.Lock()
	defer f.mu.Unlock()
	n = f.canonLocked(n)
	return f.edges(f.forward[n.Ref], func(l wire.LineageLink) bool {
		return l.From == n && l.Rel == rel && l.EndedAt == nil
	})
}

func (f *Files) All() ([]wire.LineageLink, []wire.LineageStateChange) {
	f.mu.Lock()
	defer f.mu.Unlock()
	states := make([]wire.LineageStateChange, 0, len(f.states))
	for _, c := range f.states {
		states = append(states, wire.LineageStateChange{Node: c.node, State: c.State, At: c.At})
	}
	return append([]wire.LineageLink(nil), f.links...), states
}

func (f *Files) Walk(n wire.LineageNode, depth int) wire.LineageGraph {
	f.mu.Lock()
	defer f.mu.Unlock()
	return WalkOver(f.links, f.linksOf, f.stateNow, f.canonLocked(n), depth)
}

// WalkOver is the graph within depth links of n, either way, over links: linksOf is the
// indexes in links of a node's links, newest start first, and stateNow a node's latest state.
// A machine's own walk and the control plane's walk of its merged copy (#4276) are both this.
func WalkOver(links []wire.LineageLink, linksOf func(wire.LineageNode) []int,
	stateNow func(wire.LineageNode) (wire.LineageSessionState, bool), n wire.LineageNode, depth int) wire.LineageGraph {
	if depth <= 0 {
		depth = DefaultDepth
	}
	depth = min(depth, MostDepth)
	w := walk{links: links, seen: map[wire.LineageNode]bool{n: true}, went: map[int]bool{},
		g: wire.LineageGraph{Nodes: []wire.LineageNode{n}, Links: []wire.LineageLink{}}}
	edge := []wire.LineageNode{n}
	for range depth {
		var next []wire.LineageNode
		for _, at := range edge {
			for _, i := range linksOf(at) {
				next = w.follow(at, i, next)
			}
		}
		edge = next
	}
	g := w.g
	sort.SliceStable(g.Links, func(i, j int) bool { return g.Links[i].At > g.Links[j].At })
	for _, n := range g.Nodes {
		if s, ok := stateNow(n); ok {
			if g.States == nil {
				g.States = map[string]wire.LineageSessionState{}
			}
			g.States[n.Ref] = s
		}
	}
	if w.limited {
		g.Limited = &w.limited
	}
	return g
}

// walk is a WalkOver under way: the graph so far, the nodes seen, the links gone along, and
// whether MostNodes cut it short.
type walk struct {
	links   []wire.LineageLink
	g       wire.LineageGraph
	seen    map[wire.LineageNode]bool
	went    map[int]bool
	limited bool
}

// follow goes along link i from the node at, once, and returns next with the node at its
// other end added when the walk goes on through it.
func (w *walk) follow(at wire.LineageNode, i int, next []wire.LineageNode) []wire.LineageNode {
	if w.went[i] {
		return next
	}
	l := w.links[i]
	other := l.To
	if other == at {
		other = l.From
	}
	if !w.seen[other] {
		if len(w.g.Nodes) >= MostNodes {
			w.limited = true
			return next
		}
		w.seen[other] = true
		w.g.Nodes = append(w.g.Nodes, other)
		// A doc is a leaf (#3308): many sessions read the same one, and the walk
		// does not go through it to their work.
		if other.Kind != KindDoc {
			next = append(next, other)
		}
	}
	w.went[i] = true
	w.g.Links = append(w.g.Links, l)
	return next
}

func (f *Files) Close() error {
	f.mu.Lock()
	defer f.mu.Unlock()
	if f.file == nil {
		return nil
	}
	err := f.file.Close()
	f.file = nil
	return err
}
