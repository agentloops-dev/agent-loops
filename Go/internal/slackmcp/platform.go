package slackmcp

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"net/http"
	"net/url"
	"regexp"
	"strconv"
	"strings"
	"time"

	"github.com/slack-go/slack"
	"github.com/slack-go/slack/slackevents"

	"github.com/agentloops-dev/agent-loops/Go/wire"
)

var (
	platformApp       = regexp.MustCompile(`^A[A-Z0-9]{1,31}$`)
	platformWorkspace = regexp.MustCompile(`^T[A-Z0-9]{1,31}$`)
	platformBot       = regexp.MustCompile(`^B[A-Z0-9]{1,31}$`)
	platformChannel   = regexp.MustCompile(`^[CGD][A-Z0-9]{1,31}$`)
	platformUser      = regexp.MustCompile(`^[UW][A-Z0-9]{1,31}$`)
	platformTimestamp = regexp.MustCompile(`^[0-9]{1,12}\.[0-9]{6}$`)
)

type PlatformChannel struct {
	App       string
	Workspace string
	Bot       string
	Channel   string
}

func (c PlatformChannel) Valid() bool {
	return platformApp.MatchString(c.App) && platformWorkspace.MatchString(c.Workspace) &&
		platformBot.MatchString(c.Bot) && platformChannel.MatchString(c.Channel)
}

func (c PlatformChannel) ProjectEndpoint() string {
	return strings.Join([]string{c.Workspace, c.Channel, c.App, c.Bot}, "/")
}

func ParseProjectEndpoint(endpoint string) (PlatformChannel, bool) {
	parts := strings.Split(endpoint, "/")
	if len(parts) != 4 {
		return PlatformChannel{}, false
	}
	channel := PlatformChannel{Workspace: parts[0], Channel: parts[1], App: parts[2], Bot: parts[3]}
	return channel, channel.Valid()
}

// VerifyPlatformChannel verifies the App identity and the bot's access before
// its administrator sends any route registration to the control plane.
func VerifyPlatformChannel(ctx context.Context, client *slack.Client, channel string) (PlatformChannel, error) {
	var out PlatformChannel
	if !platformChannel.MatchString(channel) {
		return out, errors.New("give a Slack channel or app inbox ID")
	}
	auth, err := client.AuthTestContext(ctx)
	if err != nil || auth.BotID == "" || auth.TeamID == "" {
		return out, errors.New("the token must belong to the workspace's Slack App bot")
	}
	bot, err := client.GetBotInfoContext(ctx, slack.GetBotInfoParameters{Bot: auth.BotID})
	if err != nil || bot.AppID == "" || bot.ID != auth.BotID || bot.Deleted {
		return out, errors.New("could not verify with Slack the app for this token")
	}
	info, err := client.GetConversationInfoContext(ctx, &slack.GetConversationInfoInput{ChannelID: channel})
	if err != nil || info.ID != channel || info.IsExtShared ||
		(!info.IsMember && (!info.IsIM || !strings.HasPrefix(channel, "D"))) || info.IsArchived {
		return out, errors.New("the Slack App cannot read this channel or inbox")
	}
	out = PlatformChannel{App: bot.AppID, Workspace: auth.TeamID, Bot: auth.BotID, Channel: channel}
	if !out.Valid() {
		return PlatformChannel{}, errors.New("unexpected Slack app or channel identifiers")
	}
	return out, nil
}

func VerifyPlatformSignature(header http.Header, body []byte, secret []byte) error {
	verifier, err := slack.NewSecretsVerifier(header, string(secret))
	if err != nil {
		return err
	}
	if _, err := verifier.Write(body); err != nil {
		return err
	}
	return verifier.Ensure()
}

type PlatformDelivery struct {
	Workspace, App, Channel string
	Project                 string
	Challenge               string
	Uninstalled             bool
	Occurrence              *wire.MCPOccurrence
}

// DecodePlatformInteraction reads a signed Slack form after the caller checks the original body.
func DecodePlatformInteraction(body []byte) (PlatformDelivery, error) {
	form, err := url.ParseQuery(string(body))
	if err != nil || len(form["payload"]) != 1 {
		return PlatformDelivery{}, errors.New("invalid Slack interaction form")
	}
	var payload slack.InteractionCallback
	if err := json.Unmarshal([]byte(form.Get("payload")), &payload); err != nil {
		return PlatformDelivery{}, err
	}
	if payload.Type != slack.InteractionTypeBlockActions || len(payload.ActionCallback.BlockActions) != 1 ||
		payload.Container.Type != "message" || payload.Container.IsEphemeral || payload.Container.IsAppUnfurl {
		return PlatformDelivery{}, nil
	}
	action := payload.ActionCallback.BlockActions[0]
	if action == nil {
		return PlatformDelivery{}, nil
	}
	marker, owned := strings.CutPrefix(action.BlockID, questionBlock)
	question, project, scoped := strings.Cut(marker, "|")
	if !owned || !scoped || !wire.ValidProjectID(project) || !wire.ValidProjectChatQuestionID(question) ||
		action.Type != "button" || action.ActionID != "answer-"+action.Value || !validProjectSlackOption(action.Value) ||
		!platformTimestamp.MatchString(action.ActionTs) || !platformApp.MatchString(payload.APIAppID) ||
		payload.User.TeamID != "" && payload.User.TeamID != payload.Team.ID {
		return PlatformDelivery{}, nil
	}
	thread := payload.Container.ThreadTs
	if thread == "" {
		thread = payload.Message.ThreadTimestamp
	}
	if thread == "" {
		thread = payload.Container.MessageTs
	}
	at := tsTime(action.ActionTs).UTC()
	if at.Year() > 9999 {
		return PlatformDelivery{}, nil
	}
	out := PlatformDelivery{Workspace: payload.Team.ID, App: payload.APIAppID, Channel: payload.Container.ChannelID, Project: project}
	out.Occurrence = &wire.MCPOccurrence{
		EventId: "slack:answer:" + out.Workspace + "/" + out.Channel + "#" + question, Name: QuestionAnswered,
		Timestamp: at.Format(time.RFC3339Nano),
		Data: map[string]wire.JSONValue{"team": platformString(out.Workspace), "channel": platformString(out.Channel), "user": platformString(payload.User.ID),
			"message": platformString(payload.Container.MessageTs), "thread": platformString(thread), "question": platformString(question), "answer": platformString(action.Value)},
	}
	if _, ok := ProjectAnswer(out.Occurrence); !ok {
		return PlatformDelivery{}, nil
	}
	return out, nil
}

func validProjectSlackOption(id string) bool {
	index, err := strconv.Atoi(id)
	return err == nil && index >= 0 && index < maxOptions && strconv.Itoa(index) == id
}

func ProjectAnswer(occurrence *wire.MCPOccurrence) (wire.ProjectChatAnswerReference, bool) {
	var ref wire.ProjectChatAnswerReference
	if occurrence.Name != QuestionAnswered || len(occurrence.Data) != 7 {
		return ref, false
	}
	var team, user string
	for key, value := range map[string]*string{
		"team": &team, "user": &user, "channel": &ref.Space, "message": &ref.Message,
		"thread": &ref.Thread, "question": &ref.Question, "answer": &ref.Option,
	} {
		if json.Unmarshal(occurrence.Data[key], value) != nil {
			return ref, false
		}
	}
	ref.Provider, ref.Source, ref.Sender = Provider, team+"/"+ref.Space, team+"/"+user
	return ref, platformWorkspace.MatchString(team) && platformUser.MatchString(user) &&
		platformChannel.MatchString(ref.Space) && platformTimestamp.MatchString(ref.Message) &&
		platformTimestamp.MatchString(ref.Thread) && wire.ValidProjectChatQuestionID(ref.Question) &&
		validProjectSlackOption(ref.Option) && occurrence.EventId == "slack:answer:"+ref.Source+"#"+ref.Question
}

// DecodePlatformDelivery extracts provider references. Call it only after
// verifying the signature over the original HTTP body.
func DecodePlatformDelivery(body []byte) (PlatformDelivery, error) {
	var out PlatformDelivery
	parsed, err := slackevents.ParseEvent(body, slackevents.OptionNoVerifyToken())
	if err != nil {
		return out, err
	}
	switch envelope := parsed.Data.(type) {
	case *slackevents.EventsAPIURLVerificationEvent:
		if envelope.Challenge == "" || len(envelope.Challenge) > 512 {
			return out, errors.New("invalid Slack verification challenge")
		}
		out.Challenge = envelope.Challenge
		return out, nil
	case *slackevents.EventsAPICallbackEvent:
		out.Workspace, out.App = envelope.TeamID, envelope.APIAppID
		if parsed.InnerEvent.Type == "app_uninstalled" {
			out.Uninstalled = true
			return out, nil
		}
		if envelope.IsExtSharedChannel {
			return out, nil
		}
	default:
		return out, nil
	}
	message, ok := parsed.InnerEvent.Data.(*slackevents.MessageEvent)
	if !ok || message.SubType != "" || message.BotID != "" ||
		(message.UserTeam != "" && message.UserTeam != out.Workspace) ||
		(message.SourceTeam != "" && message.SourceTeam != out.Workspace) ||
		!platformWorkspace.MatchString(out.Workspace) || !platformChannel.MatchString(message.Channel) ||
		!platformUser.MatchString(message.User) || !platformTimestamp.MatchString(message.TimeStamp) {
		return out, nil
	}
	seconds, fractional, _ := strings.Cut(message.TimeStamp, ".")
	unix, _ := strconv.ParseInt(seconds, 10, 64)
	micros, _ := strconv.ParseInt(fractional, 10, 64)
	at := time.Unix(unix, micros*1000).UTC()
	if at.Year() > 9999 {
		return out, nil
	}
	data := map[string]wire.JSONValue{
		"team": platformString(out.Workspace), "channel": platformString(message.Channel),
		"user": platformString(message.User), "ts": platformString(message.TimeStamp),
	}
	if platformTimestamp.MatchString(message.ThreadTimeStamp) {
		data["threadTs"] = platformString(message.ThreadTimeStamp)
	}
	out.Channel = message.Channel
	out.Occurrence = &wire.MCPOccurrence{
		EventId: fmt.Sprintf("slack:message:%s/%s#%s", out.Workspace, out.Channel, message.TimeStamp),
		Name:    MessageReceived, Timestamp: at.Format(time.RFC3339Nano), Data: data,
	}
	return out, nil
}

func platformString(value string) json.RawMessage {
	raw, _ := json.Marshal(value)
	return raw
}

func PlatformSender(occurrence *wire.MCPOccurrence) (wire.ChannelSender, bool) {
	if ref, ok := ProjectAnswer(occurrence); ok {
		return wire.ChannelSender{Channel: Provider, Identity: ref.Sender}, true
	}
	var team, user string
	if occurrence.Name != MessageReceived || json.Unmarshal(occurrence.Data["team"], &team) != nil ||
		json.Unmarshal(occurrence.Data["user"], &user) != nil || !platformWorkspace.MatchString(team) || !platformUser.MatchString(user) {
		return wire.ChannelSender{}, false
	}
	return wire.ChannelSender{Channel: Provider, Identity: team + "/" + user}, true
}
