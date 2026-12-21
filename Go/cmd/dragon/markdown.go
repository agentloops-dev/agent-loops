package main

import (
	"regexp"
	"strings"
	"unicode"
	"unicode/utf8"

	"github.com/yuin/goldmark"
	"github.com/yuin/goldmark/ast"
	"github.com/yuin/goldmark/extension"
	extast "github.com/yuin/goldmark/extension/ast"
	"github.com/yuin/goldmark/text"
)

// An agent's reply is Markdown. On a terminal the transcript draws it (#7266); anywhere
// else (a pipe, a file) it stays as the agent wrote it. The reply streams, so the drawing
// goes a line at a time: block marks (headings, lists, quotes, fences, tables) are read
// per line with a little state, and the marks inside a line (bold, italic, code, links)
// are read by goldmark, which the repo already has. A glamour-style renderer was left out:
// it takes whole documents (no stream), brings its own colours instead of the design
// tokens, and pulls in a large tree of packages.

// mdParser reads the inline marks of one line.
var mdParser = goldmark.New(goldmark.WithExtensions(extension.Strikethrough)).Parser()

// span is a piece of text in one look.
type span struct {
	text                       string
	bold, italic, strike, link bool
	code                       bool
	heading, quiet             bool
}

var (
	reFence   = regexp.MustCompile("^\\s{0,3}(`{3,}|~{3,})")
	reHeading = regexp.MustCompile(`^\s{0,3}(#{1,6})\s+(.*?)(\s+#+)?\s*$`)
	reRule    = regexp.MustCompile(`^\s{0,3}([-*_])(\s*[-*_]){2,}\s*$`)
	reQuote   = regexp.MustCompile(`^\s{0,3}>\s?(.*)$`)
	reList    = regexp.MustCompile(`^(\s*)([-*+]|\d{1,9}[.)])\s+(.*)$`)
	reDivider = regexp.MustCompile(`^\s*\|?\s*:?-+:?\s*(\|\s*:?-+:?\s*)*\|?\s*$`)
)

// mdState is what the drawing remembers between lines.
type mdState struct {
	fence string     // the mark that closes the code block being drawn, or ""
	cand  string     // a line with | that may be a table's header
	table [][]string // the rows (header first) of a table being read
	inTbl bool
}

// cleanText takes out what a terminal would act on: escapes and other controls (a tab
// becomes a space), the right-to-left and isolate marks that reorder text. The reply is
// data; it never draws outside its own cells.
func cleanText(s string) string {
	return strings.Map(func(r rune) rune {
		switch {
		case r == '\t':
			return ' '
		case r == '\n':
			return r
		case r < 0x20 || (r >= 0x7f && r < 0xa0):
			return -1
		case r >= 0x202a && r <= 0x202e, r >= 0x2066 && r <= 0x2069, r == 0x200e, r == 0x200f, r == 0x061c:
			return -1
		case r == utf8.RuneError:
			return -1
		}
		return r
	}, s)
}

// codeText is the words of a code span.
func codeText(n *ast.CodeSpan, src []byte) string {
	var b strings.Builder
	for t := n.FirstChild(); t != nil; t = t.NextSibling() {
		if tt, ok := t.(*ast.Text); ok {
			b.Write(tt.Segment.Value(src))
		}
	}
	return b.String()
}

// spanText is the words of spans, without their looks.
func spanText(sps []span) string {
	var b strings.Builder
	for _, sp := range sps {
		b.WriteString(sp.text)
	}
	return b.String()
}

// inliner collects the spans of one line.
type inliner struct {
	src []byte
	out []span
}

func (w *inliner) add(cur span, s string) {
	if s == "" {
		return
	}
	cur.text = s
	if k := len(w.out); k > 0 && sameLook(w.out[k-1], cur) {
		w.out[k-1].text += s
		return
	}
	w.out = append(w.out, cur)
}

// inline reads the marks inside one line into spans.
func inline(s string) []span {
	w := &inliner{src: []byte(s)}
	doc := mdParser.Parse(text.NewReader(w.src))
	for b := doc.FirstChild(); b != nil; b = b.NextSibling() {
		w.walk(b, span{})
	}
	return w.out
}

func (w *inliner) walk(n ast.Node, cur span) {
	for c := n.FirstChild(); c != nil; c = c.NextSibling() {
		switch v := c.(type) {
		case *ast.Text:
			w.add(cur, string(v.Segment.Value(w.src)))
			if v.SoftLineBreak() || v.HardLineBreak() {
				w.add(cur, " ")
			}
		case *ast.String:
			w.add(cur, string(v.Value))
		case *ast.CodeSpan:
			cur.code = true
			w.add(cur, codeText(v, w.src))
			cur.code = false
		case *ast.Emphasis:
			k := cur
			k.bold, k.italic = k.bold || v.Level >= 2, k.italic || v.Level < 2
			w.walk(c, k)
		case *extast.Strikethrough:
			k := cur
			k.strike = true
			w.walk(c, k)
		case *ast.Link:
			w.link(v, cur)
		case *ast.AutoLink:
			k := cur
			k.link = true
			w.add(k, string(v.URL(w.src)))
		case *ast.RawHTML:
			for i := 0; i < v.Segments.Len(); i++ {
				seg := v.Segments.At(i)
				w.add(cur, string(seg.Value(w.src)))
			}
		default:
			w.walk(c, cur)
		}
	}
}

// link draws a link's label, then its address in quiet words when the label is not it.
func (w *inliner) link(v *ast.Link, cur span) {
	k := cur
	k.link = true
	before := len(w.out)
	w.walk(v, k)
	if u := string(v.Destination); u != "" && u != spanText(w.out[before:]) {
		cur.quiet = true
		w.add(cur, " ("+u+")")
	}
}

func sameLook(a, b span) bool {
	a.text, b.text = "", ""
	return a == b
}

// inline is inline with the look of this terminal: with no colour a code span keeps its
// backticks, so it still reads (and wraps with them counted).
func (t *transcript) inline(s string) []span {
	sps := inline(s)
	if !t.st.on {
		for i := range sps {
			if sps[i].code {
				sps[i].text = "`" + sps[i].text + "`"
			}
		}
	}
	return sps
}

// paintSpan draws a span: colour and attributes on a coloured terminal; with no colour a
// code span keeps its backticks and the rest is its words, so it still reads.
func (t *transcript) paintSpan(sp span) string {
	if !t.st.on {
		return sp.text
	}
	s := sp.text
	switch {
	case sp.code:
		s = t.st.paint(roleCode, s)
	case sp.link:
		s = t.st.paint(roleBrand, "\x1b[4m"+s+"\x1b[24m")
	case sp.quiet:
		s = t.st.paint(roleQuiet, s)
	case sp.heading:
		s = t.st.paint(roleBrand, s)
	}
	if sp.bold || sp.heading {
		s = t.st.bold(s)
	}
	if sp.italic {
		s = "\x1b[3m" + s + "\x1b[23m"
	}
	if sp.strike {
		s = "\x1b[9m" + s + "\x1b[29m"
	}
	return s
}

func (t *transcript) paintSpans(sps []span) string {
	var b strings.Builder
	for _, sp := range sps {
		b.WriteString(t.paintSpan(sp))
	}
	return b.String()
}

func spansWidth(sps []span) int {
	n := 0
	for _, sp := range sps {
		n += visibleWidth(sp.text)
		if !sp.code {
			continue
		}
	}
	return n
}

// wrapSpans cuts a line of spans to rows of at most n cells at its spaces (a word wider
// than n is cut); n <= 0 is one row. A code span's backticks (no colour) are counted by
// the caller leaving 2 spare cells; they are rarely the last cell of a row.
func wrapSpans(sps []span, n int) [][]span {
	if n <= 0 || spansWidth(sps) <= n {
		return [][]span{sps}
	}
	// words: runs of non-space cells that keep their looks.
	var words [][]span
	var cur []span
	flush := func() {
		if len(cur) > 0 {
			words = append(words, cur)
			cur = nil
		}
	}
	for _, sp := range sps {
		rest := sp.text
		for rest != "" {
			i := strings.IndexFunc(rest, unicode.IsSpace)
			switch {
			case i < 0:
				k := sp
				k.text = rest
				cur = append(cur, k)
				rest = ""
			case i == 0:
				flush()
				_, size := utf8.DecodeRuneInString(rest)
				rest = rest[size:]
			default:
				k := sp
				k.text = rest[:i]
				cur = append(cur, k)
				rest = rest[i:]
			}
		}
	}
	flush()
	var rows [][]span
	var row []span
	used := 0
	endRow := func() {
		rows = append(rows, row)
		row, used = nil, 0
	}
	for _, w := range words {
		for spansWidth(w) > n { // a word wider than a row is cut
			if used > 0 {
				endRow()
			}
			head, tail := cutSpans(w, n)
			row = head
			endRow()
			w = tail
		}
		ww := spansWidth(w)
		if used > 0 && used+1+ww > n {
			endRow()
		}
		if used > 0 {
			row = append(row, span{text: " "})
			used++
		}
		row = append(row, w...)
		used += ww
	}
	if len(row) > 0 || len(rows) == 0 {
		endRow()
	}
	return rows
}

// cutSpans splits spans after n cells.
func cutSpans(sps []span, n int) (head, tail []span) {
	used := 0
	for i, sp := range sps {
		for j, r := range sp.text {
			w := cellWidth(r)
			if used+w > n && used > 0 || (used+w > n && j > 0) {
				a, b := sp, sp
				a.text, b.text = sp.text[:j], sp.text[j:]
				head = append(head, sps[:i]...)
				if a.text != "" {
					head = append(head, a)
				}
				tail = append([]span{b}, sps[i+1:]...)
				return head, tail
			}
			used += w
		}
	}
	return sps, nil
}

// emit puts rows under the speaker (the first row) and the indent (the rest).
func (t *transcript) emit(rows []string) []string {
	if len(rows) == 0 {
		return nil
	}
	out := make([]string, len(rows))
	for i, r := range rows {
		if i == 0 {
			out[i] = t.head + r
		} else {
			out[i] = indent + r
		}
	}
	t.head = indent
	return out
}

// mdRows draws spans under a prefix: the first row starts with first, the others with rest.
func (t *transcript) mdRows(first, rest string, sps []span) []string {
	room := t.room()
	if room > 0 {
		room = max(room-visibleWidth(first), 4)
	}
	rows := wrapSpans(sps, room)
	out := make([]string, len(rows))
	for i, r := range rows {
		p := rest
		if i == 0 {
			p = first
		}
		out[i] = p + t.paintSpans(r)
	}
	return out
}

// mdLine draws one whole line of a reply and returns the rows it adds. A line of a table
// that may still grow is held, and adds nothing yet.
func (t *transcript) mdLine(line string) []string {
	m := &t.md
	if m.fence != "" {
		if c := reFence.FindStringSubmatch(line); len(c) > 1 && c[1][0] == m.fence[0] && len(c[1]) >= len(m.fence) && strings.TrimSpace(line[len(c[0]):]) == "" {
			m.fence = ""
			return nil
		}
		return t.emit(t.codeRows(line))
	}
	var out []string
	if m.inTbl {
		if strings.Contains(line, "|") {
			m.table = append(m.table, splitRow(line))
			return nil
		}
		out = append(out, t.emit(t.tableRows())...)
		m.inTbl, m.table = false, nil
	}
	if m.cand != "" {
		c := m.cand
		m.cand = ""
		if reDivider.MatchString(line) && strings.Contains(line, "|") || reDivider.MatchString(line) && strings.Contains(line, "-") && strings.Contains(c, "|") && len(splitRow(c)) == len(splitRow(line)) {
			m.inTbl, m.table = true, [][]string{splitRow(c)}
			return out
		}
		out = append(out, t.emit(t.blockRows(c))...)
	}
	if strings.Contains(line, "|") && !reFence.MatchString(line) {
		m.cand = line
		return out
	}
	if c := reFence.FindStringSubmatch(line); c != nil {
		m.fence = c[1]
		return out
	}
	return append(out, t.emit(t.blockRows(line))...)
}

// mdFlush ends what is held: a table that was read, or a line that waited to be a header.
func (t *transcript) mdFlush() []string {
	m := &t.md
	var out []string
	if m.inTbl {
		out = t.emit(t.tableRows())
	} else if m.cand != "" {
		out = t.emit(t.blockRows(m.cand))
	}
	t.md = mdState{fence: m.fence}
	return out
}

// codeRows is a line of a code block: as written, cut at the room, never wrapped at words.
func (t *transcript) codeRows(line string) []string {
	room := t.room()
	var out []string
	rs := []rune(line)
	for {
		n, w := 0, 0
		for n < len(rs) && (room <= 0 || w+cellWidth(rs[n]) <= room-2) {
			w += cellWidth(rs[n])
			n++
		}
		if n == len(rs) || n == 0 {
			n = len(rs)
		}
		out = append(out, "  "+t.st.paint(roleCode, string(rs[:n])))
		rs = rs[n:]
		if len(rs) == 0 {
			return out
		}
	}
}

// blockRows draws a line outside a fence or a table: a heading, a rule, a quote, a list
// item or a paragraph line.
func (t *transcript) blockRows(line string) []string {
	if strings.TrimSpace(line) == "" {
		return []string{""}
	}
	if c := reHeading.FindStringSubmatch(line); c != nil {
		sps := t.inline(c[2])
		for i := range sps {
			sps[i].heading = true
		}
		first := ""
		if !t.st.on {
			first = c[1] + " "
		}
		return t.mdRows(first, strings.Repeat(" ", len(first)), sps)
	}
	if reRule.MatchString(line) {
		mark := "─"
		if !t.st.on {
			mark = "-"
		}
		return []string{t.st.paint(roleQuiet, strings.Repeat(mark, min(max(t.room(), 8), 40)))}
	}
	if c := reQuote.FindStringSubmatch(line); c != nil {
		bar := t.st.paint(roleQuiet, "│ ")
		if !t.st.on {
			bar = "> "
		}
		sps := t.inline(c[1])
		for i := range sps {
			sps[i].italic = true
		}
		return t.mdRows(bar, bar, sps)
	}
	if c := reList.FindStringSubmatch(line); c != nil {
		lead := strings.Repeat(" ", min(len(c[1])/2*2, 8))
		mark := c[2]
		if mark == "-" || mark == "*" || mark == "+" {
			mark = "•"
			if !t.st.on {
				mark = "-"
			}
		}
		first := lead + t.st.paint(roleQuiet, mark) + " "
		return t.mdRows(first, lead+strings.Repeat(" ", visibleWidth(mark)+1), t.inline(c[3]))
	}
	return t.mdRows("", "", t.inline(strings.TrimLeft(line, " ")))
}

// splitRow cuts a table row at its pipes (not an escaped one), without the outer pipes.
func splitRow(line string) []string {
	s := strings.TrimSpace(line)
	s = strings.TrimPrefix(s, "|")
	if strings.HasSuffix(s, "|") && !strings.HasSuffix(s, `\|`) {
		s = s[:len(s)-1]
	}
	var cells []string
	var b strings.Builder
	for i := 0; i < len(s); i++ {
		if s[i] == '\\' && i+1 < len(s) && s[i+1] == '|' {
			b.WriteByte('|')
			i++
			continue
		}
		if s[i] == '|' {
			cells = append(cells, strings.TrimSpace(b.String()))
			b.Reset()
			continue
		}
		b.WriteByte(s[i])
	}
	return append(cells, strings.TrimSpace(b.String()))
}

// tableRows draws the rows read: columns sized to their words, cut to fit the room,
// each cell wrapped in its column; the header in bold over a rule.
func (t *transcript) tableRows() []string {
	rowsIn := t.md.table
	cols := 0
	for _, r := range rowsIn {
		cols = max(cols, len(r))
	}
	cells, widths := t.tableCells(rowsIn, cols)
	fitColumns(widths, t.room())
	sep := t.st.paint(roleQuiet, " │ ")
	if !t.st.on {
		sep = " | "
	}
	var out []string
	for i := range cells {
		out = append(out, t.tableRow(cells[i], widths, sep)...)
		if i == 0 {
			out = append(out, t.tableRule(widths))
		}
	}
	return out
}

// tableRow draws one row: each cell wrapped in its column, side by side.
func (t *transcript) tableRow(row [][]span, widths []int, sep string) []string {
	cols := len(widths)
	wrapped := make([][][]span, cols)
	height := 1
	for j := range wrapped {
		wrapped[j] = wrapSpans(row[j], widths[j])
		height = max(height, len(wrapped[j]))
	}
	out := make([]string, 0, height)
	for h := 0; h < height; h++ {
		var b strings.Builder
		for j := range wrapped {
			var part []span
			if h < len(wrapped[j]) {
				part = wrapped[j][h]
			}
			if j > 0 {
				b.WriteString(sep)
			}
			b.WriteString(t.paintSpans(part))
			if j < cols-1 {
				b.WriteString(strings.Repeat(" ", max(widths[j]-spansWidth(part), 0)))
			}
		}
		out = append(out, strings.TrimRight(b.String(), " "))
	}
	return out
}

// tableRule is the line under the header.
func (t *transcript) tableRule(widths []int) string {
	bar, join := "-", "-+-"
	if t.st.on {
		bar, join = "─", "─┼─"
	}
	rule := make([]string, len(widths))
	for j := range rule {
		rule[j] = strings.Repeat(bar, widths[j])
	}
	return t.st.paint(roleQuiet, strings.Join(rule, join))
}

func sum(v []int) int {
	n := 0
	for _, x := range v {
		n += x
	}
	return n
}

// mdText takes a chunk of a reply: each line it ends is drawn and goes up; the rest waits.
func (t *transcript) mdText(text string) []string {
	var out []string
	for {
		i := strings.IndexByte(text, '\n')
		if i < 0 {
			t.text += text
			return out
		}
		out = append(out, t.mdLine(t.text+text[:i])...)
		t.text = ""
		text = text[i+1:]
	}
}

// mdPartial is the line not ended yet, as far as it reads: its last row (the earlier rows
// of a long line go up when the line ends).
func (t *transcript) mdPartial() string {
	if t.md.fence != "" {
		rows := t.codeRows(t.text)
		return t.head + rows[len(rows)-1]
	}
	rows := t.mdRows("", "", t.inline(t.text))
	return t.head + rows[len(rows)-1]
}

// tableCells reads each cell's marks (the header in bold) and gives each column the width
// of its widest cell.
func (t *transcript) tableCells(rowsIn [][]string, cols int) ([][][]span, []int) {
	cells := make([][][]span, len(rowsIn))
	widths := make([]int, cols)
	for i, r := range rowsIn {
		cells[i] = make([][]span, cols)
		for j := 0; j < cols; j++ {
			if j < len(r) {
				cells[i][j] = t.inline(r[j])
			}
			if i == 0 {
				for k := range cells[i][j] {
					cells[i][j][k].bold = true
				}
			}
			widths[j] = max(widths[j], spansWidth(cells[i][j]))
		}
	}
	return cells, widths
}

// fitColumns narrows the widest column a cell at a time until the table fits the room
// (0 is no limit); a column keeps 4 cells at least.
func fitColumns(widths []int, room int) {
	const gap = 3 // " │ "
	if room <= 0 {
		return
	}
	for sum(widths)+gap*(len(widths)-1) > room {
		w := 0
		for j := range widths {
			if widths[j] > widths[w] {
				w = j
			}
		}
		if widths[w] <= 4 {
			return
		}
		widths[w]--
	}
}
