package agentsd

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"log"
	"net/url"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"sync"
	"time"

	"github.com/agentloops-dev/agent-loops/Go/internal/agentsd/store"
	"github.com/agentloops-dev/agent-loops/Go/internal/artifacts"
	"github.com/agentloops-dev/agent-loops/Go/internal/blobstore"
	"github.com/agentloops-dev/agent-loops/Go/internal/controllink"
	"github.com/agentloops-dev/agent-loops/Go/wire"
)

// An owned document attached to a session (#7995). The prompt names the document by
// its ref. Before the prompt goes, the host checks the document out under the
// session's folder, and the capture loop keeps it in step from then on.

const (
	maxSessionDocuments     = 64
	maxSessionDocumentBytes = 32 << 10
	// A session's record is written before the session is saved, so the sweep
	// leaves a new record alone for this long.
	sessionDocumentGrace = 10 * time.Minute
)

// sessionDocument is one checkout for one session: in which folder, under which
// root (the folder itself, or a linked worktree of it), and of which document.
type sessionDocument struct {
	Folder string `json:"folder"`
	Root   string `json:"root"`
	Topic  string `json:"topic"`
	ID     string `json:"id"`
	Path   string `json:"path"`
}

type sessionDocuments struct {
	mu     sync.Mutex
	loaded bool
	byID   map[wire.UUID][]sessionDocument
	added  map[wire.UUID]time.Time
	swept  time.Time
}

func (d *Daemon) sessionDocumentsDir() string {
	return filepath.Join(d.Store.Loc.Root, "artifact-sessions")
}

// loadSessionDocuments reads the records once. The caller holds s.mu.
func (d *Daemon) loadSessionDocuments() {
	s := &d.sessionDocs
	if s.loaded {
		return
	}
	s.loaded = true
	s.byID = make(map[wire.UUID][]sessionDocument)
	s.added = make(map[wire.UUID]time.Time)
	entries, err := listDocumentFiles(d.sessionDocumentsDir())
	if err != nil {
		log.Printf("artifacts: session documents: %v", err)
		return
	}
	for _, entry := range entries {
		id, ok := strings.CutSuffix(entry.Name(), ".json")
		if !ok {
			continue
		}
		data, err := os.ReadFile(filepath.Join(d.sessionDocumentsDir(), entry.Name()))
		if err != nil {
			continue
		}
		var docs []sessionDocument
		if json.Unmarshal(data, &docs) == nil && len(docs) <= maxSessionDocuments {
			s.byID[wire.UUID(id)] = docs
		}
	}
}

// keepSessionDocument adds one checkout to a session's record. The same checkout
// again changes nothing, so a retry is safe.
func (d *Daemon) keepSessionDocument(id wire.UUID, doc sessionDocument) error { //nolint:gocritic // hugeParam: a closure in the body keeps its own copy
	s := &d.sessionDocs
	s.mu.Lock()
	defer s.mu.Unlock()
	d.loadSessionDocuments()
	docs := s.byID[id]
	if slices.Contains(docs, doc) {
		return nil
	}
	// A new checkout of the same document under another root replaces the old one.
	next := slices.DeleteFunc(slices.Clone(docs), func(old sessionDocument) bool {
		return old.Topic == doc.Topic && old.ID == doc.ID
	})
	next = append(next, doc)
	if len(next) > maxSessionDocuments {
		return documentProblem(fmt.Sprintf("A session can have at most %d attached documents.", maxSessionDocuments))
	}
	data, err := json.Marshal(next)
	if err != nil {
		return err
	}
	if len(data) > maxSessionDocumentBytes {
		return documentProblem("The session's record of attached documents is full.")
	}
	if err := os.MkdirAll(d.sessionDocumentsDir(), 0o700); err != nil {
		return err
	}
	// A record goes when its session is archived (sweepSessionDocuments).
	// store-bounds: kind=document; size=32KiB a session; age=until-deleted; applied=refused on write
	if err := store.WriteAtomically(filepath.Join(d.sessionDocumentsDir(), string(id)+".json"), data, 0o600); err != nil {
		return err
	}
	s.byID[id] = next
	s.added[id] = time.Now()
	return nil
}

// sessionDocumentsOf is a copy of a session's checkouts.
func (d *Daemon) sessionDocumentsOf(id wire.UUID) []sessionDocument {
	s := &d.sessionDocs
	s.mu.Lock()
	defer s.mu.Unlock()
	d.loadSessionDocuments()
	return slices.Clone(s.byID[id])
}

// sweepSessionDocuments drops the records of sessions that are not live any more.
func (d *Daemon) sweepSessionDocuments() {
	s := &d.sessionDocs
	s.mu.Lock()
	defer s.mu.Unlock()
	d.loadSessionDocuments()
	if time.Since(s.swept) < time.Minute {
		return
	}
	s.swept = time.Now()
	for id := range s.byID {
		if time.Since(s.added[id]) < sessionDocumentGrace {
			continue
		}
		if a := d.Store.Agent(id); a != nil && a.ArchivedAt == nil {
			continue
		}
		if err := os.Remove(filepath.Join(d.sessionDocumentsDir(), string(id)+".json")); err != nil && !os.IsNotExist(err) {
			log.Printf("artifacts: session documents: %v", err)
			continue
		}
		delete(s.byID, id)
		delete(s.added, id)
	}
}

// sessionBindings are the owned documents that live sessions checked out under a
// linked worktree of the folder. The base folder's own bindings come from its
// inventory.
func (d *Daemon) sessionBindings(folder, root, topic string) []documentBinding {
	var out []documentBinding
	list := d.Store.LiveAgents()
	for i := range list {
		a := &list[i]
		if a.Worktree == nil || store.FolderPath(a.Worktree.Root) != root {
			continue
		}
		for _, doc := range d.sessionDocumentsOf(a.ID) {
			if doc.Folder == folder && doc.Root == root && doc.Topic == topic {
				out = append(out, documentBinding{ID: doc.ID, Path: doc.Path, Mode: artifacts.Owned, session: true})
			}
		}
	}
	return out
}

// documentPlace is the joined folder and the checkout root for a path: the deepest
// linked worktree of a live session that holds it, else the folder that holds it.
func (d *Daemon) documentPlace(path string) (folder, root string, ok bool) {
	path = filepath.Clean(path)
	folders := make(map[string]bool)
	for _, f := range d.Store.Folders() {
		if f.ArchivedAt == nil {
			folders[store.FolderPath(f.Folder)] = true
		}
	}
	holds := func(dir string) bool { return dir == path || inside(dir, path) }
	list := d.Store.LiveAgents()
	for i := range list {
		a := &list[i]
		if a.Worktree == nil {
			continue
		}
		wtRoot, wtFolder := store.FolderPath(a.Worktree.Root), store.FolderPath(a.Worktree.Folder)
		if folders[wtFolder] && holds(wtRoot) && len(wtRoot) > len(root) {
			folder, root = wtFolder, wtRoot
		}
	}
	if root != "" {
		return folder, root, true
	}
	for f := range folders {
		if holds(f) && len(f) > len(root) {
			folder, root = f, f
		}
	}
	return folder, root, root != ""
}

// agentDocumentPlace is where a session's documents are checked out now.
func (d *Daemon) agentDocumentPlace(a *wire.Agent) (folder, root string, ok bool) {
	if a.Worktree != nil {
		return store.FolderPath(a.Worktree.Folder), store.FolderPath(a.Worktree.Root), true
	}
	return d.documentPlace(store.FolderPath(a.Cwd))
}

// ownedDocumentList is artifacts/owned: the owned documents of the folder's project
// that this machine may check out. It is empty when access is gone.
func (d *Daemon) ownedDocumentList(r wire.OwnedDocumentsAsk) wire.OwnedDocumentList {
	out := wire.OwnedDocumentList{Documents: []wire.OwnedDocument{}}
	if !d.controlHas(wire.CapArtifactsDocument1) {
		return out
	}
	folder, _, ok := d.documentPlace(store.FolderPath(r.Folder))
	if !ok {
		return out
	}
	settings, err := readFolderConfig(folder)
	topic, _ := projectIn(settings, err)
	d.documents.Lock()
	inventory := d.documents.inventories[folder]
	d.documents.Unlock()
	if topic == "" || inventory.topic != topic || inventory.denied {
		return out
	}
	for _, binding := range inventory.bindings {
		if !strings.HasPrefix(binding.Path, artifacts.OwnedDirectory) || !artifacts.ValidSourcePath(binding.Path) {
			continue
		}
		out.Documents = append(out.Documents, wire.OwnedDocument{
			Ref: artifacts.NameRef(topic, binding.ID).String(), Path: binding.Path, Title: filepath.Base(binding.Path),
		})
	}
	slices.SortFunc(out.Documents, func(a, b wire.OwnedDocument) int { return strings.Compare(a.Path, b.Path) })
	return out
}

// documentRef is the artifact a prompt attachment names, when it names one.
func documentRef(attachment *wire.Attachment) (artifacts.Ref, bool) {
	block := attachment.Block
	if block.Type != "resource_link" || block.URI == nil {
		return artifacts.Ref{}, false
	}
	ref, err := artifacts.ParseRef(*block.URI)
	if err != nil || !ref.Stored() {
		return artifacts.Ref{}, false
	}
	if _, isDigest := ref.Digest(); isDigest {
		return artifacts.Ref{}, false
	}
	return ref, true
}

// attachAgentDocuments is attachDocuments for a running session.
func (d *Daemon) attachAgentDocuments(ctx context.Context, a *wire.Agent, attachments []wire.Attachment) ([]wire.Attachment, []string, error) {
	if !slices.ContainsFunc(attachments, func(at wire.Attachment) bool { _, ok := documentRef(&at); return ok }) {
		return attachments, nil, nil
	}
	folder, root, _ := d.agentDocumentPlace(a)
	return d.attachDocuments(ctx, a.ID, folder, root, attachments)
}

// attachDocuments checks out each owned document that the attachments name under
// root, keeps the session's record of it, and gives back the attachments with each
// document as a link to its file, and one Brief line for each. It refuses the whole
// prompt when one document cannot be checked out: the prompt must not say that a
// file is there before it is.
func (d *Daemon) attachDocuments(ctx context.Context, id wire.UUID, folder, root string, attachments []wire.Attachment) ([]wire.Attachment, []string, error) {
	out := slices.Clone(attachments)
	var lines []string
	for i, attachment := range attachments {
		ref, ok := documentRef(&attachment)
		if !ok {
			continue
		}
		name := attachment.DisplayName
		if name == "" {
			name = ref.ID
		}
		path, err := d.checkOutSessionDocument(ctx, folder, root, ref)
		if err != nil {
			return nil, nil, &Error{Code: CodeNotPermitted, Message: "Could not prepare " + name + ". " + err.Error() + " Retry or remove it."}
		}
		if err := d.keepSessionDocument(id, sessionDocument{Folder: folder, Root: root, Topic: ref.Topic, ID: ref.ID, Path: path}); err != nil {
			return nil, nil, &Error{Code: CodeNotPermitted, Message: "Could not prepare " + name + ". " + err.Error() + " Retry or remove it."}
		}
		file := (&url.URL{Scheme: "file", Path: filepath.Join(root, path)}).String()
		block := attachment.Block
		block.URI = &file
		out[i].Block = block
		lines = append(lines, attachedDocumentLine(path))
	}
	return out, lines, nil
}

// documentProblem is a sentence for the person, shown as it is.
type documentProblem string

func (p documentProblem) Error() string { return string(p) }

func attachedDocumentLine(path string) string { return "Attached document: " + path }

// checkOutSessionDocument makes the owned document ready under root: it checks access
// again, installs the head when no file is there, and keeps the capture cursor so that
// edits go back as versions of the same artifact. A file that is already there and
// known stays as it is: it holds the session's edits. It gives the file's path.
func (d *Daemon) checkOutSessionDocument(ctx context.Context, folder, root string, ref artifacts.Ref) (string, error) {
	if folder == "" || root == "" {
		return "", documentProblem("This folder is not joined to a project.")
	}
	settings, err := readFolderConfig(folder)
	if topic, _ := projectIn(settings, err); topic == "" || topic != ref.Topic {
		return "", documentProblem("This folder is not joined to the document's project.")
	}
	c := &d.documents
	c.Lock()
	defer c.Unlock()
	inventory := c.inventories[folder]
	if inventory.topic != ref.Topic || inventory.denied {
		return "", documentProblem("This machine has no access to the document now.")
	}
	i := slices.IndexFunc(inventory.bindings, func(b documentBinding) bool { return b.ID == ref.ID })
	if i < 0 || !strings.HasPrefix(inventory.bindings[i].Path, artifacts.OwnedDirectory) {
		return "", documentProblem("It is not an owned document of this project now.")
	}
	doc := documentCheckout{root: root, ask: wire.ArtifactDocumentAsk{
		Folder: store.FolderURL(folder), Topic: ref.Topic, ID: ref.ID, Path: inventory.bindings[i].Path, Mode: artifacts.Owned,
	}}
	return doc.ask.Path, d.checkOutDocument(ctx, doc)
}

// checkOutDocument is the checkout itself. The caller holds d.documents.
func (d *Daemon) checkOutDocument(ctx context.Context, doc documentCheckout) error { //nolint:gocritic // hugeParam: the body calls a pointer method on its own copy
	dir, err := os.OpenRoot(doc.root)
	if err != nil {
		return documentProblem("The session's folder is not there.")
	}
	defer dir.Close()
	key := doc.key()
	cursor, initialized, err := d.documentCursor(key)
	if err != nil {
		return err
	}
	ask := doc.ask
	data, info, err := readDocumentFile(dir, ask.Path, artifacts.MaxPutBytes)
	if err != nil && !os.IsNotExist(err) {
		return documentProblem(fmt.Sprintf("The file at %s cannot be read: %v.", ask.Path, err))
	}
	if info != nil {
		known := string(blobstore.Of(data))
		ask.KnownContent = &known
	}
	state, err := d.askDocument(ctx, &ask)
	if err != nil {
		var refused *controllink.AskError
		if errors.As(err, &refused) && (refused.Code == CodeNotSupported || refused.Code == CodeNotPermitted) {
			return documentProblem("This machine has no access to the document now.")
		}
		return documentProblem("The control plane did not answer. Make sure that this machine is online.")
	}
	// The lock was let go during the ask: read the file again.
	data, info, err = readDocumentFile(dir, ask.Path, artifacts.MaxPutBytes)
	if err != nil && !os.IsNotExist(err) {
		return documentProblem(fmt.Sprintf("The file at %s cannot be read: %v.", ask.Path, err))
	}
	digest := ""
	if info != nil {
		digest = string(blobstore.Of(data))
	}
	switch {
	case info != nil && initialized:
		// This checkout is known. The file holds its edits, which the capture loop
		// sends; a newer head comes in through the same loop.
	case info != nil && digest == state.Content:
		if err := d.keepDocumentCursor(key, documentCursor{Head: state.Head, Content: digest}); err != nil {
			return err
		}
	case info != nil:
		return documentProblem(fmt.Sprintf("A different file is at %s. Move it or remove it.", ask.Path))
	case state.Diverged:
		return documentProblem("The document has competing versions. Resolve them in the document's history.")
	case state.Layer == nil:
		return documentProblem("The document has no version to check out.")
	default:
		if err := installSyncedDocument(dir, &doc, nil, "", state); err != nil {
			return documentProblem(fmt.Sprintf("The file was not written: %v.", err))
		}
		if err := d.keepDocumentCursor(key, documentCursor{Head: state.Head, Content: state.Content, Accepted: cursor.Accepted}); err != nil {
			return err
		}
	}
	if err := excludeOwnedDocuments(doc.root, store.FolderPath(doc.ask.Folder)); err != nil {
		return documentProblem(fmt.Sprintf("Git cannot ignore the document: %v.", err))
	}
	// A new checkout starts its watch again.
	delete(d.documents.observed, key)
	return nil
}

// attachedDocumentsBrief is the Brief's line for each document checked out for this
// session under the folder it works in now. A checkout under another root (before a
// move) is not named: the path would be wrong.
func (d *Daemon) attachedDocumentsBrief(a *wire.Agent) string {
	docs := d.sessionDocumentsOf(a.ID)
	if len(docs) == 0 {
		return ""
	}
	_, root, ok := d.agentDocumentPlace(a)
	if !ok {
		return ""
	}
	var lines []string
	for _, doc := range docs {
		if doc.Root == root {
			if _, err := os.Lstat(filepath.Join(root, doc.Path)); err == nil {
				lines = append(lines, attachedDocumentLine(doc.Path))
			}
		}
	}
	if len(lines) == 0 {
		return ""
	}
	return strings.Join(lines, "\n") + "\nEdit an attached document with your usual tools. Each saved edit becomes a version of it."
}
