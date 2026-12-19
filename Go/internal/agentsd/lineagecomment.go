package agentsd

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"log"
	"math"
	"net/url"
	"os"
	"os/exec"
	"path/filepath"
	"sort"
	"strconv"
	"strings"
	"sync"
	"time"

	"github.com/agentloops-dev/agent-loops/Go/internal/lineage"
	"github.com/agentloops-dev/agent-loops/Go/wire"
)

// The cost on a pull request when it merges (#2352): when the host hears pr.merged for a
// folder whose .agents/folder.json says prCostComment, it posts one comment on the PR with
// what the work cost (the PR's own total and the issues it fixes), and edits that comment
// when more is banked on them later. It never adds a second one.
//
//   - Our store is the master; the comment is a copy (Alex, 2026-10-22). The numbers are
//     this machine's, as lineage/cost's are.
//   - The person's own gh (GitHub) or glab (GitLab) posts it, in the folder, as the Time
//     page asks gh for merged PRs; on Forgejo, Bitbucket and Azure DevOps, the person's
//     connection (lineageforgejo.go, lineagebitbucket.go, lineageazuredevops.go).
//   - The comment starts with prCommentMark, so a host that lost its record, or another
//     machine, finds the comment and edits it.
//   - The setting is read at each post and edit: turned off, the host stops editing.

const (
	prCommentMark = "<!-- agents-cost -->"
	// prCommentsKept bounds the file: the PRs merged longest ago go first.
	prCommentsKept = 500
	// prCommentKeep is how long after its merge a PR's comment is still edited.
	prCommentKeep       = 30 * 24 * time.Hour
	prCommentRetryAfter = 5 * time.Minute
	// prCommentBytes is the largest record, with its ref.
	prCommentBytes = 64 << 10
)

// prCommentAfter is how long the host waits after a change: the changes in it go in one edit.
var prCommentAfter = time.Minute

// prCommentRecord is one merged PR's comment.
type prCommentRecord struct {
	Folder string `json:"folder"`
	Forge  string `json:"forge"`
	Path   string `json:"path"`
	Number int    `json:"number"`
	// ID is the comment's (a GitHub issue comment, a GitLab note), once posted.
	ID       string    `json:"id,omitempty"`
	Body     string    `json:"body,omitempty"`
	MergedAt time.Time `json:"mergedAt"`
	// Pending stays set until the forge accepts the current body.
	Pending bool `json:"pending,omitempty"`
	// Parts is the nodes the body added up, by ref: a change to one edits the comment.
	Parts []string `json:"parts,omitempty"`
}

type prCommentFile struct {
	PRs map[string]*prCommentRecord `json:"prs"`
}

type prCommentBook struct {
	commentMu    sync.Mutex
	comments     *prCommentFile
	commentDirty map[string]bool
	commentTimer *time.Timer
	// commentRun keeps one post or edit at a time.
	commentRun sync.Mutex
}

func (d *Daemon) prCommentsPath() string {
	return filepath.Join(d.Store.Loc.Root, "lineage-comments.json")
}

func (d *Daemon) prCommentsLocked() *prCommentFile {
	if d.comments == nil {
		d.comments = &prCommentFile{}
		readStore(d.prCommentsPath(), d.comments, "the merged PRs' cost comments are not edited again")
		if d.comments.PRs == nil {
			d.comments.PRs = map[string]*prCommentRecord{}
		}
		// A file from before #4800 names its PRs and parts in the old ref form.
		prs := make(map[string]*prCommentRecord, len(d.comments.PRs))
		for ref, r := range d.comments.PRs {
			for i, p := range r.Parts {
				if full, ok := lineage.RefOfText(p); ok {
					r.Parts[i] = full.String()
				}
			}
			prs[lineage.FullRefText(lineage.KindPR, ref, "")] = r
		}
		d.comments.PRs = prs
		d.commentDirty = map[string]bool{}
	}
	return d.comments
}

// prCostCommentOf is a folder's setting, from .agents/folder.json as last approved.
func (d *Daemon) prCostCommentOf(folder string) wire.PRCostComment {
	m, err := d.approvedConfig(folder)
	if err != nil {
		return wire.PRCostCommentOff
	}
	switch v, _ := m["prCostComment"].(string); wire.PRCostComment(v) {
	case wire.PRCostCommentTokens:
		return wire.PRCostCommentTokens
	case wire.PRCostCommentCost:
		return wire.PRCostCommentCost
	case wire.PRCostCommentOff:
		// Nothing to do for these.
	}
	return wire.PRCostCommentOff
}

// prMerged notes a merged PR of repo for its comment, when a folder of that repo says to.
// It runs on the linker's goroutine, after the merge's own links.
func (d *Daemon) prMerged(repo forgeRepo, n int, pr wire.LineageNode) {
	// The comment is written by the forge's CLI (prCommenter), or its connection (connectionAsks).
	if !repo.asks() {
		return
	}
	folder := ""
	for _, f := range d.folderPaths() {
		if d.folderRepo(f) == repo && d.prCostCommentOf(f) != wire.PRCostCommentOff {
			folder = f
			break
		}
	}
	if folder == "" {
		return
	}
	d.commentMu.Lock()
	defer d.commentMu.Unlock()
	f := d.prCommentsLocked()
	r, ok := f.PRs[pr.Ref]
	if !ok {
		r = &prCommentRecord{Forge: repo.forge, Path: repo.path, Number: n}
		f.PRs[pr.Ref] = r
	}
	r.Folder, r.MergedAt = folder, nowFunc()
	r.Pending = true
	d.commentDirty[pr.Ref] = true
	d.saveCommentsLocked()
	d.schedulePRCommentsLocked(prCommentAfter)
}

// resumePRComments queues writes that were still pending when the host stopped.
func (d *Daemon) resumePRComments() {
	d.commentMu.Lock()
	defer d.commentMu.Unlock()
	now := nowFunc()
	for ref, r := range d.prCommentsLocked().PRs {
		if r.Pending && now.Sub(r.MergedAt) <= prCommentKeep {
			d.commentDirty[ref] = true
		}
	}
	d.schedulePRCommentsLocked(prCommentAfter)
}

// prCostChanged edits, soon, the comments that added up one of nodes.
func (d *Daemon) prCostChanged(nodes []wire.LineageNode) {
	d.commentMu.Lock()
	defer d.commentMu.Unlock()
	f := d.prCommentsLocked()
	if len(f.PRs) == 0 {
		return
	}
	changed := map[string]bool{}
	for _, n := range nodes {
		changed[n.Ref] = true
	}
	save := false
	for ref, r := range f.PRs {
		for _, p := range r.Parts {
			if changed[p] {
				d.commentDirty[ref] = true
				save = save || !r.Pending
				r.Pending = true
				break
			}
		}
	}
	if save {
		d.saveCommentsLocked()
	}
	d.schedulePRCommentsLocked(prCommentAfter)
}

func (d *Daemon) schedulePRCommentsLocked(after time.Duration) {
	if d.commentTimer == nil && len(d.commentDirty) > 0 {
		d.commentTimer = time.AfterFunc(after, d.jobFunc("pr cost comments", d.flushPRComments))
	}
}

// flushPRComments posts or edits each comment that changed.
func (d *Daemon) flushPRComments() {
	d.commentRun.Lock()
	defer d.commentRun.Unlock()
	d.commentMu.Lock()
	if d.commentTimer != nil {
		d.commentTimer.Stop()
	}
	d.commentTimer = nil
	f := d.prCommentsLocked()
	type job struct {
		ref string
		r   prCommentRecord
	}
	var jobs []job
	for ref := range d.commentDirty {
		if r, ok := f.PRs[ref]; ok {
			jobs = append(jobs, job{ref, *r})
		}
	}
	d.commentDirty = map[string]bool{}
	d.commentMu.Unlock()
	sort.Slice(jobs, func(i, j int) bool { return jobs[i].ref < jobs[j].ref })
	// The links once for every PR, not once each: a merge storm dirties many (#2976).
	if len(jobs) > 0 {
		d.workMu.Lock()
		d.refreshCostLinksLocked()
		d.workMu.Unlock()
	}

	now := nowFunc()
	var retry []string
	for i := range jobs {
		j := &jobs[i]
		r := j.r
		mode := d.prCostCommentOf(r.Folder)
		if mode == wire.PRCostCommentOff || now.Sub(r.MergedAt) > prCommentKeep {
			d.finishPRComment(j.ref, r.ID, r.Body)
			continue
		}
		pr := forgeRepo{r.Forge, r.Path}.pr(r.Number)
		body := d.prCostBody(j.ref, pr, mode)
		if body == r.Body {
			d.finishPRComment(j.ref, r.ID, body)
			continue
		}
		commenter := prCommenter
		if c, ok := d.connectionAsks(r.Forge); ok {
			commenter = c.costComment
		}
		id, err := commenter(d.ctx, r, body)
		if err != nil {
			log.Printf("lineage: the cost comment on %s was not posted: %v", pr.Ref, err)
			retry = append(retry, j.ref)
			continue
		}
		d.finishPRComment(j.ref, id, body)
	}
	d.commentMu.Lock()
	defer d.commentMu.Unlock()
	if len(jobs) > 0 {
		d.saveCommentsLocked()
	}
	for _, ref := range retry {
		if _, ok := f.PRs[ref]; ok {
			d.commentDirty[ref] = true
		}
	}
	d.schedulePRCommentsLocked(prCommentRetryAfter)
}

func (d *Daemon) finishPRComment(ref, id, body string) {
	d.commentMu.Lock()
	defer d.commentMu.Unlock()
	if r, ok := d.prCommentsLocked().PRs[ref]; ok {
		r.ID, r.Body = id, body
		r.Pending = d.commentDirty[ref]
	}
}

// bound holds a record to its largest: the body goes first, which the next change makes again,
// then the parts. It is false when the rest is still too large.
func (r *prCommentRecord) bound(key int) bool {
	if key+jsonSize(r) > prCommentBytes {
		r.Body = ""
	}
	if key+jsonSize(r) > prCommentBytes {
		r.Parts = nil
	}
	return key+jsonSize(r) <= prCommentBytes
}

// saveCommentsLocked writes the file, dropping the oldest PRs past the bounds.
func (d *Daemon) saveCommentsLocked() {
	f := d.prCommentsLocked()
	oldest := nowFunc().Add(-prCommentKeep)
	refs := make([]string, 0, len(f.PRs))
	for ref, r := range f.PRs {
		if r.MergedAt.Before(oldest) {
			delete(f.PRs, ref)
			delete(d.commentDirty, ref)
			continue
		}
		refs = append(refs, ref)
	}
	if over := len(refs) - prCommentsKept; over > 0 {
		sort.Slice(refs, func(i, j int) bool { return f.PRs[refs[i]].MergedAt.Before(f.PRs[refs[j]].MergedAt) })
		for _, ref := range refs[:over] {
			delete(f.PRs, ref)
			delete(d.commentDirty, ref)
		}
	}
	for ref, r := range f.PRs {
		if !r.bound(len(ref)) {
			log.Printf("lineage-comments.json: %.200q is too large to keep", ref)
			delete(f.PRs, ref)
			delete(d.commentDirty, ref)
		}
	}
	// store-bounds: kind=document; count=500; size=64KiB a PR; age=30d; applied=write
	if err := writeStore(d.prCommentsPath(), f); err != nil {
		log.Printf("lineage-comments.json: could not save: %v", err)
	}
}

// prCostBody reads the total and records its parts before more work can be banked.
// The caller refreshes the ledger's links first.
func (d *Daemon) prCostBody(ref string, pr wire.LineageNode, mode wire.PRCostComment) string {
	d.workMu.Lock()
	f := d.costLedgerLocked()
	c := f.Nodes[costKey(pr)]
	total, failed := blankLineageCost(), int64(0)
	lineage.AddCost(&total, c.Banked)
	if c.FailedChecks != nil {
		failed = *c.FailedChecks
	}
	parts := make([]wire.LineageNode, 0, 1+len(c.Fixes))
	parts = append(parts, pr)
	for _, ref := range c.Fixes {
		issue := wire.LineageNode{Kind: lineage.KindIssue, Ref: ref}
		parts = append(parts, issue)
		lineage.AddCost(&total, f.Nodes[costKey(issue)].Banked)
	}
	refs := make([]string, len(parts))
	for i, p := range parts {
		refs[i] = p.Ref
	}
	d.commentMu.Lock()
	if r := d.prCommentsLocked().PRs[ref]; r != nil {
		r.Parts = refs
	}
	d.commentMu.Unlock()
	d.workMu.Unlock()
	return prCostText(total, d.sessionsOn(parts), failed, mode, pr, parts[1:])
}

func blankLineageCost() wire.LineageCost { return wire.LineageCost{Cost: map[string]float64{}} }

// sessionsOn counts the sessions that worked on nodes, and the helpers they started.
func (d *Daemon) sessionsOn(nodes []wire.LineageNode) int {
	seen := map[wire.LineageNode]bool{}
	var next []wire.LineageNode
	for _, n := range nodes {
		for _, l := range d.lineage().Links(n).Links {
			if l.To == n && l.From.Kind == lineage.KindSession && !seen[l.From] {
				seen[l.From] = true
				next = append(next, l.From)
			}
		}
	}
	for range lineage.MostDepth {
		var helpers []wire.LineageNode
		for _, s := range next {
			for _, l := range d.lineage().Links(s).Links {
				if l.From == s && l.Rel == lineage.RelStarted && l.To.Kind == lineage.KindSession && !seen[l.To] {
					seen[l.To] = true
					helpers = append(helpers, l.To)
				}
			}
		}
		if len(helpers) == 0 {
			break
		}
		next = helpers
	}
	return len(seen)
}

// prCostText is the comment's Markdown. GitHub and GitLab draw the same table.
func prCostText(c wire.LineageCost, sessions int, failed int64, mode wire.PRCostComment, pr wire.LineageNode, issues []wire.LineageNode) string {
	var b strings.Builder
	b.WriteString(prCommentMark + "\n**What this cost**\n\n| | |\n| --- | --- |\n")
	if mode == wire.PRCostCommentCost {
		fmt.Fprintf(&b, "| Cost | %s |\n", amountsWords(c.Cost))
	}
	fmt.Fprintf(&b, "| Tokens | %s in, %s out |\n", tokenWords(c.InputTokens), tokenWords(c.OutputTokens))
	fmt.Fprintf(&b, "| Sessions | %d |\n", sessions)
	fmt.Fprintf(&b, "| Agent time | %s |\n", durationWords(c.WorkingSeconds))
	fmt.Fprintf(&b, "| Wait time | %s |\n", durationWords(c.WaitingSeconds))
	fmt.Fprintf(&b, "| Failed CI rounds | %d |\n", failed)
	if len(issues) > 0 {
		names := make([]string, len(issues))
		for i, n := range issues {
			names[i] = shortRef(n.Ref, pr.Ref)
		}
		fmt.Fprintf(&b, "\nWith the work on %s.\n", strings.Join(names, ", "))
	}
	b.WriteString("\nCounted by Dragon Rider from its own record. This comment is a copy of it, and is edited when more cost comes in.\n")
	return b.String()
}

// shortRef is an issue as the PR's page names it: #7 in the PR's own repo, owner/repo#7 in
// another; a GitLab merge request is !4. A ref that is not read is as it is.
func shortRef(ref, pr string) string {
	r, ok := lineage.RefOfText(ref)
	if !ok {
		return ref
	}
	mark := "#"
	if r.Type == "mr" {
		mark = "!"
	}
	if p, ok := lineage.RefOfText(pr); ok && p.Provider == r.Provider && p.Topic == r.Topic {
		return mark + r.ID
	}
	return r.Topic + mark + r.ID
}

// amountsWords is "$1.25", or "1.25 EUR", one amount for each currency.
func amountsWords(cost map[string]float64) string {
	if len(cost) == 0 {
		return costWords(0, "USD")
	}
	keys := make([]string, 0, len(cost))
	for k := range cost {
		keys = append(keys, k)
	}
	sort.Strings(keys)
	words := make([]string, len(keys))
	for i, k := range keys {
		words[i] = costWords(cost[k], k)
	}
	return strings.Join(words, " + ")
}

// tokenWords is 950, 12.3k or 1.2M.
func tokenWords(n int64) string {
	switch {
	case n >= 1_000_000:
		return strconv.FormatFloat(float64(n)/1_000_000, 'f', 1, 64) + "M"
	case n >= 1_000:
		return strconv.FormatFloat(float64(n)/1_000, 'f', 1, 64) + "k"
	}
	return strconv.FormatInt(n, 10)
}

// durationWords is 45s, 12m or 1h 5m.
func durationWords(seconds float64) string {
	s := int64(math.Round(seconds))
	switch {
	case s < 60:
		return fmt.Sprintf("%ds", s)
	case s < 3600:
		return fmt.Sprintf("%dm", s/60)
	}
	return fmt.Sprintf("%dh %dm", s/3600, s%3600/60)
}

// prCommenter posts the comment, or edits the one r.ID names or the one the PR already has,
// and says its id. Tests replace it.
var prCommenter = func(ctx context.Context, r prCommentRecord, body string) (string, error) {
	switch r.Forge {
	case "github":
		return githubCostComment(ctx, r, body)
	case "gitlab":
		return gitlabCostComment(ctx, r, body)
	}
	return "", fmt.Errorf("no comments on %s", r.Forge)
}

// forgeCLI is the person's gh or glab on the search path, or "".
func forgeCLI(name string) string {
	for _, dir := range searchPaths() {
		p := filepath.Join(dir, name)
		if info, err := os.Stat(p); err == nil && info.Mode()&0o111 != 0 {
			return p
		}
	}
	return ""
}

// runForgeCLI runs gh or glab in folder, with stdin, and says what it wrote.
func runForgeCLI(ctx context.Context, exe, folder string, stdin []byte, args ...string) ([]byte, error) {
	ctx, cancel := context.WithTimeout(ctx, 30*time.Second)
	defer cancel()
	cmd := exec.CommandContext(ctx, exe, args...)
	cmd.Dir = folder
	cmd.Env = append(os.Environ(), "GH_PROMPT_DISABLED=1", "GH_NO_UPDATE_NOTIFIER=1", "NO_COLOR=1", "GLAB_NO_PROMPT=1")
	if stdin != nil {
		cmd.Stdin = bytes.NewReader(stdin)
	}
	var out, errs bytes.Buffer
	cmd.Stdout, cmd.Stderr = &out, &errs
	if err := cmd.Run(); err != nil {
		if line, _, _ := strings.Cut(strings.TrimSpace(errs.String()), "\n"); line != "" {
			return nil, errors.New(line)
		}
		return nil, err
	}
	return out.Bytes(), nil
}

type forgeComment struct {
	ID   json.Number `json:"id"`
	Body string      `json:"body"`
}

// markedComment is the id of the first of comments that starts with prCommentMark.
func markedComment(comments []forgeComment) string {
	for _, c := range comments {
		if strings.HasPrefix(c.Body, prCommentMark) {
			return c.ID.String()
		}
	}
	return ""
}

func githubCostComment(ctx context.Context, r prCommentRecord, body string) (string, error) { //nolint:gocritic // hugeParam: the body changes its own copy
	gh := forgeCLI("gh")
	if gh == "" {
		return "", errors.New("gh is not installed")
	}
	repo := "repos/" + r.Path
	in, _ := json.Marshal(map[string]string{"body": body})
	id := r.ID
	if id == "" {
		// One JSON array a page: --jq makes each comment a line.
		out, err := runForgeCLI(ctx, gh, r.Folder, nil, "api", "--paginate", fmt.Sprintf("%s/issues/%d/comments", repo, r.Number),
			"--jq", ".[] | {id, body}")
		if err != nil {
			return "", err
		}
		var found []forgeComment
		dec := json.NewDecoder(bytes.NewReader(out))
		dec.UseNumber()
		for dec.More() {
			var c forgeComment
			if dec.Decode(&c) != nil {
				break
			}
			found = append(found, c)
		}
		id = markedComment(found)
	}
	args := []string{"api", "-X", "POST", fmt.Sprintf("%s/issues/%d/comments", repo, r.Number)}
	if id != "" {
		args = []string{"api", "-X", "PATCH", fmt.Sprintf("%s/issues/comments/%s", repo, id)}
	}
	out, err := runForgeCLI(ctx, gh, r.Folder, in, append(args, "--input", "-")...)
	if err != nil && id != "" && r.ID != "" && strings.Contains(err.Error(), "Not Found") {
		// The comment was deleted: post it again.
		r.ID = ""
		return githubCostComment(ctx, r, body)
	}
	if err != nil {
		return "", err
	}
	return commentID(out)
}

func gitlabCostComment(ctx context.Context, r prCommentRecord, body string) (string, error) { //nolint:gocritic // hugeParam: the body changes its own copy
	glab := forgeCLI("glab")
	if glab == "" {
		return "", errors.New("glab is not installed")
	}
	notes := fmt.Sprintf("projects/%s/merge_requests/%d/notes", url.PathEscape(r.Path), r.Number)
	in, _ := json.Marshal(map[string]string{"body": body})
	id := r.ID
	if id == "" {
		out, err := runForgeCLI(ctx, glab, r.Folder, nil, "api", notes+"?per_page=100&sort=asc")
		if err != nil {
			return "", err
		}
		var found []forgeComment
		dec := json.NewDecoder(bytes.NewReader(out))
		dec.UseNumber()
		if dec.Decode(&found) == nil {
			id = markedComment(found)
		}
	}
	args := []string{"api", "-X", "POST", notes}
	if id != "" {
		args = []string{"api", "-X", "PUT", notes + "/" + id}
	}
	out, err := runForgeCLI(ctx, glab, r.Folder, in, append(args, "-H", "Content-Type: application/json", "--input", "-")...)
	if err != nil && id != "" && r.ID != "" && strings.Contains(err.Error(), "404") {
		r.ID = ""
		return gitlabCostComment(ctx, r, body)
	}
	if err != nil {
		return "", err
	}
	return commentID(out)
}

func commentID(out []byte) (string, error) {
	var c forgeComment
	dec := json.NewDecoder(bytes.NewReader(out))
	dec.UseNumber()
	if err := dec.Decode(&c); err != nil || c.ID == "" {
		return "", fmt.Errorf("the forge did not say the comment's id: %v", err)
	}
	return c.ID.String(), nil
}
