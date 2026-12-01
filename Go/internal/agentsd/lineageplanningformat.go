package agentsd

import (
	"errors"
	"fmt"
	"io"
	"regexp"
	"strings"
	"unicode"
	"unicode/utf8"

	"github.com/agentloops-dev/agent-loops/Go/internal/lineage"
	"github.com/agentloops-dev/agent-loops/Go/wire"
	"github.com/yuin/goldmark/ast"
	mdtext "github.com/yuin/goldmark/text"
	"go.yaml.in/yaml/v3"
)

var planningSlug = regexp.MustCompile(`^[a-z0-9]+(-[a-z0-9]+)*$`)

func parsePlanningDoc(raw []byte, path, kind string, scope wire.Ref) (lineage.Snapshot, error) {
	if len(raw) > planningBytesMost || !utf8.Valid(raw) {
		return lineage.Snapshot{}, fmt.Errorf("expected UTF-8 Markdown of at most %d bytes", planningBytesMost)
	}
	fields, body, err := planningFrontMatter(strings.ReplaceAll(string(raw), "\r\n", "\n"))
	if err != nil {
		return lineage.Snapshot{}, err
	}
	if fields["type"] != kind {
		return lineage.Snapshot{}, fmt.Errorf("front matter type must be %q in docs/%ss", kind, kind)
	}
	if !planningSlug.MatchString(fields["ref"]) {
		return lineage.Snapshot{}, errors.New("ref must be a lowercase slug")
	}
	scope.Type, scope.ID = kind, fields["ref"]
	if err := scope.Check(); err != nil {
		return lineage.Snapshot{}, err
	}
	s := lineage.Snapshot{Ref: scope.String(), Type: kind, State: lineage.SnapshotOpen}
	if len(path) > planningPathMost || !utf8.ValidString(path) || strings.ContainsFunc(path, unicode.IsControl) {
		return s, errors.New("document path is too long or contains invalid characters")
	}
	s.Path = path
	s.Title, err = planningBody([]byte(body), kind)
	if err != nil {
		return s, err
	}
	if kind == lineage.KindLane {
		s.Forge, s.Query, s.Order = fields["forge"], fields["query"], fields["order"]
		return s, validateLaneFilter(s.Forge, s.Query, s.Order)
	}
	for _, key := range []string{"forge", "query", "order"} {
		if _, ok := fields[key]; ok {
			return s, fmt.Errorf("%s is a lane field", key)
		}
	}
	return s, nil
}

func planningFrontMatter(text string) (map[string]string, string, error) {
	lines := strings.Split(text, "\n")
	if len(lines) == 0 || lines[0] != "---" {
		return nil, "", errors.New("expected YAML front matter opening line")
	}
	for i, line := range lines[1:] {
		if line != "---" {
			continue
		}
		var root yaml.Node
		decoder := yaml.NewDecoder(strings.NewReader(strings.Join(lines[1:i+1], "\n")))
		if err := decoder.Decode(&root); err != nil {
			return nil, "", fmt.Errorf("invalid YAML front matter: %w", err)
		}
		if len(root.Content) != 1 || root.Content[0].Kind != yaml.MappingNode {
			return nil, "", errors.New("front matter must be one YAML mapping")
		}
		if err := decoder.Decode(new(yaml.Node)); !errors.Is(err, io.EOF) {
			return nil, "", errors.New("front matter must contain only one YAML mapping")
		}
		fields, err := planningFields(root.Content[0])
		return fields, strings.Join(lines[i+2:], "\n"), err
	}
	return nil, "", errors.New("expected YAML front matter closing line")
}

func planningFields(mapping *yaml.Node) (map[string]string, error) {
	fields := map[string]string{}
	for i := 0; i < len(mapping.Content); i += 2 {
		key, value := mapping.Content[i], mapping.Content[i+1]
		switch key.Value {
		case "type", "ref", "forge", "query", "order":
		default:
			return nil, fmt.Errorf("unsupported front matter field at line %d", key.Line+1)
		}
		if _, seen := fields[key.Value]; seen || key.ShortTag() != "!!str" || value.Kind != yaml.ScalarNode || value.ShortTag() != "!!str" {
			return nil, fmt.Errorf("front matter field %s must occur once and have a string value", key.Value)
		}
		fields[key.Value] = value.Value
	}
	return fields, nil
}

func planningBody(body []byte, kind string) (string, error) {
	doc := lineageMarkdown.Parser().Parse(mdtext.NewReader(body))
	var title, section string
	sections := map[string]bool{}
	for node := doc.FirstChild(); node != nil; node = node.NextSibling() {
		if h, ok := node.(*ast.Heading); ok {
			text := planningText(h, body)
			switch h.Level {
			case 1:
				if title != "" || text == "" {
					return "", errors.New("expected one nonempty H1 title")
				}
				title = text
			case 2:
				section = text
			}
			continue
		}
		if planningSectionBlock(section, node) && planningText(node, body) != "" {
			sections[section] = true
		}
	}
	switch {
	case title == "":
		return "", errors.New("expected one nonempty H1 title")
	case kind == lineage.KindGoal && !sections["Intended outcome"]:
		return "", errors.New(`section "Intended outcome" must contain text`)
	case kind == lineage.KindGoal && !sections["Success criteria"]:
		return "", errors.New(`section "Success criteria" must contain a nonempty list item`)
	case kind == lineage.KindLane && !sections["Rationale"]:
		return "", errors.New(`section "Rationale" must contain text`)
	}
	return lineage.BoundSnapshotTitle(title), nil
}

func planningSectionBlock(section string, node ast.Node) bool {
	switch section {
	case "Intended outcome", "Rationale":
		return true
	case "Success criteria":
		return node.Kind() == ast.KindList
	default:
		return false
	}
}

func planningText(node ast.Node, source []byte) string {
	var text strings.Builder
	_ = ast.Walk(node, func(n ast.Node, entering bool) (ast.WalkStatus, error) {
		if entering {
			switch n := n.(type) {
			case *ast.Text:
				text.Write(n.Value(source))
				if n.SoftLineBreak() || n.HardLineBreak() {
					text.WriteByte(' ')
				}
			case *ast.String:
				text.Write(n.Value)
			case *ast.AutoLink:
				text.Write(n.Label(source))
			}
		}
		return ast.WalkContinue, nil
	})
	return strings.Join(strings.Fields(text.String()), " ")
}

// GitHub's supported subset is a sequence of qualifiers, with double quotes around
// label names that contain spaces or colons. Board membership is evaluated separately.
var laneTerm = regexp.MustCompile(`^(-?[a-z]+):(?:"([^"]+)"|([^"\s]+))(?:[ \t]+|$)`)
var laneRepo = regexp.MustCompile(`^[a-zA-Z0-9_.-]+/[a-zA-Z0-9_.-]+$`)

type laneFilter struct {
	topic       string
	state       string
	labels      []string
	excluded    []string
	parentless  bool
	newestFirst bool
	forgeNext   bool
}

func validateLaneFilter(forge, query, order string) error {
	_, err := compileLaneFilter(forge, query, order)
	return err
}

func compileLaneFilter(forge, query, order string) (laneFilter, error) {
	filter := laneFilter{newestFirst: order == "updated-desc", forgeNext: order == "forge-next"}
	if forge != "github" {
		return laneFilter{}, errors.New("lane forge must be github")
	}
	if order != "updated-asc" && order != "updated-desc" && !filter.forgeNext {
		return laneFilter{}, errors.New("lane order must be updated-asc, updated-desc or forge-next")
	}
	if len(query) > 512 || strings.ContainsFunc(query, func(r rune) bool { return unicode.IsControl(r) && r != '\t' }) {
		return laneFilter{}, errors.New("lane query must be at most 512 bytes and on one line")
	}
	var issue bool
	for query = strings.TrimSpace(query); query != ""; {
		term := laneTerm.FindStringSubmatch(query)
		if term == nil {
			return laneFilter{}, errors.New("invalid lane query term")
		}
		key, quoted, bare := term[1], term[2], term[3]
		switch {
		case key == "repo" && filter.topic == "" && laneRepo.MatchString(bare):
			filter.topic = strings.ToLower(bare)
		case key == "is" && !issue && bare == "issue":
			issue = true
		case key == "is" && filter.state == "" && (bare == "open" || bare == "closed"):
			filter.state = bare
		case key == "no" && bare == "parent-issue" && !filter.parentless:
			filter.parentless = true
		case key == "-label" && validLaneLabel(quoted, bare):
			filter.excluded = append(filter.excluded, quoted+bare)
		case key == "label" && validLaneLabel(quoted, bare):
			filter.labels = append(filter.labels, quoted+bare)
		default:
			return laneFilter{}, fmt.Errorf("unsupported or repeated lane query term %q", strings.TrimSpace(term[0]))
		}
		query = query[len(term[0]):]
	}
	if filter.topic == "" || !issue {
		return laneFilter{}, errors.New("lane query must include repo:OWNER/REPO and is:issue")
	}
	return filter, nil
}

func validLaneLabel(quoted, bare string) bool {
	// GitHub reads comma-separated unquoted labels as OR.
	if quoted != "" {
		return strings.TrimSpace(quoted) != "" && len(quoted) < 64
	}
	return bare != "" && len(bare) < 64 && !strings.Contains(bare, ",")
}
