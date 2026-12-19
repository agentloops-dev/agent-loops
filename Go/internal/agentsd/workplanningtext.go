package agentsd

import (
	"os"
	"path/filepath"
	"sort"
	"strings"
	"unicode/utf8"

	"github.com/agentloops-dev/agent-loops/Go/internal/lineage"
	"github.com/agentloops-dev/agent-loops/Go/wire"
	"github.com/yuin/goldmark/ast"
	mdtext "github.com/yuin/goldmark/text"
)

// planningTextMost bounds each of a document's two texts on Goals and Lanes (#8027).
const planningTextMost = 16 << 10

// planningDocText is what Goals and Lanes show of a document (#8027): its description (a
// goal's intended outcome, a lane's rationale) and the rest of its Markdown, with neither
// the title nor the description, so the page says no prose twice.
type planningDocText struct {
	description string
	document    string
	// ref is the document as Docs names it (#8175): a client reads a relative link in it against
	// the path after its "#", and opens the document the link names in Docs.
	ref string
}

// planningTexts reads the documents again from the project's folders: the graph keeps only
// their location, and the text stays in the source document.
func (d *Daemon) planningTexts(project, kind string, st lineage.Store, docs []lineage.Snapshot) map[string]planningDocText {
	folders := map[string][]string{}
	for _, folder := range d.folderPaths() {
		if projectOfFolder(folder) != project {
			continue
		}
		ref, err := wire.ParseRef(d.docRefPrefix(folder) + "-")
		if err != nil {
			continue
		}
		ref.Type = kind
		scope := planningScope(st.Canon(lineage.NodeOf(kind, ref)).Ref)
		folders[scope] = append(folders[scope], folder)
	}
	roots := map[string]*os.Root{}
	defer func() {
		for _, root := range roots {
			if root != nil {
				_ = root.Close()
			}
		}
	}()
	out := map[string]planningDocText{}
	for i := range docs {
		doc := &docs[i]
		if doc.Path == "" {
			continue
		}
		for _, folder := range folders[planningScope(doc.Ref)] {
			root, opened := roots[folder]
			if !opened {
				root, _ = os.OpenRoot(folder)
				roots[folder] = root
			}
			if root == nil {
				continue
			}
			raw, err := readPlanningFile(root, filepath.FromSlash(doc.Path))
			if err != nil || len(raw) > planningBytesMost || !utf8.Valid(raw) {
				continue
			}
			_, body, err := planningFrontMatter(strings.ReplaceAll(string(raw), "\r\n", "\n"))
			if err != nil {
				continue
			}
			text := splitPlanningBody(body, kind)
			text.ref = d.docRefPrefix(folder) + doc.Path
			out[doc.Ref] = text
			break
		}
	}
	return out
}

type planningHeading struct {
	from, to int // the heading's lines
	level    int
	text     string
}

// splitPlanningBody takes the H1 title and the description's section out of the body.
func splitPlanningBody(body, kind string) planningDocText {
	section := "Intended outcome"
	if kind == lineage.KindLane {
		section = "Rationale"
	}
	lines := strings.SplitAfter(body, "\n")
	starts := make([]int, len(lines))
	offset := 0
	for i, line := range lines {
		starts[i] = offset
		offset += len(line)
	}
	lineOf := func(pos int) int { return sort.Search(len(starts), func(i int) bool { return starts[i] > pos }) - 1 }

	src := []byte(body)
	var heads []planningHeading
	doc := lineageMarkdown.Parser().Parse(mdtext.NewReader(src))
	for node := doc.FirstChild(); node != nil; node = node.NextSibling() {
		h, ok := node.(*ast.Heading)
		if !ok || h.Level > 2 || h.Lines().Len() == 0 {
			continue
		}
		first := lineOf(h.Lines().At(0).Start)
		last := lineOf(max(h.Lines().At(h.Lines().Len()-1).Stop-1, h.Lines().At(0).Start))
		// A setext heading's underline is the line after its text.
		if !strings.HasPrefix(strings.TrimLeft(lines[first], " "), "#") && last+1 < len(lines) {
			last++
		}
		heads = append(heads, planningHeading{from: first, to: last + 1, level: h.Level, text: planningText(h, src)})
	}

	dropped := make([]bool, len(lines))
	drop := func(from, to int) {
		for i := from; i < to; i++ {
			dropped[i] = true
		}
	}
	var out planningDocText
	described := false
	for i, h := range heads {
		switch {
		case h.level == 1:
			drop(h.from, h.to)
		case !described && h.text == section:
			end := len(lines)
			if i+1 < len(heads) {
				end = heads[i+1].from
			}
			out.description = boundPlanningText(trimBlankLines(strings.Join(lines[h.to:end], "")))
			drop(h.from, end)
			described = true
		}
	}

	var parts []string
	var part strings.Builder
	flush := func() {
		if text := trimBlankLines(part.String()); text != "" {
			parts = append(parts, text)
		}
		part.Reset()
	}
	for i, line := range lines {
		if dropped[i] {
			flush()
			continue
		}
		part.WriteString(line)
	}
	flush()
	out.document = boundPlanningText(strings.Join(parts, "\n\n"))
	return out
}

// trimBlankLines drops the blank lines before and after the text, and keeps the indent of
// its first line, which can be a code block's.
func trimBlankLines(s string) string {
	lines := strings.Split(s, "\n")
	for len(lines) > 0 && strings.TrimSpace(lines[0]) == "" {
		lines = lines[1:]
	}
	for len(lines) > 0 && strings.TrimSpace(lines[len(lines)-1]) == "" {
		lines = lines[:len(lines)-1]
	}
	return strings.Join(lines, "\n")
}

func boundPlanningText(s string) string {
	if len(s) <= planningTextMost {
		return s
	}
	s = s[:planningTextMost]
	for s != "" && !utf8.ValidString(s) {
		s = s[:len(s)-1]
	}
	return s
}

func (t planningDocText) fields() (description, document, ref *string) {
	if t.description != "" {
		description = new(t.description)
	}
	if t.document != "" {
		document = new(t.document)
	}
	if t.ref != "" {
		ref = new(t.ref)
	}
	return description, document, ref
}
