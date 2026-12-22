package agentsd

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"mime"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"unicode/utf8"

	"github.com/agentloops-dev/agent-loops/Go/internal/agentsd/store"
	"github.com/agentloops-dev/agent-loops/Go/internal/artifacts"
	"github.com/agentloops-dev/agent-loops/Go/internal/controllink"
	"github.com/agentloops-dev/agent-loops/Go/wire"
)

// The app tools publish_artifact and read_artifacts (#5959, spec 5713 "Attach to a
// session"): an agent keeps a thing that is not a document it edits (a build output, an
// image) as an artifact version, and reads the artifacts of its folder's project. Each is
// one artifacts/agent call on channel 0; the control plane checks the machine's owner, the
// owner's Artifacts flag and the joined folder.

const (
	// inlineArtifactText is the most bytes of one text file that read_artifacts puts in
	// its answer; a larger one, or any other file, goes to save_to.
	inlineArtifactText = 32 << 10
	// inlineArtifactRead is the most bytes of a version read for its answer alone.
	inlineArtifactRead = 256 << 10
)

// artifactsBrief is the Brief's line for the two tools: only where they can work now.
const artifactsBrief = "This folder's project keeps artifacts. To keep a file you made that you will not edit again (a build output, an image, a package, a report) as a version that people can see and reuse, call `publish_artifact`. To find or read the project's artifacts, call `read_artifacts`. A document you were given as a file is already one: edit the file."

// artifactsBriefFor is artifactsBrief when this session's folder is joined to a project
// whose documents this machine may read now. That read is refused when the person has
// Artifacts off, so the line follows the person's flag.
func (d *Daemon) artifactsBriefFor(a *wire.Agent) string {
	if !appToolServed("publish_artifact") || !d.controlHas(wire.CapArtifactsAgent1) {
		return ""
	}
	folder, topic := d.agentArtifactProject(a)
	if topic == "" {
		return ""
	}
	d.documents.Lock()
	inventory, known := d.documents.inventories[folder]
	d.documents.Unlock()
	if !known || inventory.topic != topic || inventory.denied {
		return ""
	}
	return artifactsBrief
}

// agentArtifactProject is the joined folder a session works in and its project, if any.
func (d *Daemon) agentArtifactProject(a *wire.Agent) (folder, topic string) {
	folder, _, ok := d.agentDocumentPlace(a)
	if !ok {
		return "", ""
	}
	settings, err := readFolderConfig(folder)
	topic, _ = projectIn(settings, err)
	return folder, topic
}

// askArtifacts is one artifacts/agent call for a session.
func (d *Daemon) askArtifacts(id wire.UUID, build func(topic string) (wire.ArtifactAgentAsk, error)) (wire.ArtifactAgentResult, string, error) {
	var out wire.ArtifactAgentResult
	a := d.Store.Agent(id)
	if a == nil {
		return out, "", &Error{Code: CodeNoSuchAgent, Message: "That conversation is not open any more."}
	}
	call := d.askControl.Load()
	if call == nil || !d.controlHas(wire.CapArtifactsAgent1) {
		return out, "", &Error{Code: wire.FailureNotSupported, Message: "This machine's control plane does not keep artifacts for agents."}
	}
	folder, topic := d.agentArtifactProject(a)
	if topic == "" {
		return out, "", &Error{Code: wire.FailureNotSupported, Message: "This folder is not joined to a project, so it has no artifacts."}
	}
	ask, err := build(topic)
	if err != nil {
		return out, "", err
	}
	ask.Folder, ask.Session = store.FolderURL(folder), id
	ctx, cancel := context.WithTimeout(d.ctx, reportPatience)
	defer cancel()
	raw, err := (*call)(ctx, wire.CallArtifactsAgent.Name, ask)
	var refused *controllink.AskError
	if errors.As(err, &refused) {
		return out, "", &Error{Code: refused.Code, Message: refused.Message}
	}
	if err != nil {
		return out, "", &Error{Code: wire.FailureNotSupported, Message: "The control plane did not answer: " + err.Error() + "."}
	}
	err = json.Unmarshal(raw, &out)
	return out, topic, err
}

// agentFolders are the folders a session was given: where its files may be.
func agentFolders(a *wire.Agent) []string {
	folders := make([]string, 0, 1+len(a.AdditionalDirectories))
	folders = append(folders, store.FolderPath(a.Cwd))
	for _, f := range a.AdditionalDirectories {
		folders = append(folders, store.FolderPath(f))
	}
	return folders
}

// publishArtifact is publish_artifact: the files as the next version of an artifact.
func (d *Daemon) publishArtifact(id wire.UUID, args map[string]json.RawMessage) (string, error) {
	paths, err := stringList(args, "paths")
	if err != nil {
		return "", err
	}
	if len(paths) == 0 || len(paths) > artifacts.MaxLayers {
		return "", Invalid("Nothing was published: give 1 to %d files in `paths`.", artifacts.MaxLayers)
	}
	put := wire.ArtifactPut{ID: strings.TrimSpace(argString(args, "id"))}
	if kind := strings.TrimSpace(argString(args, "kind")); kind != "" {
		k := wire.ArtifactKind(kind)
		put.Kind = &k
	}
	if name := strings.TrimSpace(argString(args, "name")); name != "" {
		put.Name = &name
	}
	if raw, ok := args["labels"]; ok && string(raw) != "null" {
		if json.Unmarshal(raw, &put.Labels) != nil {
			return "", Invalid("Nothing was published: `labels` must be an object of strings.")
		}
	}
	a := d.Store.Agent(id)
	if a == nil {
		return "", &Error{Code: CodeNoSuchAgent, Message: "That conversation is not open any more."}
	}
	layers, err := artifactLayers(paths, agentFolders(a))
	if err != nil {
		return "", err
	}
	put.Layers = layers
	got, project, err := d.askArtifacts(id, func(topic string) (wire.ArtifactAgentAsk, error) {
		put.Topic = topic
		return wire.ArtifactAgentAsk{Put: &put}, nil
	})
	if err != nil {
		return "", err
	}
	if got.Put == nil {
		return "", errors.New("the control plane gave no version")
	}
	r := got.Put
	BroadcastIn(d, project, wire.NotifyAgentArtifactPublished, wire.ArtifactPublishedNotification{
		AgentID: id, Project: project, VersionRef: r.Version.Ref,
	})
	var b strings.Builder
	fmt.Fprintf(&b, "Published version %d of %s (%s): %s\n", r.Version.Number, r.Artifact.Name, r.Artifact.Kind, r.Version.Ref)
	fmt.Fprintf(&b, "The artifact's ref, for its newest version: %s", r.Artifact.Ref)
	if r.Diverged != nil && *r.Diverged {
		b.WriteString("\nAnother version was published at the same time, so the artifact now has two newest versions. A person settles them in its history.")
	}
	return b.String(), nil
}

// artifactLayers reads each file as one layer, inside the session's folders.
func artifactLayers(paths, folders []string) ([]wire.ArtifactLayerPut, error) {
	var layers []wire.ArtifactLayerPut
	titles := map[string]bool{}
	total := 0
	for _, p := range paths {
		p = strings.TrimSpace(p)
		if !filepath.IsAbs(p) {
			return nil, Invalid("Nothing was published: %q is not an absolute path.", p)
		}
		p = filepath.Clean(p)
		if !inScope(p, folders) {
			return nil, Invalid("Nothing was published: %s is outside this agent's folders (%s).", p, strings.Join(folders, ", "))
		}
		info, err := os.Stat(p)
		if err != nil || !info.Mode().IsRegular() {
			return nil, Invalid("Nothing was published: there is no file at %s.", p)
		}
		total += int(info.Size())
		if total > artifacts.MaxPutBytes {
			return nil, Invalid("Nothing was published: the files are more than %d MiB, the most one version holds.", artifacts.MaxPutBytes>>20)
		}
		title := filepath.Base(p)
		if titles[title] {
			return nil, Invalid("Nothing was published: two files are called %s. Each file of a version needs its own name.", title)
		}
		titles[title] = true
		data, err := os.ReadFile(p)
		if err != nil {
			return nil, Invalid("Nothing was published: %s cannot be read: %v.", p, err)
		}
		layers = append(layers, wire.ArtifactLayerPut{Title: title, MediaType: documentMediaType(p), Data: data})
	}
	return layers, nil
}

// readArtifacts is read_artifacts: a list, an artifact's versions, or one version.
func (d *Daemon) readArtifacts(id wire.UUID, args map[string]json.RawMessage) (string, error) {
	refArg := strings.TrimSpace(argString(args, "ref"))
	saveTo := strings.TrimSpace(argString(args, "save_to"))
	versions := argBool(args, "versions")
	switch {
	case refArg == "" && (saveTo != "" || versions):
		return "", Invalid("Nothing was read: `save_to` and `versions` need a `ref`.")
	case refArg == "":
		return d.listArtifactsTool(id, args)
	case versions && saveTo != "":
		return "", Invalid("Nothing was read: `save_to` reads one version, not the list of versions.")
	case versions:
		return d.artifactVersionsTool(id, refArg, strings.TrimSpace(argString(args, "cursor")))
	}
	return d.readArtifactVersion(id, refArg, saveTo)
}

// artifactRef is the ref an agent named: an id in the project, or a stored ref.
func artifactRef(topic, raw string) (string, error) {
	if !strings.Contains(raw, ":") {
		return artifacts.NameRef(topic, raw).String(), nil
	}
	r, err := artifacts.ParseRef(raw)
	if err != nil || !r.Stored() {
		return "", Invalid("Nothing was read: %q is not an artifact's id or ref.", raw)
	}
	return r.String(), nil
}

func (d *Daemon) listArtifactsTool(id wire.UUID, args map[string]json.RawMessage) (string, error) {
	got, _, err := d.askArtifacts(id, func(topic string) (wire.ArtifactAgentAsk, error) {
		list := wire.ArtifactListAsk{Topic: topic}
		for key, field := range map[string]**string{"name": &list.Name, "label": &list.Label, "cursor": &list.Cursor} {
			if v := strings.TrimSpace(argString(args, key)); v != "" {
				*field = &v
			}
		}
		if kind := strings.TrimSpace(argString(args, "kind")); kind != "" {
			k := wire.ArtifactKind(kind)
			list.Kind = &k
		}
		return wire.ArtifactAgentAsk{List: &list}, nil
	})
	if err != nil || got.Page == nil {
		return "", orNoAnswer(err)
	}
	return artifactListWords(*got.Page), nil
}

func (d *Daemon) artifactVersionsTool(id wire.UUID, refArg, cursor string) (string, error) {
	got, _, err := d.askArtifacts(id, func(topic string) (wire.ArtifactAgentAsk, error) {
		r, err := artifactRef(topic, refArg)
		versions := wire.ArtifactVersionsAsk{Ref: r}
		if n, convErr := strconv.Atoi(cursor); convErr == nil && n > 0 {
			before := int64(n)
			versions.Before = &before
		}
		return wire.ArtifactAgentAsk{Versions: &versions}, err
	})
	if err != nil || got.Versions == nil {
		return "", orNoAnswer(err)
	}
	return artifactVersionsWords(*got.Versions), nil
}

// getArtifact is one artifacts/agent get: by the agent's ref when raw is empty.
func (d *Daemon) getArtifact(id wire.UUID, refArg, raw string, content bool) (wire.ArtifactGot, error) {
	got, _, err := d.askArtifacts(id, func(topic string) (wire.ArtifactAgentAsk, error) {
		r := raw
		var err error
		if r == "" {
			r, err = artifactRef(topic, refArg)
		}
		return wire.ArtifactAgentAsk{Get: &wire.ArtifactGet{Ref: r, Content: &content}}, err
	})
	if err != nil || got.Got == nil {
		return wire.ArtifactGot{}, orNoAnswer(err)
	}
	return *got.Got, nil
}

// readArtifactVersion reads one version, with its small text files or into saveTo.
func (d *Daemon) readArtifactVersion(id wire.UUID, refArg, saveTo string) (string, error) {
	var dir string
	if saveTo != "" {
		a := d.Store.Agent(id)
		if a == nil {
			return "", &Error{Code: CodeNoSuchAgent, Message: "That conversation is not open any more."}
		}
		if !filepath.IsAbs(saveTo) || !inScope(filepath.Clean(saveTo), agentFolders(a)) {
			return "", Invalid("Nothing was read: `save_to` has to be an absolute path inside this agent's folders (%s).", strings.Join(agentFolders(a), ", "))
		}
		dir = filepath.Clean(saveTo)
	}
	head, err := d.getArtifact(id, refArg, "", false)
	if err != nil {
		return "", err
	}
	var size int64
	for _, l := range head.Version.Layers {
		size += l.Size
	}
	full := head
	if dir != "" || size <= inlineArtifactRead && hasSmallText(head.Version.Layers) {
		// By the version's own ref: the same bytes, even when a new head came in between.
		if full, err = d.getArtifact(id, refArg, head.Version.Ref, true); err != nil {
			return "", err
		}
	}
	var saved []string
	if dir != "" {
		if saved, err = saveArtifactLayers(dir, full.Version.Layers); err != nil {
			return "", err
		}
	}
	return artifactGotWords(&full, saved), nil
}

func orNoAnswer(err error) error {
	if err != nil {
		return err
	}
	return errors.New("the control plane gave no answer")
}

func hasSmallText(layers []wire.ArtifactLayer) bool {
	for _, l := range layers {
		if l.Size <= inlineArtifactText && textMedia(l.MediaType) {
			return true
		}
	}
	return false
}

func textMedia(media string) bool {
	base, _, err := mime.ParseMediaType(media)
	if err != nil {
		base = media
	}
	return strings.HasPrefix(base, "text/") || base == "application/json" || strings.HasSuffix(base, "+json") ||
		base == "application/xml" || strings.HasSuffix(base, "+xml") || base == "application/yaml"
}

// saveArtifactLayers writes each file into dir, which it makes, and never outside it.
func saveArtifactLayers(dir string, layers []wire.ArtifactLayer) ([]string, error) {
	if err := os.MkdirAll(dir, 0o750); err != nil {
		return nil, Invalid("Nothing was saved: %s cannot be made: %v.", dir, err)
	}
	root, err := os.OpenRoot(dir)
	if err != nil {
		return nil, Invalid("Nothing was saved: %s cannot be opened: %v.", dir, err)
	}
	defer root.Close()
	var out []string
	for i, l := range layers {
		name := fmt.Sprintf("layer-%d", i+1)
		if l.Title != nil && *l.Title != "" {
			name = filepath.Base(*l.Title)
		}
		if name == "." || name == ".." || strings.ContainsAny(name, `/\`) {
			name = fmt.Sprintf("layer-%d", i+1)
		}
		if err := root.WriteFile(name, l.Data, 0o644); err != nil {
			return out, Invalid("%s was not saved: %v.", filepath.Join(dir, name), err)
		}
		out = append(out, filepath.Join(dir, name))
	}
	return out, nil
}

func artifactListWords(page wire.ArtifactListPage) string {
	if len(page.Artifacts) == 0 {
		return "This project has no artifacts that match."
	}
	var b strings.Builder
	for i := range page.Artifacts {
		a := &page.Artifacts[i]
		fmt.Fprintf(&b, "- %s: %s (%s), %d versions, %d bytes, updated %s\n", a.Ref, a.Name, a.Kind, a.Versions, a.Size, a.Updated)
	}
	if page.Next != nil {
		fmt.Fprintf(&b, "More: call again with cursor %q.", *page.Next)
	}
	return strings.TrimSuffix(b.String(), "\n")
}

func artifactVersionsWords(page wire.ArtifactVersionPage) string {
	if len(page.Versions) == 0 {
		return "This artifact has no versions to show."
	}
	var b strings.Builder
	for i := range page.Versions {
		v := &page.Versions[i]
		fmt.Fprintf(&b, "- %d: %s, %s, by %s", v.Number, v.Ref, v.Created, v.Author)
		if v.Capture != nil {
			fmt.Fprintf(&b, " (%s)", *v.Capture)
		}
		if v.Tombstone != nil && *v.Tombstone {
			b.WriteString(", deleted")
		}
		b.WriteString("\n")
	}
	if page.Next != nil {
		fmt.Fprintf(&b, "More: call again with cursor %q.", strconv.FormatInt(*page.Next, 10))
	}
	return strings.TrimSuffix(b.String(), "\n")
}

func artifactGotWords(got *wire.ArtifactGot, saved []string) string {
	a, v := got.Artifact, got.Version
	var b strings.Builder
	fmt.Fprintf(&b, "%s (%s), version %d of %d: %s\nBy %s, %s.", a.Name, a.Kind, v.Number, a.Versions, v.Ref, v.Author, v.Created)
	if v.Tombstone != nil && *v.Tombstone {
		b.WriteString(" This version deletes the artifact: it has no files.")
	}
	for i, l := range v.Layers {
		title := fmt.Sprintf("layer-%d", i+1)
		if l.Title != nil && *l.Title != "" {
			title = *l.Title
		}
		fmt.Fprintf(&b, "\n\n%s (%s, %d bytes)", title, l.MediaType, l.Size)
		switch {
		case i < len(saved):
			fmt.Fprintf(&b, ": saved to %s", saved[i])
		case len(saved) == 0 && l.Data != nil && l.Size <= inlineArtifactText && textMedia(l.MediaType) && utf8.Valid(l.Data):
			fmt.Fprintf(&b, ":\n````\n%s\n````", strings.TrimSuffix(string(l.Data), "\n"))
		}
	}
	if len(saved) == 0 && len(v.Layers) > 0 {
		b.WriteString("\n\nTo get the files, call again with `save_to`.")
	}
	return b.String()
}
