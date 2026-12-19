package agentsd

import (
	"errors"
	"fmt"
	"io/fs"
	"log"
	"os"
	"path/filepath"
	"strings"
	"unicode"

	"github.com/agentloops-dev/agent-loops/Go/internal/agentsd/store"
	"github.com/agentloops-dev/agent-loops/Go/wire"
)

// A meeting's Markdown file (#8016, epic #7327): docs/meetings/<name>.md in the meeting's
// folder, with its notes and a link to each issue it filed. The store keeps the notes and the
// items; the file is written again from them after each change, so a change to the notes and
// a change to an issue at different times both stay in it. Its name is chosen at the first
// write and kept on the meeting, so a new title never moves it, and a name that another file
// has already is never taken: the next free one (<name>-2.md, …) is.

const (
	meetingFilesDir = "docs/meetings"
	// meetingFileNames is the most names tried for one title.
	meetingFileNames = 100
	// meetingFileSlug is the most characters of a title that go in a file's name.
	meetingFileSlug = 80
)

// meetingFileMarker is the first line of a meeting's file: it says which meeting the file is
// for, so the app never writes over another meeting's file or a person's own.
func meetingFileMarker(id wire.UUID) string {
	return fmt.Sprintf("<!-- Agent Loops meeting %s. The app writes this file again after each change: edit the notes in the meeting. -->", id)
}

// meetingFileSlugOf is a title as a safe file name: lower-case letters and digits, with one
// dash for each run of anything else.
func meetingFileSlugOf(title string) string {
	var b strings.Builder
	dash := false
	for _, r := range strings.ToLower(title) {
		if r < unicode.MaxASCII && (unicode.IsLetter(r) || unicode.IsDigit(r)) {
			if dash && b.Len() > 0 {
				b.WriteByte('-')
			}
			dash = false
			b.WriteRune(r)
			if b.Len() >= meetingFileSlug {
				break
			}
			continue
		}
		dash = true
	}
	if b.Len() == 0 {
		return "meeting"
	}
	return b.String()
}

// meetingFileFree says whether the file at path is free for meeting id: absent, or the
// meeting's own.
func meetingFileFree(path string, id wire.UUID) (bool, error) {
	b, err := os.ReadFile(path)
	if errors.Is(err, fs.ErrNotExist) {
		return true, nil
	}
	if err != nil {
		return false, err
	}
	first, _, _ := strings.Cut(string(b), "\n")
	return first == meetingFileMarker(id), nil
}

// meetingFileName is the file of meeting m, relative to its folder: the one it has while it
// is still free, else the first free name for its title.
func meetingFileName(folder string, m *wire.Meeting) (string, error) {
	if m.NotesFile != nil && *m.NotesFile != "" {
		free, err := meetingFileFree(filepath.Join(folder, filepath.FromSlash(*m.NotesFile)), m.ID)
		if err != nil || free {
			return *m.NotesFile, err
		}
	}
	slug := meetingFileSlugOf(m.Title)
	for n := 1; n <= meetingFileNames; n++ {
		name := slug
		if n > 1 {
			name = fmt.Sprintf("%s-%d", slug, n)
		}
		rel := meetingFilesDir + "/" + name + ".md"
		free, err := meetingFileFree(filepath.Join(folder, filepath.FromSlash(rel)), m.ID)
		if err != nil {
			return "", err
		}
		if free {
			return rel, nil
		}
	}
	return "", fmt.Errorf("%s has %d files named %s already", meetingFilesDir, meetingFileNames, slug)
}

// meetingFileText is the file's Markdown: the meeting, its notes, and each issue once.
func meetingFileText(m *wire.Meeting, notes *wire.MeetingNotes, items []wire.MeetingActionItem) string {
	var b strings.Builder
	b.WriteString(meetingFileMarker(m.ID) + "\n\n")
	fmt.Fprintf(&b, "# %s\n\n", strings.TrimSpace(m.Title))
	fmt.Fprintf(&b, "Started %s.\n\n", m.StartedAt.Time().Local().Format("2006-01-02 15:04"))
	b.WriteString("## Notes\n\n")
	if notes != nil && strings.TrimSpace(notes.Markdown) != "" {
		b.WriteString(strings.TrimSpace(notes.Markdown) + "\n\n")
	} else {
		b.WriteString("No notes yet.\n\n")
	}
	b.WriteString("## Issues\n\n")
	seen := map[wire.URL]bool{}
	for i := range items {
		item := &items[i]
		if item.Issue == nil || item.Issue.URL == "" || seen[item.Issue.URL] {
			continue
		}
		seen[item.Issue.URL] = true
		closed := ""
		if item.State == wire.MeetingActionItemStateClosed {
			closed = " (closed)"
		}
		fmt.Fprintf(&b, "- [%s#%d](%s)%s: %s\n", item.Issue.Repo, item.Issue.Number, item.Issue.URL, closed,
			strings.Join(strings.Fields(item.Text), " "))
	}
	if len(seen) == 0 {
		b.WriteString("No issues yet.\n")
	}
	return b.String()
}

// writeMeetingFile writes the meeting's file again from the store, and keeps its name or the
// failure on the meeting. A meeting with no notes and no issues gets no file until it has one.
func (d *Daemon) writeMeetingFile(id wire.UUID) {
	d.meetingFileMu.Lock()
	defer d.meetingFileMu.Unlock()
	r, err := d.readMeeting(id)
	if err != nil {
		log.Printf("meeting %s: file: %v", id, err)
		return
	}
	m := r.Meeting
	hasIssue := false
	for i := range r.ActionItems {
		hasIssue = hasIssue || r.ActionItems[i].Issue != nil
	}
	if m.NotesFile == nil && !hasIssue && (r.Notes == nil || strings.TrimSpace(r.Notes.Markdown) == "") {
		return
	}
	folder := store.FolderPath(m.Folder)
	name, err := meetingFileName(folder, &m)
	if err == nil {
		// store-bounds: not a store: the person's own Markdown file in their folder, one per meeting.
		err = store.WriteAtomically(filepath.Join(folder, filepath.FromSlash(name)),
			[]byte(meetingFileText(&m, r.Notes, r.ActionItems)), 0o644)
	}
	var failure *string
	if err != nil {
		shown := name
		if shown == "" {
			shown = meetingFilesDir + "/" + meetingFileSlugOf(m.Title) + ".md"
		}
		// The path is in the line already: the reason is the system's own words.
		var pathErr *fs.PathError
		if errors.As(err, &pathErr) {
			err = pathErr.Err
		}
		failure = new(fmt.Sprintf("Could not save the notes in %s: %v.", shown, err))
		name = deref(m.NotesFile)
	}
	if deref(m.NotesFile) == name && deref(m.NotesFileError) == deref(failure) {
		return
	}
	if _, err := d.meetings().SetNotesFile(id, name, failure, nowFunc()); err != nil {
		log.Printf("meeting %s: file: %v", id, err)
	}
}
