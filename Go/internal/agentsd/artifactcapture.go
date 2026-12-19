package agentsd

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"log"
	"mime"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"time"

	"github.com/agentloops-dev/agent-loops/Go/internal/agentsd/store"
	"github.com/agentloops-dev/agent-loops/Go/internal/artifacts"
	"github.com/agentloops-dev/agent-loops/Go/internal/blobstore"
	"github.com/agentloops-dev/agent-loops/Go/internal/controllink"
	"github.com/agentloops-dev/agent-loops/Go/wire"
)

const (
	documentBindingsFile = ".agents/artifacts.json"
	documentSettle       = 2 * time.Second
	documentSyncInterval = 30 * time.Second
	maxDocumentBindings  = 64
	maxBindingBytes      = 256 << 10
)

type documentBinding struct {
	ID   string `json:"id"`
	Path string `json:"path"`
	Mode string `json:"mode"`
	// session is a checkout that a session asked for in a linked worktree (#7995).
	session bool
}

type documentCheckout struct {
	root string
	ask  wire.ArtifactDocumentAsk
}

type documentCursor struct {
	Head     string
	Content  string
	Accepted string
}

type documentObservation struct {
	info     os.FileInfo
	since    time.Time
	captured bool
}

type documentCapture struct {
	sync.Mutex
	observed    map[string]documentObservation
	cursors     map[string]documentCursor
	nextSync    map[string]time.Time
	inventories map[string]documentInventory
}

type documentInventory struct {
	topic    string
	denied   bool
	bindings []documentBinding
	pending  []documentBinding
	cursor   string
	next     time.Time
}

func (d *Daemon) startDocumentCapture() {
	d.goLoop("artifact capture", func(ctx context.Context) {
		tick := time.NewTicker(time.Second)
		defer tick.Stop()
		for {
			select {
			case <-ctx.Done():
				return
			case <-tick.C:
				d.scanDocuments(ctx)
			}
		}
	})
}

func (d *Daemon) scanDocuments(ctx context.Context) {
	c := &d.documents
	c.Lock()
	defer c.Unlock()
	if err := d.flushDocumentOutbox(ctx); err != nil {
		log.Printf("artifacts: outbox replay paused: %v", err)
	}
	roots := make(map[string]string)
	for _, folder := range d.Store.Folders() {
		if folder.ArchivedAt == nil {
			root := store.FolderPath(folder.Folder)
			roots[root] = root
			d.refreshOwnedDocuments(ctx, root)
		}
	}
	items := d.Store.LiveAgents()
	for i := range items {
		agent := &items[i]
		if agent.Worktree != nil {
			folder := store.FolderPath(agent.Worktree.Folder)
			if _, ok := roots[folder]; ok {
				roots[store.FolderPath(agent.Worktree.Root)] = folder
			}
		}
	}
	d.sweepSessionDocuments()
	active := make(map[string]bool)
	for root, folder := range roots {
		list := d.boundDocuments(folder, root)
		for i := range list {
			doc := &list[i]
			key := doc.key()
			active[key] = true
			if err := d.settleDocument(ctx, doc); err != nil {
				log.Printf("artifacts: %s: %v", doc.ask.ID, err)
			}
		}
	}
	for folder := range c.inventories {
		if _, ok := roots[folder]; !ok {
			delete(c.inventories, folder)
		}
	}
	for key := range c.observed {
		if !active[key] {
			delete(c.observed, key)
			delete(c.cursors, key)
			delete(c.nextSync, key)
		}
	}
}

func (d *Daemon) refreshOwnedDocuments(ctx context.Context, folder string) {
	if d.askControl.Load() == nil || !d.controlHas(wire.CapArtifactsDocument1) {
		return
	}
	settings, err := readFolderConfig(folder)
	topic, _ := projectIn(settings, err)
	if topic == "" {
		return
	}
	inventory := d.documents.inventories[folder]
	if inventory.topic != topic {
		inventory = documentInventory{topic: topic}
	}
	if time.Now().Before(inventory.next) {
		return
	}
	if d.documents.inventories == nil {
		d.documents.inventories = make(map[string]documentInventory)
	}
	state, err := d.askDocument(ctx, &wire.ArtifactDocumentAsk{
		Folder: store.FolderURL(folder), Topic: topic, Cursor: &inventory.cursor,
	})
	if err != nil {
		var refused *controllink.AskError
		if errors.As(err, &refused) && (refused.Code == CodeNotSupported || refused.Code == CodeNotPermitted) {
			inventory.denied = true
		}
		inventory.next = time.Now().Add(documentSyncInterval)
		d.documents.inventories[folder] = inventory
		return
	}
	inventory.denied = false
	for _, binding := range state.Bindings {
		inventory.pending = append(inventory.pending, documentBinding{ID: binding.ID, Path: binding.Path, Mode: artifacts.Owned})
	}
	inventory.cursor = deref(state.Next)
	if inventory.cursor == "" {
		inventory.bindings = inventory.pending
		inventory.pending = nil
		inventory.next = time.Now().Add(time.Minute)
	}
	d.documents.inventories[folder] = inventory
}

func (d *Daemon) documentBindings(folder, directory string) (string, []documentBinding) {
	root, err := os.OpenRoot(directory)
	if err != nil {
		return "", nil
	}
	defer root.Close()
	var bindings []documentBinding
	if data, _, err := readDocumentFile(root, documentBindingsFile, maxBindingBytes); err == nil {
		if json.Unmarshal(data, &bindings) != nil || len(bindings) > maxDocumentBindings {
			return "", nil
		}
	} else if !os.IsNotExist(err) {
		return "", nil
	}
	settings, err := readFolderConfig(folder)
	topic, _ := projectIn(settings, err)
	if topic == "" {
		return "", nil
	}
	inventory := d.documents.inventories[folder]
	if inventory.topic == topic {
		if inventory.denied {
			return "", nil
		}
		if directory == folder {
			bindings = append(bindings, inventory.bindings...)
		} else {
			bindings = append(bindings, d.sessionBindings(folder, directory, topic)...)
		}
	}
	return topic, bindings
}

func (d *Daemon) boundDocuments(folder, directory string) []documentCheckout {
	topic, bindings := d.documentBindings(folder, directory)
	branch := ""
	var docs []documentCheckout
	ids, paths := make(map[string]bool), make(map[string]bool)
	for _, binding := range bindings {
		if ids[binding.ID] || paths[binding.Path] {
			continue
		}
		if binding.Mode == "" {
			binding.Mode = artifacts.Tracked
		}
		if _, err := artifacts.ParseRef(artifacts.NameRef(topic, binding.ID).String()); err != nil || !artifacts.ValidSourcePath(binding.Path) {
			continue
		}
		ask := wire.ArtifactDocumentAsk{Folder: store.FolderURL(folder), Topic: topic, ID: binding.ID, Path: binding.Path, Mode: binding.Mode}
		switch binding.Mode {
		case artifacts.Owned:
			if directory != folder && !binding.session || !strings.HasPrefix(binding.Path, artifacts.OwnedDirectory) {
				continue
			}
		case artifacts.Tracked:
			if strings.HasPrefix(binding.Path, ".agents/") || strings.HasPrefix(binding.Path, ".git/") {
				continue
			}
			if branch == "" {
				branch, _ = git(directory, "symbolic-ref", "--quiet", "--short", "HEAD")
			}
			if branch == "" {
				continue
			}
			ask.Branch = &branch
		default:
			continue
		}
		docs = append(docs, documentCheckout{root: directory, ask: ask})
		ids[binding.ID], paths[binding.Path] = true, true
	}
	return docs
}

func (doc *documentCheckout) key() string {
	raw, _ := json.Marshal([]string{doc.root, string(doc.ask.Folder), doc.ask.Topic, doc.ask.ID, doc.ask.Path, doc.ask.Mode, deref(doc.ask.Branch)})
	return strings.TrimPrefix(string(blobstore.Of(raw)), "sha256:")
}

func readDocumentFile(root *os.Root, path string, most int64) ([]byte, os.FileInfo, error) {
	info, err := root.Lstat(path)
	if err != nil {
		return nil, nil, err
	}
	if !info.Mode().IsRegular() || info.Size() > most {
		return nil, nil, fmt.Errorf("expected a regular file of at most %d bytes", most)
	}
	file, err := root.Open(path)
	if err != nil {
		return nil, nil, err
	}
	defer file.Close()
	data, err := io.ReadAll(io.LimitReader(file, most+1))
	if int64(len(data)) > most {
		return nil, nil, fmt.Errorf("file exceeds %d bytes", most)
	}
	return data, info, err
}

func sameDocumentFile(before, after os.FileInfo) bool {
	return before == nil && after == nil || before != nil && after != nil &&
		os.SameFile(before, after) && before.Size() == after.Size() && before.ModTime().Equal(after.ModTime())
}

func (d *Daemon) settleDocument(ctx context.Context, doc *documentCheckout) error {
	root, err := os.OpenRoot(doc.root)
	if err != nil {
		return err
	}
	defer root.Close()
	info, err := root.Lstat(doc.ask.Path)
	if err != nil && !os.IsNotExist(err) {
		return err
	}
	c := &d.documents
	if c.observed == nil {
		c.observed = make(map[string]documentObservation)
		c.nextSync = make(map[string]time.Time)
	}
	key := doc.key()
	seen, watching := c.observed[key]
	now := time.Now()
	if !watching || !sameDocumentFile(seen.info, info) {
		c.observed[key] = documentObservation{info: info, since: now}
		return nil
	}
	if now.Sub(seen.since) < documentSettle {
		return nil
	}
	cursor, initialized, err := d.documentCursor(key)
	if err != nil {
		return err
	}
	if info != nil && initialized && !seen.captured {
		if err := d.queueDocument(root, doc, cursor, "settled", "unknown"); err != nil {
			return err
		}
	}
	if initialized {
		seen.captured = true
		c.observed[key] = seen
	}
	if now.Before(c.nextSync[key]) {
		return nil
	}
	c.nextSync[key] = now.Add(documentSyncInterval)
	return d.syncDocument(ctx, root, *doc, cursor, initialized)
}

func (d *Daemon) syncDocument(ctx context.Context, root *os.Root, doc documentCheckout, cursor documentCursor, initialized bool) error { //nolint:gocritic // hugeParam: the body calls a pointer method on its own copy
	key := doc.key()
	pending, err := d.pendingDocument(key)
	if err != nil || pending != nil {
		return err
	}
	ask := doc.ask
	data, info, err := readDocumentFile(root, ask.Path, artifacts.MaxPutBytes)
	if err != nil && !os.IsNotExist(err) {
		return err
	}
	var digest string
	if info != nil {
		digest = string(blobstore.Of(data))
		ask.KnownContent = &digest
	}
	state, err := d.askDocument(ctx, &ask)
	if err != nil {
		return err
	}
	pending, err = d.pendingDocument(key)
	if err != nil || pending != nil {
		return err
	}
	if initialized && cursor.Content != digest && info != nil {
		// A local edit arrived before or during the read. Queue it against the
		// saved base, even if the server now has a different head.
		return d.queueDocument(root, &doc, cursor, "settled", "unknown")
	}
	switch {
	case state.Diverged:
		// Keep both versions and leave this machine's checkout in place.
		if initialized {
			return nil
		}
	case initialized && ask.Mode == artifacts.Tracked && state.Layer == nil && digest != state.Content:
		// Git owns tracked files. A snapshot from another checkout does not
		// change this worktree or its base.
		return nil
	case state.Layer != nil && (info == nil || initialized):
		if ask.Mode == artifacts.Tracked && !cleanTrackedCheckout(&doc) {
			return nil
		}
		if err := installSyncedDocument(root, &doc, info, digest, state); err != nil {
			return err
		}
		digest = state.Content
	case digest != "" && digest != state.Content:
		// An existing file on the first sync has no known base. Preserve it
		// as a competing head instead of replacing it with the remote file.
		cursor = documentCursor{}
		if err := d.keepDocumentCursor(key, cursor); err != nil {
			return err
		}
		return d.queueDocument(root, &doc, cursor, "settled", "unknown")
	}
	if cursor.Head == state.Head && cursor.Content == digest && initialized {
		return nil
	}
	return d.keepDocumentCursor(key, documentCursor{Head: state.Head, Content: digest, Accepted: cursor.Accepted})
}

func installSyncedDocument(root *os.Root, doc *documentCheckout, info os.FileInfo, digest string, state wire.ArtifactDocumentState) error { //nolint:gocritic // hugeParam: the body takes the address of its own copy
	if doc.ask.Mode == artifacts.Owned {
		if err := excludeOwnedDocuments(doc.root, store.FolderPath(doc.ask.Folder)); err != nil {
			return err
		}
	}
	return installDocument(root, doc.ask.Path, info, digest, &state)
}

// A saved snapshot can match the sync cursor while the working file still has
// uncommitted edits. Check Git before applying an explicit restore.
func cleanTrackedCheckout(doc *documentCheckout) bool {
	branch, err := git(doc.root, "symbolic-ref", "--quiet", "--short", "HEAD")
	if err != nil || branch != deref(doc.ask.Branch) {
		return false
	}
	status, err := git(doc.root, "--literal-pathspecs", "status", "--porcelain", "--", doc.ask.Path)
	return err == nil && status == ""
}

func installDocument(root *os.Root, path string, info os.FileInfo, digest string, state *wire.ArtifactDocumentState) error {
	if state.Content != string(blobstore.Of(state.Layer.Data)) {
		return errors.New("checkout bytes do not match their digest")
	}
	if err := root.MkdirAll(filepath.Dir(path), 0o755); err != nil {
		return err
	}
	temp := filepath.Join(filepath.Dir(path), ".artifact-"+string(store.NewUUID()))
	mode := os.FileMode(0o644)
	if info != nil {
		mode = info.Mode().Perm()
	}
	file, err := root.OpenFile(temp, os.O_WRONLY|os.O_CREATE|os.O_EXCL, mode)
	if err != nil {
		return err
	}
	defer func() { _ = root.Remove(temp) }()
	_, writeErr := file.Write(state.Layer.Data)
	if err := errors.Join(writeErr, file.Sync(), file.Close()); err != nil {
		return err
	}
	data, current, err := readDocumentFile(root, path, artifacts.MaxPutBytes)
	if err != nil && !os.IsNotExist(err) {
		return err
	}
	if !sameDocumentFile(info, current) || current != nil && digest != string(blobstore.Of(data)) {
		return errors.New("the checkout changed during sync")
	}
	return root.Rename(temp, path)
}

func (d *Daemon) askDocument(ctx context.Context, ask *wire.ArtifactDocumentAsk) (wire.ArtifactDocumentState, error) {
	var state wire.ArtifactDocumentState
	call := d.askControl.Load()
	if call == nil || !d.controlHas(wire.CapArtifactsDocument1) {
		return state, errors.New("the control plane is unavailable for artifact capture")
	}
	ctx, cancel := context.WithTimeout(ctx, reportPatience)
	defer cancel()
	// The capture loop is the only network consumer. Checkpoints may write to
	// the outbox while it waits for an answer.
	d.documents.Unlock()
	raw, err := (*call)(ctx, wire.CallArtifactsDocument.Name, *ask)
	d.documents.Lock()
	if err != nil {
		return state, err
	}
	err = json.Unmarshal(raw, &state)
	return state, err
}

func (d *Daemon) checkpointDocuments(folder, directory, changed, author string) error {
	c := &d.documents
	c.Lock()
	defer c.Unlock()
	docs := d.boundDocuments(folder, directory)
	if len(docs) == 0 {
		return nil
	}
	root, err := os.OpenRoot(directory)
	if err != nil {
		return err
	}
	defer root.Close()
	for i := range docs {
		doc := &docs[i]
		if changed != "" && filepath.Join(directory, doc.ask.Path) != changed {
			continue
		}
		cursor, initialized, err := d.documentCursor(doc.key())
		if err != nil {
			return err
		}
		if initialized {
			if err := d.queueDocument(root, doc, cursor, "checkpoint", author); err != nil {
				return err
			}
		}
	}
	return nil
}

func (d *Daemon) checkpointAgentDocuments(agent *wire.Agent, changed, author string) {
	if agent == nil {
		return
	}
	root := store.FolderPath(agent.Cwd)
	folder := root
	if agent.Worktree != nil {
		root = store.FolderPath(agent.Worktree.Root)
		folder = store.FolderPath(agent.Worktree.Folder)
	}
	if err := d.checkpointDocuments(folder, root, changed, author); err != nil {
		log.Printf("artifacts: checkpoint: %v", err)
	}
}

func documentMediaType(path string) string {
	if media := mime.TypeByExtension(filepath.Ext(path)); media != "" {
		return media
	}
	return "application/octet-stream"
}

// Only completed edit calls with explicit locations establish a session author.
func (l *live) checkpointDocumentTool(call *wire.ToolCall) {
	if call.ToolCallID == nil {
		return
	}
	id := *call.ToolCallID
	l.mu.Lock()
	if deref(call.Kind) == "edit" && len(call.Locations) > 0 && len(l.documentEdits) < maxDocumentBindings {
		if l.documentEdits == nil {
			l.documentEdits = make(map[string][]wire.ToolCallLocation)
		}
		l.documentEdits[id] = call.Locations[:min(len(call.Locations), maxDocumentBindings)]
	}
	locations := l.documentEdits[id]
	if toolEnded(call.Status) {
		delete(l.documentEdits, id)
	}
	l.mu.Unlock()
	if deref(call.Status) != "completed" || len(locations) == 0 {
		return
	}
	a := l.d.Store.Agent(l.id)
	for _, file := range locations {
		if filepath.IsAbs(file.Path) {
			l.d.checkpointAgentDocuments(a, filepath.Clean(file.Path), "session:"+string(l.id))
		}
	}
}

func (d *Daemon) documentFilesChanged(folder string, paths []string) {
	d.documents.Lock()
	defer d.documents.Unlock()
	list := d.boundDocuments(folder, folder)
	for i := range list {
		doc := &list[i]
		path := filepath.Join(folder, doc.ask.Path)
		for _, changed := range paths {
			if changed == path || inside(changed, path) {
				delete(d.documents.observed, doc.key())
				break
			}
		}
	}
}
