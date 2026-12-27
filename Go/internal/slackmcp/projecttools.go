package slackmcp

import (
	"cmp"
	"context"
	"encoding/json"
	"errors"
	"regexp"
	"strconv"
	"strings"

	"github.com/modelcontextprotocol/go-sdk/mcp"

	"github.com/agentloops-dev/agent-loops/Go/internal/mcpevents"
	"github.com/agentloops-dev/agent-loops/Go/wire"
)

const (
	ProjectReadMessages = "slack/read_messages"
	ProjectSendMessage  = "slack/send_message"
	ProjectReplyMessage = "slack/reply_message"
	ProjectAskQuestion  = "slack/ask_question"
	ProjectAskThread    = "slack/ask_in_thread"
)

var projectMention = regexp.MustCompile(`(?i)<(@|!subteam\^|!channel\b|!here\b|!everyone\b)`)

type projectSlackAskArgs struct {
	Channel string   `json:"channel" jsonschema:"The configured project channel"`
	Text    string   `json:"text" jsonschema:"The question"`
	Options []string `json:"options" jsonschema:"Two to ten options"`
	Thread  string   `json:"thread,omitempty" jsonschema:"The message timestamp of a thread in the project channel"`
	ID      string   `json:"id,omitempty" jsonschema:"Leave empty. The project assigns the ID"`
	Project string   `json:"project,omitempty" jsonschema:"Leave empty. The project fills this field"`
}

// ProjectToolScope derives the destination and mode from the arguments used by the Slack tool.
func ProjectToolScope(channel, tool string, arguments json.RawMessage) (wire.ConnectorActionOperation, *string, error) {
	switch tool {
	case "read_messages":
		var in readArgs
		if json.Unmarshal(arguments, &in) != nil {
			return wire.ConnectorActionOperation{}, nil, errors.New("give a Slack conversation to read")
		}
		thread, err := projectSlackThread(channel, projectSlackConversation(&in), in.Thread)
		return wire.ConnectorActionOperation{Name: ProjectReadMessages}, thread, err
	case "send_message":
		var in sendArgs
		if json.Unmarshal(arguments, &in) != nil {
			return wire.ConnectorActionOperation{}, nil, errors.New("give a Slack message to send")
		}
		return projectSlackSendScope(channel, &in)
	case "ask_question":
		thread, _, err := ProjectQuestionCall(channel, arguments)
		if thread != nil {
			return wire.ConnectorActionOperation{Name: ProjectAskThread, Writes: true}, thread, err
		}
		return wire.ConnectorActionOperation{Name: ProjectAskQuestion, Writes: true}, nil, err
	default:
		return wire.ConnectorActionOperation{}, nil, errors.New("this tool is unavailable for project Slack")
	}
}

func ProjectQuestionCall(channel string, arguments json.RawMessage) (*string, []string, error) {
	var in projectSlackAskArgs
	if json.Unmarshal(arguments, &in) != nil || in.ID != "" || in.Project != "" {
		return nil, nil, errors.New("give a Slack question and leave its ID and project empty")
	}
	thread, err := checkProjectSlackQuestion(channel, &in)
	if err != nil {
		return nil, nil, err
	}
	options := make([]string, len(in.Options))
	for i := range options {
		options[i] = strconv.Itoa(i)
	}
	return thread, options, nil
}

func checkProjectSlackQuestion(channel string, in *projectSlackAskArgs) (*string, error) {
	_, thread, err := projectSlackSendScope(channel, &sendArgs{Channel: in.Channel, Text: in.Text, Thread: in.Thread})
	if err != nil {
		return nil, err
	}
	if _, err := checkText(in.Channel, in.Text); err != nil {
		return nil, err
	}
	_, err = answerButtons(in.Options)
	return thread, err
}

func ValidProjectQuestion(question, channel string, thread, message *string, options []string) bool {
	if !wire.ValidProjectChatQuestionID(question) || !platformChannel.MatchString(channel) ||
		thread != nil && !platformTimestamp.MatchString(*thread) ||
		message != nil && (thread == nil || !platformTimestamp.MatchString(*message)) ||
		len(options) < 2 || len(options) > maxOptions {
		return false
	}
	for i, id := range options {
		if strconv.Itoa(i) != id {
			return false
		}
	}
	return true
}

func projectSlackConversation(in *readArgs) string {
	return cmp.Or(strings.TrimSpace(in.Conversation), strings.TrimSpace(in.Channel))
}

// ValidProjectAction checks the mode and any thread named in a grant or call.
func ValidProjectAction(operation *wire.ConnectorActionOperation, thread *string, grant bool) bool {
	if thread != nil && !platformTimestamp.MatchString(*thread) {
		return false
	}
	switch operation.Name {
	case ProjectReadMessages:
		return !operation.Writes
	case ProjectSendMessage, ProjectAskQuestion:
		return operation.Writes && thread == nil
	case ProjectReplyMessage, ProjectAskThread:
		return operation.Writes && (thread != nil || grant)
	default:
		return false
	}
}

func projectSlackSendScope(channel string, in *sendArgs) (wire.ConnectorActionOperation, *string, error) {
	if projectMention.MatchString(in.Text) {
		return wire.ConnectorActionOperation{}, nil, errors.New("project Slack messages cannot include mentions")
	}
	thread, err := projectSlackThread(channel, in.Channel, in.Thread)
	if thread != nil {
		return wire.ConnectorActionOperation{Name: ProjectReplyMessage, Writes: true}, thread, err
	}
	return wire.ConnectorActionOperation{Name: ProjectSendMessage, Writes: true}, nil, err
}

func projectSlackThread(expected, channel, thread string) (*string, error) {
	if !platformChannel.MatchString(expected) || strings.TrimSpace(channel) != expected {
		return nil, errors.New("give the project's Slack channel")
	}
	thread = strings.TrimSpace(thread)
	if thread == "" {
		return nil, nil
	}
	if !platformTimestamp.MatchString(thread) {
		return nil, errors.New("give the Slack thread's message timestamp")
	}
	return &thread, nil
}

// AddProjectTools registers only tools that stay in the verified project channel.
func AddProjectTools(server *mcp.Server, workspace *Workspace, channel string) {
	mcpevents.AddProviderTool(server, &mcp.Tool{Name: "read_messages", Description: "Read messages in the project channel.",
		Annotations: &mcp.ToolAnnotations{ReadOnlyHint: true}},
		func(ctx context.Context, in readArgs) (*mcp.CallToolResult, error) {
			if _, err := projectSlackThread(channel, projectSlackConversation(&in), in.Thread); err != nil {
				return nil, err
			}
			if err := workspace.verifyProjectChannel(ctx); err != nil {
				return nil, err
			}
			return workspace.readMessages(ctx, in)
		})
	mcpevents.AddProviderTool(server, &mcp.Tool{Name: "send_message", Description: "Send a message in the project channel or reply in a thread."},
		func(ctx context.Context, in sendArgs) (*mcp.CallToolResult, error) {
			if _, _, err := projectSlackSendScope(channel, &in); err != nil {
				return nil, err
			}
			if err := workspace.verifyProjectChannel(ctx); err != nil {
				return nil, err
			}
			return workspace.sendMessage(ctx, in)
		})
	mcpevents.AddProviderTool(server, &mcp.Tool{Name: "ask_question", Description: "Ask a question in the project channel. Leave id and project empty. Wait in this session for the returned question and topic."},
		func(ctx context.Context, in projectSlackAskArgs) (*mcp.CallToolResult, error) {
			if !wire.ValidProjectChatQuestionID(in.ID) || !wire.ValidProjectID(in.Project) {
				return nil, errors.New("give a registered project Slack question")
			}
			if _, err := checkProjectSlackQuestion(channel, &in); err != nil {
				return nil, err
			}
			if err := workspace.verifyProjectChannel(ctx); err != nil {
				return nil, err
			}
			ask := askArgs{Channel: in.Channel, Text: in.Text, Options: in.Options, Thread: in.Thread}
			return workspace.askWithID(ctx, &ask, in.ID, in.ID+"|"+in.Project)
		})
}

// ReadProjectMessages is the project read_messages answered from the workspace's own bot token: the
// MCP tool result as JSON. The project leader runs it for a read that any machine of the project
// asked for (#10631); the token never leaves the leader.
func ReadProjectMessages(ctx context.Context, workspace *Workspace, arguments json.RawMessage) (json.RawMessage, error) {
	var in readArgs
	if json.Unmarshal(arguments, &in) != nil {
		return nil, errors.New("give a Slack conversation to read")
	}
	if workspace.Project == nil {
		return nil, ErrNotConnected
	}
	if _, err := projectSlackThread(workspace.Project.Channel, projectSlackConversation(&in), in.Thread); err != nil {
		return nil, err
	}
	if err := workspace.verifyProjectChannel(ctx); err != nil {
		return nil, err
	}
	result, err := workspace.readMessages(ctx, in)
	if err != nil {
		return nil, err
	}
	return json.Marshal(result)
}
