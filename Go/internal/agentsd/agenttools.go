package agentsd

import (
	"encoding/json"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"time"

	"github.com/agentloops-dev/agent-loops/Go/internal/agentsd/store"
	"github.com/agentloops-dev/agent-loops/Go/wire"
)

// show_file, suggest_next_prompt and ask_question, as DaemonCore+AppTools answers them on the
// Swift host.

const (
	shownNote        = "Shown in the person's empty prompt. They may take it, edit it, or ignore it."
	shownLineLimit   = 10_000_000
	suggestionLabel  = 60
	suggestionPrompt = 2_000
)

func prefix(s string, n int) string {
	if r := []rune(s); len(r) > n {
		return string(r[:n])
	}
	return s
}

func isMarkdown(path string) bool {
	switch strings.ToLower(strings.TrimPrefix(filepath.Ext(path), ".")) {
	case "md", "markdown", "mdown", "mkd":
		return true
	}
	return false
}

// showFile is show_file: a file put in front of the person, in the files pane, and on the
// record as a card where it was called.
func (d *Daemon) showFile(id wire.UUID, args map[string]json.RawMessage) (string, error) {
	path := strings.TrimSpace(argString(args, "path"))
	if !strings.HasPrefix(path, "/") {
		return "", Invalid("No file was shown: `path` has to be an absolute path, starting at `/`.")
	}
	file := wire.ShownFile{Path: filepath.Clean(path)}
	if n, ok := argInt(args, "line"); ok && n >= 1 && n <= shownLineLimit {
		line := int64(n)
		file.Line = &line
	}
	var chart struct {
		Mark, X, Y, Color string
		Title             *string
	}
	if raw, ok := args["chart"]; ok && json.Unmarshal(raw, &chart) == nil {
		x, y := strings.TrimSpace(chart.X), strings.TrimSpace(chart.Y)
		if x != "" && y != "" {
			mark := wire.ChartMark(strings.ToLower(chart.Mark))
			switch mark {
			case "bar", "line", "point", "area":
			default:
				mark = "bar"
			}
			hint := wire.ChartHint{Mark: mark, X: x, Y: y, Title: chart.Title}
			if c := strings.TrimSpace(chart.Color); c != "" {
				hint.Color = &c
			}
			file.Chart = &hint
		}
	}
	a := d.Store.Agent(id)
	if a == nil {
		return "", &Error{Code: CodeNoSuchAgent, Message: "That conversation is not open any more, so the file was not shown."}
	}
	folders := []string{store.FolderPath(a.Cwd)}
	for _, f := range a.AdditionalDirectories {
		folders = append(folders, store.FolderPath(f))
	}
	if !inScope(file.Path, folders) {
		return "", Invalid("Outside this agent's folders (%s)", strings.Join(folders, ", "))
	}
	st, err := os.Stat(file.Path)
	exists := err == nil
	if !exists {
		// A Markdown page may be shown before its first write, in a folder that is there.
		if fi, err := os.Stat(filepath.Dir(file.Path)); !isMarkdown(file.Path) || err != nil || !fi.IsDir() {
			return "", Invalid("There is no file at %s.", file.Path)
		}
	} else if st.IsDir() {
		return "", Invalid("%s is a folder, and this shows a file.", file.Path)
	}
	d.mu.Lock()
	windows := len(d.clients)
	d.mu.Unlock()
	if windows == 0 {
		return "", &Error{Code: CodeNoSuchAgent, Message: "No window is open, so there was nowhere to show it."}
	}
	BroadcastIn(d, d.projectOfAgent(id), wire.NotifyAgentShowFile, wire.ShowFileNotification{AgentID: id, File: file})
	d.record(id, wire.TranscriptEntryKind{FileShown: &wire.TranscriptEntryKindFileShown{Value: file}})
	// A file nobody has in front of them yet is a mark on the row until they look (#1802):
	// ending 2, "I have something for you", never Needs you.
	if !d.watched(id) {
		d.change(id, func(a *wire.Agent) { a.FileToSee = &file })
	}
	d.live(id).noteShown()
	name := filepath.Base(file.Path)
	if !exists {
		return name + " is open, empty, in the files pane beside this conversation, and will fill as you write it. " +
			"Just write; do not paste the file back.", nil
	}
	place := ""
	if file.Line != nil {
		place = " at line " + strconv.FormatInt(*file.Line, 10)
	}
	return name + " is open" + place + " in the files pane beside this conversation. Say what they are looking at; do not paste the file back.", nil
}

// suggestNextPrompt is suggest_next_prompt: one suggestion, in the person's empty prompt.
func (d *Daemon) suggestNextPrompt(id wire.UUID, args map[string]json.RawMessage) (string, error) {
	label, prompt := strings.TrimSpace(argString(args, "label")), strings.TrimSpace(argString(args, "prompt"))
	if label == "" || prompt == "" {
		return "", Invalid("Nothing was suggested: send a non-empty `label` and `prompt`.")
	}
	if d.Store.Agent(id) == nil {
		return "", &Error{Code: CodeNoSuchAgent, Message: "That conversation is not open any more, so the suggestions were not shown."}
	}
	if d.live(id).asking() {
		return "", Invalid("Nothing was suggested: you have a question waiting to be answered.")
	}
	s := wire.SuggestedPrompt{ID: store.NewUUID(), Label: prefix(label, suggestionLabel), Prompt: prefix(prompt, suggestionPrompt)}
	d.change(id, func(a *wire.Agent) { a.SuggestedPrompts = []wire.SuggestedPrompt{s} })
	return shownNote, nil
}

// hangUp is hang_up (#2375): the person said they were done talking, so the client in
// voice mode on this chat says the reply and turns voice mode off.
func (d *Daemon) hangUp(id wire.UUID, _ map[string]json.RawMessage) (string, error) {
	t := now()
	if d.change(id, func(a *wire.Agent) { a.VoiceHungUpAt = &t }) == nil {
		return "", &Error{Code: CodeNoSuchAgent, Message: "That conversation is not open any more."}
	}
	return "Voice mode ends once your reply has been said. Keep the goodbye short.", nil
}

// asker is the agent's live self, when it may ask the person: its conversation open, and a
// turn of its own running. notWorking is what it is told when no turn is.
func (d *Daemon) asker(id wire.UUID, notWorking string) (*live, error) {
	if d.Store.Agent(id) == nil {
		return nil, &Error{Code: CodeNoSuchAgent, Message: "That conversation is not open any more, so nobody was asked."}
	}
	l := d.live(id)
	l.mu.Lock()
	inTurn := l.inTurn
	l.mu.Unlock()
	// A call from a runtime working on its own, ahead of any word of it (#4323), begins
	// that turn.
	if !inTurn && !l.beginUnprompted() {
		return nil, &Error{Code: -32600, Message: notWorking}
	}
	return l, nil
}

// askQuestion is ask_question: the person asked, as a form held like the runtime's own, and the
// call answered with what they said.
func (d *Daemon) askQuestion(id wire.UUID, args map[string]json.RawMessage) (string, error) {
	return d.askQuestionWithArchivePolicy(id, args, false)
}

func (d *Daemon) askQuestionWithArchivePolicy(id wire.UUID, args map[string]json.RawMessage, keepOnArchive bool) (string, error) {
	note, answered, err := d.askForm(id, args, nil, nowFunc().Add(formHoldLimit), keepOnArchive)
	if err == nil && !answered {
		return formStillOpen, nil
	}
	return note, err
}

// needUserHelpPrefix starts the title of a need_user_help card (#8009), so Needs you says
// the agent is blocked, not that it asks a question.
const needUserHelpPrefix = "Needs help: "

// helpStillOpen is what need_user_help says when the same request is open already: the
// person has it, and a second card would only be a duplicate.
const helpStillOpen = "That request for help is open already in Needs you. Your place is kept: end your turn. " +
	"You'll be started again with the reply when they answer it. Do not ask again."

// needUserHelp is need_user_help (#8009): the agent has tried what it can and needs a person.
// It is ask_question's form, with the blocker as its title and the help needed as its one
// free-text question, so it is the same Needs you card on every client, kept on disk past
// the turn, and its reply comes back to this session. The same open request is not made
// twice.
func (d *Daemon) needUserHelp(id wire.UUID, args map[string]json.RawMessage) (string, error) {
	blocker := strings.Join(strings.Fields(argString(args, "blocker")), " ")
	help := strings.TrimSpace(argString(args, "help_needed"))
	if blocker == "" || help == "" {
		return "", Invalid("Nobody was asked: send a non-empty `blocker` and `help_needed`.")
	}
	title, prompt := needUserHelpPrefix+blocker, "Help needed: "+help
	if d.helpAlreadyOpen(id, title, prompt) {
		return helpStillOpen, nil
	}
	q, _ := json.Marshal([]map[string]string{{"id": "reply", "prompt": prompt}})
	t, _ := json.Marshal(title)
	a := d.Store.Agent(id)
	return d.askQuestionWithArchivePolicy(id, map[string]json.RawMessage{"title": t, "questions": q}, a != nil && a.StartedByWorkflow != nil)
}

// helpAlreadyOpen is whether this agent has an open request with this title and question:
// a retry of a need_user_help call, also after the host restarted.
func (d *Daemon) helpAlreadyOpen(id wire.UUID, title, prompt string) bool {
	list := d.listRequests(wire.RequestsListStateOpen, "")
	for i := range list {
		r := &list[i]
		e := r.Detail.Elicitation
		if r.AskedBy == nil || *r.AskedBy != id || e == nil || e.Message == nil || *e.Message != title || e.Mode.Form == nil {
			continue
		}
		if ps := e.Mode.Form.Value.Properties; len(ps) == 1 && ps[0].Title != nil && *ps[0].Title == prompt {
			return true
		}
	}
	return false
}

// askForm is askQuestion, false when the form is left open at until (#4986); its answer
// then goes to late when it is not nil (#4261), and as a prompt when it is.
func (d *Daemon) askForm(id wire.UUID, args map[string]json.RawMessage, late func(note string), until time.Time, keepOnArchive bool) (string, bool, error) {
	title := strings.TrimSpace(argString(args, "title"))
	var raw []struct {
		ID            string `json:"id"`
		Prompt        string `json:"prompt"`
		AllowMultiple *bool  `json:"allow_multiple"`
		Options       []struct {
			ID    string  `json:"id"`
			Label *string `json:"label"`
		} `json:"options"`
	}
	if json.Unmarshal(args["questions"], &raw) != nil || len(raw) == 0 {
		return "", false, Invalid("Nothing was asked: send at least one question in `questions`.")
	}
	var props []wire.ElicitationSchemaProperty
	for _, q := range raw {
		qid, prompt := strings.TrimSpace(q.ID), strings.TrimSpace(q.Prompt)
		if qid == "" || prompt == "" {
			return "", false, Invalid("Nothing was asked: each question needs an `id` and a `prompt`.")
		}
		var choices []wire.ElicitationSchemaPropertyChoice
		for _, o := range q.Options {
			if v := strings.TrimSpace(o.ID); v != "" {
				t := v
				if o.Label != nil {
					t = *o.Label
				}
				choices = append(choices, wire.ElicitationSchemaPropertyChoice{Value: v, Title: t})
			}
		}
		p := wire.ElicitationSchemaProperty{Name: qid, Title: &prompt, IsRequired: true}
		switch {
		case len(choices) == 0:
			p.Kind = wire.ElicitationSchemaPropertyKind{String: &wire.ElicitationSchemaPropertyKindString{}}
		case q.AllowMultiple != nil && *q.AllowMultiple:
			p.Kind = wire.ElicitationSchemaPropertyKind{MultiSelect: &wire.ElicitationSchemaPropertyKindMultiSelect{Items: choices}}
		default:
			p.Kind = wire.ElicitationSchemaPropertyKind{String: &wire.ElicitationSchemaPropertyKindString{Choices: choices}}
		}
		props = append(props, p)
	}
	image, err := d.askedImage(id, args)
	if err != nil {
		return "", false, err
	}
	l, err := d.asker(id, "A question can only be asked while this agent is working.")
	if err != nil {
		return "", false, err
	}
	schema := wire.ElicitationSchema{Properties: props}
	var message *string
	if title != "" {
		schema.Title = &title
		message = &title
	} else if len(props) == 1 {
		message = props[0].Title
	}
	req := wire.ElicitationRequest{ID: store.NewUUID(), AgentID: id, Message: message,
		Mode: wire.ElicitationRequestMode{Form: &wire.ElicitationRequestModeForm{Value: schema}}, Scope: wire.ElicitationRequestScopeSession,
		AskedAt: now()}
	if keepOnArchive {
		req.KeepOnArchive = &keepOnArchive
	}
	req.ImagePath = image
	if err := d.formRefused(&req); err != nil {
		return "", false, err
	}
	r, answered := l.holdAskedForm(&req, late, until)
	if !answered {
		return "", false, nil
	}
	if r.byMessage {
		return answeredByMessage, true, nil
	}
	if r.dismissed {
		return dismissedWords, true, nil
	}
	var said []wire.ElicitationAnswer
	if r.action == wire.AnswerElicitationRequestActionAccept {
		said = answers(schema, r.content, message)
	}
	return askQuestionNote(r.action, said, r.reason), true, nil
}

// askedImage is ask_question's optional `image` (#9653): the path of one existing image inside
// the agent's folders, shown on the question's card. Nothing is copied: clients read it with
// files/read, under the same file rules as the agent's own files. A path that is not an image,
// is outside the folders or is not there refuses the call, so the agent asks again without it.
func (d *Daemon) askedImage(id wire.UUID, args map[string]json.RawMessage) (*string, error) {
	path := strings.TrimSpace(argString(args, "image"))
	if path == "" {
		return nil, nil
	}
	if !strings.HasPrefix(path, "/") {
		return nil, Invalid("Nobody was asked: `image` has to be an absolute path, starting at `/`.")
	}
	path = filepath.Clean(path)
	if _, ok := imageKinds[strings.ToLower(strings.TrimPrefix(filepath.Ext(path), "."))]; !ok {
		return nil, Invalid("Nobody was asked: %s is not an image file. Ask again without `image`.", filepath.Base(path))
	}
	a := d.Store.Agent(id)
	if a == nil {
		return nil, &Error{Code: CodeNoSuchAgent, Message: "That conversation is not open any more, so nobody was asked."}
	}
	folders := []string{store.FolderPath(a.Cwd)}
	for _, f := range a.AdditionalDirectories {
		folders = append(folders, store.FolderPath(f))
	}
	if !inScope(path, folders) {
		return nil, Invalid("Outside this agent's folders (%s)", strings.Join(folders, ", "))
	}
	if st, err := os.Stat(path); err != nil || st.IsDir() {
		return nil, Invalid("There is no image at %s. Ask again without `image`.", path)
	}
	return &path, nil
}
