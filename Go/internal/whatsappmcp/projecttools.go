package whatsappmcp

import (
	"context"
	"encoding/json"
	"errors"
	"slices"
	"strings"

	"github.com/modelcontextprotocol/go-sdk/mcp"

	"github.com/agentloops-dev/agent-loops/Go/internal/mcpevents"
	"github.com/agentloops-dev/agent-loops/Go/wire"
)

const (
	ProjectReadMessages = "whatsapp/read_messages"
	ProjectSendMessage  = "whatsapp/send_message"
	ProjectReplyMessage = "whatsapp/reply_message"
	ProjectSendTemplate = "whatsapp/send_template"
)

func ParseProjectEndpoint(endpoint string) (business, number string, ok bool) {
	business, number, ok = strings.Cut(endpoint, "/")
	return business, number, ok && ValidPlatformNumber(business) && ValidPlatformNumber(number)
}

// ProjectToolScope extracts the conversation and any approved template name from the tool input.
func ProjectToolScope(tool string, arguments json.RawMessage) (operation wire.ConnectorActionOperation, person string, item *string, err error) {
	switch tool {
	case "read_messages":
		var in readArgs
		if json.Unmarshal(arguments, &in) != nil {
			return operation, "", nil, errors.New("give a WhatsApp conversation to read")
		}
		person, _, err = projectReadScope(&in)
		return wire.ConnectorActionOperation{Name: ProjectReadMessages}, person, nil, err
	case "send_message":
		var in sendArgs
		if json.Unmarshal(arguments, &in) != nil {
			return operation, "", nil, errors.New("give a WhatsApp message to send")
		}
		person, quoted, err := checkTo(in.To, in.ReplyTo)
		name := ProjectSendMessage
		if quoted != "" {
			name = ProjectReplyMessage
		}
		return wire.ConnectorActionOperation{Name: name, Writes: true}, person, nil, err
	case "send_template":
		var in templateArgs
		if json.Unmarshal(arguments, &in) != nil || !templateRule.MatchString(strings.TrimSpace(in.Template)) {
			return operation, "", nil, errors.New("give a valid WhatsApp template name and recipient")
		}
		person, _, err := checkTo(in.To, "")
		return wire.ConnectorActionOperation{Name: ProjectSendTemplate, Writes: true}, person, new(strings.TrimSpace(in.Template)), err
	default:
		return operation, "", nil, errors.New("this tool is unavailable for project WhatsApp")
	}
}

func projectReadScope(in *readArgs) (person, thread string, err error) {
	person, thread, err = readFilter(*in)
	if err == nil && person == "" {
		err = errors.New("give the WhatsApp conversation approved for this call")
	}
	return person, thread, err
}

func ValidProjectAction(person string, operation *wire.ConnectorActionOperation, item *string, grant bool) bool {
	if !numberRule.MatchString(person) {
		return false
	}
	switch operation.Name {
	case ProjectReadMessages:
		return !operation.Writes && item == nil
	case ProjectSendMessage, ProjectReplyMessage:
		return operation.Writes && item == nil
	case ProjectSendTemplate:
		return operation.Writes && (item == nil && grant || item != nil && templateRule.MatchString(*item))
	default:
		return false
	}
}

// NewProjectServer exposes the conversation-scoped tools without webhook or list access.
func NewProjectServer(version string, meta *Meta, inbox *Inbox, business string) *mcp.Server {
	server := mcp.NewServer(&mcp.Implementation{Name: "whatsapp-mcp", Title: "WhatsApp", Version: version}, nil)
	mcpevents.AddProviderTool(server, &mcp.Tool{Name: "read_messages", Description: "Read one authorised conversation.",
		Annotations: &mcp.ToolAnnotations{ReadOnlyHint: true}},
		func(_ context.Context, in readArgs) (*mcp.CallToolResult, error) {
			if _, _, err := projectReadScope(&in); err != nil {
				return nil, err
			}
			return readMessages(inbox, in)
		})
	mcpevents.AddProviderTool(server, &mcp.Tool{Name: "send_message", Description: "Send a text or quote a message in an authorised conversation."},
		func(ctx context.Context, in sendArgs) (*mcp.CallToolResult, error) {
			return sendProjectMessage(ctx, meta, inbox, business, in)
		})
	mcpevents.AddProviderTool(server, &mcp.Tool{Name: "send_template", Description: "Send an approved WhatsApp template to an authorised conversation."},
		func(ctx context.Context, in templateArgs) (*mcp.CallToolResult, error) {
			if err := meta.VerifyBusinessNumber(ctx, business); err != nil {
				return nil, err
			}
			return sendTemplate(ctx, meta, inbox, in)
		})
	return server
}

func sendProjectMessage(ctx context.Context, meta *Meta, inbox *Inbox, business string, in sendArgs) (*mcp.CallToolResult, error) {
	person, quote, err := checkTo(in.To, in.ReplyTo)
	if err != nil {
		return nil, err
	}
	if quote != "" {
		_, messages, err := inbox.stored()
		if err != nil {
			return nil, err
		}
		if !slices.ContainsFunc(messages, func(message Stored) bool { return message.ID == quote && message.Person == person }) {
			return nil, errors.New("the quoted message is outside the approved conversation or unavailable")
		}
	}
	if err := meta.VerifyBusinessNumber(ctx, business); err != nil {
		return nil, err
	}
	return sendMessage(ctx, meta, inbox, in)
}
