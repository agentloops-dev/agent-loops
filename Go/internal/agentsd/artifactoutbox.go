package agentsd

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"time"

	"github.com/agentloops-dev/agent-loops/Go/internal/agentsd/store"
	"github.com/agentloops-dev/agent-loops/Go/internal/artifacts"
	"github.com/agentloops-dev/agent-loops/Go/internal/blobstore"
	"github.com/agentloops-dev/agent-loops/Go/wire"
)

const (
	maxDocumentOutboxEntries = 1_000
	maxDocumentOutboxBytes   = 256 << 20
	maxDocumentCursors       = 10_000
	maxDocumentCursorBytes   = 1 << 10
)

type queuedDocument struct {
	Ask     wire.ArtifactDocumentAsk
	Content string
	After   string
}

func (d *Daemon) documentOutbox() string {
	return filepath.Join(d.Store.Loc.Root, "artifact-outbox")
}

func listDocumentFiles(dir string) ([]os.DirEntry, error) {
	entries, err := os.ReadDir(dir)
	if os.IsNotExist(err) {
		return nil, nil
	}
	return entries, err
}

func (d *Daemon) documentCursor(key string) (documentCursor, bool, error) {
	if state, ok := d.documents.cursors[key]; ok {
		return state, true, nil
	}
	var state documentCursor
	name := filepath.Join(d.Store.Loc.Root, "artifact-checkouts", key+".json")
	data, err := os.ReadFile(name)
	if os.IsNotExist(err) {
		return state, false, nil
	}
	if err != nil {
		return state, false, err
	}
	if err := json.Unmarshal(data, &state); err != nil {
		return state, false, err
	}
	d.cacheDocumentCursor(key, state)
	return state, true, nil
}

func (d *Daemon) cacheDocumentCursor(key string, state documentCursor) {
	if d.documents.cursors == nil {
		d.documents.cursors = make(map[string]documentCursor)
	}
	d.documents.cursors[key] = state
}

func (d *Daemon) keepDocumentCursor(key string, state documentCursor) error {
	dir := filepath.Join(d.Store.Loc.Root, "artifact-checkouts")
	name := filepath.Join(dir, key+".json")
	if _, err := os.Stat(name); os.IsNotExist(err) {
		entries, err := listDocumentFiles(dir)
		if err != nil {
			return err
		}
		if len(entries) >= maxDocumentCursors {
			return errors.New("the artifact checkout record limit is reached")
		}
	}
	data, err := json.Marshal(state)
	if err != nil {
		return err
	}
	if len(data) > maxDocumentCursorBytes {
		return errors.New("the artifact checkout record is too large")
	}
	if err := os.MkdirAll(dir, 0o700); err != nil {
		return err
	}
	// store-bounds: kind=document; count=10_000 checkouts; size=1KiB; age=until-deleted; applied=refused on write
	if err := store.WriteAtomically(name, data, 0o600); err != nil {
		return err
	}
	d.cacheDocumentCursor(key, state)
	return nil
}

func (d *Daemon) pendingDocument(key string) (*queuedDocument, error) {
	entries, err := listDocumentFiles(d.documentOutbox())
	if err != nil {
		return nil, err
	}
	for i := len(entries) - 1; i >= 0; i-- {
		if strings.HasSuffix(entries[i].Name(), "-"+key+".json") {
			return d.readQueuedDocument(entries[i].Name())
		}
	}
	return nil, nil
}

func (d *Daemon) readQueuedDocument(name string) (*queuedDocument, error) {
	data, err := os.ReadFile(filepath.Join(d.documentOutbox(), name))
	if err != nil {
		return nil, err
	}
	var entry queuedDocument
	if err := json.Unmarshal(data, &entry); err != nil {
		return nil, err
	}
	if entry.Ask.Layer == nil || string(blobstore.Of(entry.Ask.Layer.Data)) != entry.Content {
		return nil, errors.New("outbox bytes do not match their digest")
	}
	return &entry, nil
}

func (d *Daemon) queueDocument(root *os.Root, doc *documentCheckout, cursor documentCursor, capture, author string) error {
	ask := doc.ask
	info, err := root.Lstat(ask.Path)
	if os.IsNotExist(err) {
		return nil
	}
	if err != nil {
		return err
	}
	if !info.Mode().IsRegular() || info.Size() > artifacts.MaxPutBytes {
		return fmt.Errorf("expected a regular document of at most %d bytes", artifacts.MaxPutBytes)
	}
	data, _, err := readDocumentFile(root, ask.Path, artifacts.MaxPutBytes)
	if err != nil {
		return err
	}
	digest := string(blobstore.Of(data))
	key := doc.key()
	pending, err := d.pendingDocument(key)
	if err != nil {
		return err
	}
	if pending == nil && cursor.Content == digest || pending != nil && pending.Content == digest {
		return nil
	}
	if ask.Mode == artifacts.Tracked {
		if _, err := git(doc.root, "--literal-pathspecs", "ls-files", "--error-unmatch", "--", ask.Path); err != nil {
			return nil
		}
		if _, err := git(doc.root, "--literal-pathspecs", "diff", "--quiet", "HEAD", "--", ask.Path); err == nil {
			if revision, err := git(doc.root, "rev-parse", "HEAD"); err == nil {
				ask.Revision = &revision
			}
		}
	} else if err := excludeOwnedDocuments(doc.root, store.FolderPath(doc.ask.Folder)); err != nil {
		return err
	}
	ask.Layer = &wire.ArtifactLayerPut{Title: filepath.Base(ask.Path), MediaType: documentMediaType(ask.Path), Data: data}
	ask.Author = &author
	ask.Capture = &capture
	ask.CaptureID = new(string(store.NewUUID()))
	ask.Head = &cursor.Head
	entry := queuedDocument{Ask: ask, Content: digest}
	if pending != nil {
		entry.After = deref(pending.Ask.CaptureID)
	}
	return d.appendDocumentOutbox(key, &entry)
}

func (d *Daemon) appendDocumentOutbox(key string, entry *queuedDocument) error {
	dir := d.documentOutbox()
	entries, err := listDocumentFiles(dir)
	if err != nil {
		return err
	}
	data, err := json.Marshal(*entry)
	if err != nil {
		return err
	}
	total, sequence := int64(len(data)), time.Now().UnixNano()
	for _, file := range entries {
		if !strings.HasSuffix(file.Name(), ".json") {
			continue
		}
		info, err := file.Info()
		if err != nil {
			return err
		}
		total += info.Size()
		number, _, _ := strings.Cut(file.Name(), "-")
		n, _ := strconv.ParseInt(number, 10, 64)
		sequence = max(sequence, n+1)
	}
	if len(entries) >= maxDocumentOutboxEntries || total > maxDocumentOutboxBytes {
		return errors.New("the artifact outbox is full; keep the working file until the outbox has space")
	}
	if err := os.MkdirAll(dir, 0o700); err != nil {
		return err
	}
	// Captures stay until the control plane acknowledges them.
	// store-bounds: kind=document; count=1_000 captures; size=256MiB; age=until-deleted; applied=refused on write
	return store.WriteAtomically(filepath.Join(dir, fmt.Sprintf("%020d-%s.json", sequence, key)), data, 0o600)
}

func (d *Daemon) flushDocumentOutbox(ctx context.Context) error {
	if d.askControl.Load() == nil || !d.controlHas(wire.CapArtifactsDocument1) {
		return nil
	}
	entries, err := listDocumentFiles(d.documentOutbox())
	if err != nil {
		return err
	}
	for _, file := range entries {
		_, key, ok := strings.Cut(file.Name(), "-")
		key, jsonFile := strings.CutSuffix(key, ".json")
		if !ok || !jsonFile {
			continue
		}
		if err := d.sendQueuedDocument(ctx, file.Name(), key); err != nil {
			return err
		}
	}
	return nil
}

func (d *Daemon) sendQueuedDocument(ctx context.Context, name, key string) error {
	entry, err := d.readQueuedDocument(name)
	if err != nil {
		return err
	}
	cursor, _, err := d.documentCursor(key)
	if err != nil {
		return err
	}
	id := deref(entry.Ask.CaptureID)
	if cursor.Accepted != id {
		if entry.After != "" {
			if entry.After != cursor.Accepted {
				return errors.New("the previous capture has no receipt")
			}
			entry.Ask.Head = &cursor.Head
		}
		state, err := d.askDocument(ctx, &entry.Ask)
		if err != nil {
			return err
		}
		if state.Head == "" || entry.Content != state.Content {
			return errors.New("the control plane did not acknowledge these bytes")
		}
		if err := d.keepDocumentCursor(key, documentCursor{Head: state.Head, Content: state.Content, Accepted: id}); err != nil {
			return err
		}
	}
	return os.Remove(filepath.Join(d.documentOutbox(), name))
}

// excludeOwnedDocuments keeps owned documents out of Git. A linked worktree shares its
// exclude file with the joined folder's repository (#7995), so that file may be in the
// folder as well as in the root.
func excludeOwnedDocuments(root, folder string) error {
	name, err := git(root, "rev-parse", "--path-format=absolute", "--git-path", "info/exclude")
	if err != nil {
		if _, statErr := os.Stat(filepath.Join(root, ".git")); os.IsNotExist(statErr) {
			return nil
		}
		return err
	}
	if !inScope(name, []string{root, folder}) {
		return errors.New("git exclude file is outside the document folder")
	}
	const pattern = "/.agents/artifacts/"
	data, err := os.ReadFile(name)
	if err != nil && !os.IsNotExist(err) {
		return err
	}
	for _, line := range strings.Split(string(data), "\n") {
		if line == pattern {
			return nil
		}
	}
	// store-bounds: not a store: Git configuration shared by the repository's worktrees
	file, err := os.OpenFile(name, os.O_CREATE|os.O_APPEND|os.O_WRONLY, 0o600)
	if err != nil {
		return err
	}
	_, err = file.WriteString("\n" + pattern + "\n")
	return errors.Join(err, file.Close())
}
