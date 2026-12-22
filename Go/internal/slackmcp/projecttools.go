package slackmcp

import (
	"cmp"
	"context"
	"encoding/json"
	"errors"
	"regexp"
	"strings"

	"github.com/modelcontextprotocol/go-sdk/mcp"

	"github.com/agentloops-dev/agent-loops/Go/internal/mcpevents"
	"github.com/agentloops-dev/agent-loops/Go/wire"
)

const (
	ProjectReadMessages = "slack/read_messages"
	ProjectSendMessage  = "slack/send_message"
	ProjectReplyMessage = "slack/reply_message"
)

var projectMention = regexp.MustCompile(`(?i)<(@|!subteam\^|!channel\b|!here\b|!everyone\b)`)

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
	default:
		return wire.ConnectorActionOperation{}, nil, errors.New("this tool is unavailable for project Slack")
	}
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
	case ProjectSendMessage:
		return operation.Writes && thread == nil
	case ProjectReplyMessage:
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
}
