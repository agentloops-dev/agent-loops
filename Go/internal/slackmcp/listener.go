package slackmcp

import (
	"context"
	"encoding/json"
	"errors"
	"log/slog"
	"strconv"
	"strings"
	"sync"
	"time"

	"github.com/coder/chat/adapters/slack/slackapi"
	"github.com/coder/websocket"
	"github.com/coder/websocket/wsjson"

	"github.com/agentloops-dev/agent-loops/Go/wire"
)

// The listener holds the Socket Mode connection open while the server runs, acknowledges
// each request at once (Slack wants it inside three seconds), and puts the messages and
// the answers into the inbox. A dropped connection opens again, slower after each failure.
// Slack shares an app's events between its open connections, so run one server per app.

// questionBlock starts the block_id of the options ask_question posts; the id follows.
const questionBlock = "agents-question:"

const (
	firstRetry    = 5 * time.Second
	lastRetry     = 5 * time.Minute
	maxAnswers    = 1000
	socketIdle    = 2 * time.Minute
	socketTimeout = 30 * time.Second
)

// Listener fills an Inbox from Slack.
type Listener struct {
	Workspace *Workspace
	Inbox     *Inbox
	Logger    *slog.Logger

	mu       sync.Mutex
	refused  error
	answered map[string]bool
}

// Refused is why Slack last refused the tokens, or nil.
func (l *Listener) Refused() error {
	if l == nil {
		return nil
	}
	l.mu.Lock()
	defer l.mu.Unlock()
	return l.refused
}

func (l *Listener) refuse(err error) {
	l.mu.Lock()
	defer l.mu.Unlock()
	l.refused = err
}

// Run listens until ctx ends. With no tokens it returns at once.
func (l *Listener) Run(ctx context.Context) {
	api, err := l.Workspace.client()
	if err != nil {
		return
	}
	app := api.WithToken(strings.TrimSpace(l.Workspace.AppToken))
	wait := firstRetry
	for ctx.Err() == nil {
		if _, err := l.Workspace.whoami(ctx); err != nil {
			l.refuse(err)
		} else if l.listen(ctx, app) {
			wait = firstRetry
		}
		select {
		case <-ctx.Done():
			return
		case <-time.After(wait):
		}
		wait = min(lastRetry, wait*2)
	}
}

// listen reads one connection in arrival order so the first answer wins.
func (l *Listener) listen(ctx context.Context, app *slackapi.Client) bool {
	handshake, cancelHandshake := context.WithTimeout(ctx, socketTimeout)
	address, err := app.OpenConnection(handshake)
	if err != nil {
		cancelHandshake()
		l.socketOpenFailed(ctx, err)
		return false
	}

	socketContext, cancelSocket := context.WithCancel(ctx)
	defer cancelSocket()
	idle := time.AfterFunc(socketTimeout, cancelSocket)
	defer idle.Stop()
	conn, response, err := websocket.Dial(handshake, address, &websocket.DialOptions{
		OnPingReceived: func(context.Context, []byte) bool {
			idle.Reset(socketIdle)
			return true
		},
	})
	cancelHandshake()
	if response != nil && response.Body != nil {
		_ = response.Body.Close()
	}
	if err != nil {
		if ctx.Err() == nil {
			l.Logger.Warn("slack: could not connect to Socket Mode")
		}
		return false
	}
	defer func() { _ = conn.CloseNow() }()
	conn.SetReadLimit(1 << 20)

	connected := false
	for {
		var envelope struct {
			Type       string          `json:"type"`
			EnvelopeID string          `json:"envelope_id"`
			Payload    json.RawMessage `json:"payload"`
		}
		if err := wsjson.Read(socketContext, conn, &envelope); err != nil {
			if ctx.Err() == nil {
				l.Logger.Warn("slack: Socket Mode connection stopped")
			}
			return connected
		}
		idle.Reset(socketIdle)
		if envelope.EnvelopeID != "" {
			ackContext, cancelAck := context.WithTimeout(socketContext, 3*time.Second)
			err := wsjson.Write(ackContext, conn, map[string]string{"envelope_id": envelope.EnvelopeID})
			cancelAck()
			if err != nil {
				return connected
			}
		}
		switch envelope.Type {
		case "hello":
			connected = true
			l.refuse(nil)
		case "disconnect":
			return connected
		case "events_api":
			l.eventsAPI(ctx, envelope.Payload)
		case "interactive":
			l.interaction(ctx, envelope.Payload)
		}
	}
}

func (l *Listener) socketOpenFailed(ctx context.Context, err error) {
	if ctx.Err() != nil {
		return
	}
	var rejected *slackapi.APIError
	if errors.As(err, &rejected) {
		switch rejected.Code {
		case "not_authed", "invalid_auth", "account_inactive", "token_revoked", "token_expired",
			"not_allowed_token_type", "missing_scope", "link_disabled":
			l.refuse(errors.New("slack refused the app-level token: set SLACK_APP_TOKEN again (an xapp- token with connections:write, Socket Mode on)"))
			return
		}
	}
	l.Logger.Warn("slack: could not open Socket Mode")
}

// eventsAPI keeps a message or app mention. Slack can send both for a mention.
func (l *Listener) eventsAPI(ctx context.Context, payload json.RawMessage) {
	e, err := slackapi.ParseEnvelope(payload)
	if err != nil {
		return
	}
	ev, ok, err := e.MessageEvent()
	if err != nil || !ok {
		return
	}
	mention := ev.Type == slackapi.EventTypeAppMention
	if !mention {
		switch ev.Subtype {
		case "", "thread_broadcast", "file_share":
		default:
			return // an edit, a deletion, a join, a bot's message
		}
	}
	m := incoming{channel: ev.Channel, channelType: ev.ChannelType, user: ev.User, team: ev.UserTeam,
		ts: ev.TS, threadTs: ev.ThreadTS, text: ev.Text, bot: ev.BotID != "", mention: mention}
	if m.team == "" {
		m.team = e.TeamID
	}
	l.message(ctx, &m)
}

// incoming is a message as the events say it.
type incoming struct {
	channel, channelType, user, team, ts, threadTs, text string
	bot, mention                                         bool
}

func (l *Listener) message(ctx context.Context, m *incoming) {
	me, _ := l.Workspace.whoami(ctx)
	if m.bot || m.user == "" || m.user == me.user || m.channel == "" || m.ts == "" {
		return
	}
	channelType := m.channelType
	if channelType == "" && strings.HasPrefix(m.channel, "D") {
		channelType = "im"
	}
	mentioned := m.mention || channelType == "im" || me.user != "" && strings.Contains(m.text, "<@"+me.user+">")
	thread := ""
	if m.threadTs != "" && m.threadTs != m.ts {
		thread = m.threadTs
	}
	data := map[string]any{"channel": m.channel, "channelType": channelType, "user": m.user, "team": m.team,
		"ts": m.ts, "threadTs": thread, "mentioned": mentioned}
	l.Inbox.add(&item{id: MessageReceived + ":" + m.channel + ":" + m.ts, name: MessageReceived, at: tsTime(m.ts),
		data: data, sender: l.Workspace.sender(ctx, m.team, m.user),
		channel: m.channel, user: m.user, thread: thread, mentioned: mentioned})
}

// interaction keeps the first answer to a question, and makes the question say who answered
// so nobody presses it again.
func (l *Listener) interaction(ctx context.Context, payload json.RawMessage) {
	var cb struct {
		slackapi.BlockActionsPayload
		Actions []struct {
			slackapi.BlockAction
			Text struct {
				Text string `json:"text"`
			} `json:"text"`
		} `json:"actions"`
	}
	if err := json.Unmarshal(payload, &cb); err != nil || cb.Type != slackapi.InteractionTypeBlockActions {
		return
	}
	for _, act := range cb.Actions {
		question, ok := strings.CutPrefix(act.BlockID, questionBlock)
		if !ok || question == "" {
			continue
		}
		if id, _, scoped := strings.Cut(question, "|"); scoped && wire.ValidProjectChatQuestionID(id) {
			continue
		}
		index, err := strconv.Atoi(act.Value)
		if err != nil || !l.first(question) {
			return
		}
		channel := cb.Container.ChannelID
		if channel == "" {
			channel = cb.Channel.ID
		}
		ts := cb.Container.MessageTS
		if ts == "" && cb.Message != nil {
			ts = cb.Message.TS
		}
		team := cb.User.TeamID
		if team == "" {
			team = cb.Team.ID
		}
		option := act.Text.Text
		data := map[string]any{"question": question, "channel": channel, "ts": ts, "threadTs": cb.Container.ThreadTS,
			"user": cb.User.ID, "team": team, "option": option, "index": index}
		l.Inbox.add(&item{id: QuestionAnswered + ":" + question, name: QuestionAnswered, at: time.Now(), data: data,
			sender: l.Workspace.sender(ctx, team, cb.User.ID), channel: channel, user: cb.User.ID, question: question})
		var questionText string
		if cb.Message != nil {
			questionText = cb.Message.Text
		}
		l.markAnswered(ctx, channel, ts, questionText, cb.User.ID, option)
		return
	}
}

// first is true the first time a question is answered while the server runs.
func (l *Listener) first(question string) bool {
	l.mu.Lock()
	defer l.mu.Unlock()
	if l.answered[question] {
		return false
	}
	if l.answered == nil || len(l.answered) >= maxAnswers {
		l.answered = map[string]bool{}
	}
	l.answered[question] = true
	return true
}

// markAnswered puts the answer in place of the options.
func (l *Listener) markAnswered(ctx context.Context, channel, ts, question, user, option string) {
	api, err := l.Workspace.client()
	if err != nil || channel == "" || ts == "" {
		return
	}
	ctx, cancel := context.WithTimeout(ctx, 10*time.Second)
	defer cancel()
	answer := "<@" + user + "> answered: *" + escape(option) + "*"
	blocks := []slackapi.Block{
		slackBlock{"type": "section", "text": markdown(question)},
		slackBlock{"type": "context", "elements": []map[string]string{markdown(answer)}},
	}
	if _, err := api.UpdateMessage(ctx, slackapi.UpdateMessageRequest{Channel: channel, TS: ts, Text: question, Blocks: blocks}); err != nil {
		l.Logger.Warn("slack: could not mark the question answered", "err", said(err))
	}
}

// tsTime is a Slack ts (seconds.micro) as a time; now when it is not one.
func tsTime(ts string) time.Time {
	sec, micro, _ := strings.Cut(ts, ".")
	s, err := strconv.ParseInt(sec, 10, 64)
	if err != nil {
		return time.Now()
	}
	us, _ := strconv.ParseInt((micro + "000000")[:6], 10, 64)
	return time.Unix(s, us*1000)
}

// escape keeps text from being read as Slack's markup: a link, a mention, @channel.
func escape(text string) string {
	return strings.NewReplacer("&", "&amp;", "<", "&lt;", ">", "&gt;").Replace(text)
}
