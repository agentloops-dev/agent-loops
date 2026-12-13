// Package forgediff adapts Git patches to the diff format shared by forge pages.
package forgediff

import (
	"strings"

	"github.com/bluekeyes/go-gitdiff/gitdiff"
)

// Line is one changed or context line, without its patch prefix or line feed.
type Line struct {
	Kind string `json:"kind"`
	Text string `json:"text"`
}

// Hunk is one block of changes with its original line numbers.
type Hunk struct {
	OldStart int    `json:"oldStart"`
	NewStart int    `json:"newStart"`
	Lines    []Line `json:"lines"`
}

// File is a changed file in a full Git diff.
type File struct {
	Path, Previous, Change      string
	Additions, Deletions, Lines int
	Hunks                       []Hunk
	Binary                      bool
}

// Parse reads a full Git diff, returning any complete files before a parse error.
func Parse(diff string) ([]File, error) {
	patch, _, err := gitdiff.Parse(strings.NewReader(diff))
	files := make([]File, 0, len(patch))
	for _, f := range patch {
		file := File{
			Path: f.NewName, Previous: f.OldName, Change: "modified",
			Hunks: convertHunks(f.TextFragments), Binary: f.IsBinary,
		}
		switch {
		case f.IsNew:
			file.Change = "added"
		case f.IsDelete:
			file.Change, file.Path = "removed", f.OldName
		case f.IsRename:
			file.Change = "renamed"
		}
		for _, fragment := range f.TextFragments {
			file.Additions += int(fragment.LinesAdded)
			file.Deletions += int(fragment.LinesDeleted)
			file.Lines += len(fragment.Lines)
		}
		files = append(files, file)
	}
	return files, err
}

// Hunks reads a forge's per-file patch, which can omit the file header.
func Hunks(patch string) []Hunk {
	if strings.HasPrefix(patch, "@@ ") {
		patch = "--- file\n+++ file\n" + patch
	}
	files, _, _ := gitdiff.Parse(strings.NewReader(patch))
	if len(files) == 0 {
		return []Hunk{}
	}
	return convertHunks(files[0].TextFragments)
}

func convertHunks(fragments []*gitdiff.TextFragment) []Hunk {
	hunks := make([]Hunk, 0, len(fragments))
	for _, fragment := range fragments {
		hunk := Hunk{
			OldStart: int(fragment.OldPosition), NewStart: int(fragment.NewPosition),
			Lines: make([]Line, 0, len(fragment.Lines)),
		}
		for _, line := range fragment.Lines {
			var kind string
			switch line.Op {
			case gitdiff.OpContext:
				kind = "context"
			case gitdiff.OpAdd:
				kind = "added"
			case gitdiff.OpDelete:
				kind = "removed"
			}
			hunk.Lines = append(hunk.Lines, Line{Kind: kind, Text: strings.TrimSuffix(line.Line, "\n")})
		}
		hunks = append(hunks, hunk)
	}
	return hunks
}
