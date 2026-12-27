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
	ProjectAskQuestion  = "whatsapp/ask_question"
	ProjectAskReply     = "whatsapp/ask_reply"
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
	case "ask_question":
		person, quote, _, err := ProjectQuestionCall(arguments)
		name := ProjectAskQuestion
		if quote != nil {
			name = ProjectAskReply
		}
		return wire.ConnectorActionOperation{Name: name, Writes: true}, person, quote, err
	default:
		return operation, "", nil, errors.New("this tool is unavailable for project WhatsApp")
	}
}

func ProjectQuestionCall(arguments json.RawMessage) (string, *string, []string, error) {
	var in askArgs
	if json.Unmarshal(arguments, &in) != nil || in.ID != "" {
		return "", nil, nil, errors.New("give a WhatsApp question and leave its ID empty")
	}
	person, quote, err := checkTo(in.To, in.ReplyTo)
	if err != nil {
		return "", nil, nil, err
	}
	if _, err := checkText("question", in.Question, maxQuestion); err != nil {
		return "", nil, nil, err
	}
	options, err := checkOptions(in.Options)
	if err != nil {
		return "", nil, nil, err
	}
	ids := make([]string, len(options))
	for i := range options {
		ids[i] = options[i].ID
	}
	if quote == "" {
		return person, nil, ids, nil
	}
	return person, &quote, ids, nil
}

func ValidProjectQuestion(question, person string, quote, message *string, options []string) bool {
	if !wire.ValidProjectChatQuestionID(question) || !numberRule.MatchString(person) ||
		quote != nil && !platformMessageID.MatchString(*quote) || message != nil && !platformMessageID.MatchString(*message) ||
		len(options) < 2 || len(options) > maxOptions {
		return false
	}
	seen := map[string]bool{}
	for _, option := range options {
		if !idRule.MatchString(option) || seen[option] {
			return false
		}
		seen[option] = true
	}
	return true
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
	case ProjectSendMessage, ProjectReplyMessage, ProjectAskQuestion:
		return operation.Writes && item == nil
	case ProjectAskReply:
		return operation.Writes && (item == nil && grant || item != nil && platformMessageID.MatchString(*item))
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
	mcpevents.AddProviderTool(server, &mcp.Tool{Name: "ask_question", Description: "Ask a question in an authorised conversation. Leave id empty. Wait in this session for the returned question and topic."},
		func(ctx context.Context, in askArgs) (*mcp.CallToolResult, error) {
			if !wire.ValidProjectChatQuestionID(in.ID) {
				return nil, errors.New("give a registered project WhatsApp question")
			}
			if err := verifyProjectMessage(ctx, meta, inbox, business, in.To, in.ReplyTo); err != nil {
				return nil, err
			}
			return askQuestion(ctx, meta, inbox, &in)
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
	if err := verifyProjectMessage(ctx, meta, inbox, business, in.To, in.ReplyTo); err != nil {
		return nil, err
	}
	return sendMessage(ctx, meta, inbox, in)
}

func verifyProjectMessage(ctx context.Context, meta *Meta, inbox *Inbox, business, to, replyTo string) error {
	person, quote, err := checkTo(to, replyTo)
	if err != nil {
		return err
	}
	if quote != "" {
		_, messages, err := inbox.stored()
		if err != nil {
			return err
		}
		if !slices.ContainsFunc(messages, func(message Stored) bool { return message.ID == quote && message.Person == person }) {
			return errors.New("the quoted message is outside the approved conversation or unavailable")
		}
	}
	return meta.VerifyBusinessNumber(ctx, business)
}

// ReadProjectMessages is the project read_messages answered from one history: the MCP tool result
// as JSON. The project leader runs it for a read that any machine of the project asked for (#10630).
func ReadProjectMessages(store *Store, number string, arguments json.RawMessage) (json.RawMessage, error) {
	var in readArgs
	if json.Unmarshal(arguments, &in) != nil {
		return nil, errors.New("give a WhatsApp conversation to read")
	}
	if _, _, err := projectReadScope(&in); err != nil {
		return nil, err
	}
	inbox := &Inbox{Store: store, Account: func() (Account, error) { return Account{PhoneNumberID: number}, nil }}
	result, err := readMessages(inbox, in)
	if err != nil {
		return nil, err
	}
	return json.Marshal(result)
}
