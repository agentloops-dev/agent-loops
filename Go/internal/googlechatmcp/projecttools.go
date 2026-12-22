package googlechatmcp

import (
	"context"
	"encoding/json"
	"errors"
	"strings"

	"github.com/modelcontextprotocol/go-sdk/mcp"

	"github.com/agentloops-dev/agent-loops/Go/internal/mcpevents"
	"github.com/agentloops-dev/agent-loops/Go/wire"
)

const (
	ProjectReadMessage  = "googlechat/read_message"
	ProjectSendMessage  = "googlechat/send_message"
	ProjectReplyMessage = "googlechat/reply_message"
	ProjectAskQuestion  = "googlechat/ask_question"
	ProjectAskThread    = "googlechat/ask_in_thread"
)

func addProjectChatTools(server *mcp.Server, e *Events) {
	space := e.project.space
	mcpevents.AddProviderTool(server, &mcp.Tool{Name: "read_message", Description: "Read a message in the configured project space.",
		Annotations: &mcp.ToolAnnotations{ReadOnlyHint: true}}, readProjectMessage(e.Inbox.Google, space))
	mcpevents.AddProviderTool(server, &mcp.Tool{Name: "ask_question", Description: "Ask a question in the project space. Leave id empty. Use the returned question and topic to wait for its answer in this session."},
		askQuestion(e))
	send := sendMessage(e)
	mcpevents.AddProviderTool(server, &mcp.Tool{Name: "send_message", Description: "Post to the configured project space. Supply a thread to reply."},
		func(ctx context.Context, in sendArgs) (*mcp.CallToolResult, error) {
			if _, err := projectChatThread(space, &in); err != nil {
				return nil, err
			}
			return send(ctx, in)
		})
}

// ProjectToolScope derives the operation and thread from the exact arguments that the connector will execute.
func ProjectToolScope(space, tool string, arguments json.RawMessage) (wire.ConnectorActionOperation, *string, error) {
	switch tool {
	case "read_message":
		var in projectMessageRead
		if json.Unmarshal(arguments, &in) != nil || !validProjectChatMessage(space, in.Message) {
			return wire.ConnectorActionOperation{}, nil, errors.New("give a message in the configured project space")
		}
		return wire.ConnectorActionOperation{Name: ProjectReadMessage}, nil, nil
	case "send_message":
		var in sendArgs
		if json.Unmarshal(arguments, &in) != nil {
			return wire.ConnectorActionOperation{}, nil, errors.New("give a project Google Chat message")
		}
		thread, err := projectChatThread(space, &in)
		if thread != "" {
			return wire.ConnectorActionOperation{Name: ProjectReplyMessage, Writes: true}, &thread, err
		}
		return wire.ConnectorActionOperation{Name: ProjectSendMessage, Writes: true}, nil, err
	case "ask_question":
		thread, _, err := ProjectQuestionCall(space, arguments)
		if thread != nil {
			return wire.ConnectorActionOperation{Name: ProjectAskThread, Writes: true}, thread, err
		}
		return wire.ConnectorActionOperation{Name: ProjectAskQuestion, Writes: true}, nil, err
	default:
		return wire.ConnectorActionOperation{}, nil, errors.New("this tool is unavailable for project Google Chat")
	}
}

func ProjectQuestionCall(space string, arguments json.RawMessage) (*string, []string, error) {
	var in askArgs
	if json.Unmarshal(arguments, &in) != nil || in.ID != "" {
		return nil, nil, errors.New("give a project Google Chat question and leave its ID empty")
	}
	found, thread, err := checkPlace(in.Space, in.Thread)
	if err != nil || found != space {
		return nil, nil, errors.New("give the configured project space and a thread in that space")
	}
	if _, err := checkText("question", in.Question); err != nil {
		return nil, nil, err
	}
	options, err := checkOptions(in.Options)
	if err != nil {
		return nil, nil, err
	}
	ids := make([]string, len(options))
	for i := range options {
		ids[i] = options[i].ID
	}
	if thread == "" {
		return nil, ids, nil
	}
	return &thread, ids, nil
}

func projectChatThread(projectSpace string, in *sendArgs) (string, error) {
	space, thread, err := checkPlace(in.Space, in.Thread)
	if err != nil || space != projectSpace {
		return "", errors.New("give the configured project space and a thread in that space")
	}
	return thread, nil
}

func validProjectChatMessage(space, message string) bool {
	id, ok := strings.CutPrefix(message, space+"/messages/")
	return ok && spaceRule.MatchString(space) && projectChatID.MatchString(id)
}

// ValidProjectAction checks the action mode and any thread named in a grant or call.
func ValidProjectAction(space string, operation *wire.ConnectorActionOperation, thread *string, grant bool) bool {
	if !spaceRule.MatchString(space) {
		return false
	}
	switch operation.Name {
	case ProjectReadMessage:
		return !operation.Writes && thread == nil
	case ProjectSendMessage, ProjectAskQuestion:
		return operation.Writes && thread == nil
	case ProjectReplyMessage, ProjectAskThread:
		return operation.Writes && (thread == nil && grant || thread != nil && threadRule.MatchString(*thread) && strings.HasPrefix(*thread, space+"/"))
	default:
		return false
	}
}
