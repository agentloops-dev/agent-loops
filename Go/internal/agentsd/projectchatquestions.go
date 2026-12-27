package agentsd

import (
	"context"
	"encoding/json"

	"github.com/agentloops-dev/agent-loops/Go/internal/agentsd/store"
	"github.com/agentloops-dev/agent-loops/Go/internal/agentsettings"
	"github.com/agentloops-dev/agent-loops/Go/internal/googlechatmcp"
	"github.com/agentloops-dev/agent-loops/Go/internal/mcpevents"
	"github.com/agentloops-dev/agent-loops/Go/internal/slackmcp"
	"github.com/agentloops-dev/agent-loops/Go/internal/whatsappmcp"
	"github.com/agentloops-dev/agent-loops/Go/wire"
)

func (d *Daemon) postProjectChatQuestion(ctx context.Context, token string, server *hostedServer, tool *projectToolCall, params json.RawMessage,
	previous wire.ConnectorToolLevel) (json.RawMessage, *Error) {
	connector := server.project
	if !d.controlHas(wire.CapProjectsChatQuestions1) || connector.topic.Organisation() == "" {
		return nil, &Error{Code: CodeNotPermitted, Message: "The project cannot receive chat answers on this connection."}
	}
	id, caller, _, err := d.projectToolCaller(token, connector)
	if err != nil {
		return nil, &Error{Code: CodeNotPermitted, Message: err.Error()}
	}
	space, thread, options, err := projectChatQuestionCall(connector, tool.Arguments)
	if err != nil {
		return nil, &Error{Code: CodeInvalidParams, Message: err.Error()}
	}
	question := wire.ProjectChatQuestionPrefix + string(store.NewUUID())
	post := wire.ProjectChatQuestionPost{
		Scope:   wire.ProjectDeliveryScope{OrganisationId: connector.topic.Organisation(), ProjectId: connector.project},
		TopicId: connector.topic, Connector: connector.name, Provider: connector.kind, Revision: connector.revision,
		Question: wire.ProjectChatQuestionWait{ID: question, Session: id}, Caller: caller,
		Space: space, Thread: thread, Options: options,
	}
	if _, err := projectPollAsk[wire.Empty](ctx, d, wire.CallProjectsChatQuestion.Name, &post); err != nil {
		return nil, &Error{Code: CodeNotPermitted, Message: err.Error()}
	}
	var args, request map[string]json.RawMessage
	if json.Unmarshal(tool.Arguments, &args) != nil || args == nil || json.Unmarshal(params, &request) != nil || request == nil {
		return nil, &Error{Code: CodeInvalidParams, Message: "Give a project chat question."}
	}
	args["id"] = mustRaw(question)
	if connector.kind == slackmcp.Provider {
		args["project"] = mustRaw(connector.project)
	}
	request["arguments"] = mustRaw(args)
	if !d.projectChatQuestionStillAllowed(ctx, token, connector, tool, &caller, previous) {
		return nil, &Error{Code: CodeNotPermitted, Message: "The session's connector approval changed before posting."}
	}
	result, problem := d.hostedSend(server, "tools/call", mustRaw(request), hostedCallTimeout)
	if problem != nil {
		return nil, problem
	}
	return d.confirmProjectChatQuestion(ctx, &post, result)
}

func projectChatQuestionCall(connector *projectMCPUse, arguments json.RawMessage) (string, *string, []string, error) {
	if connector.kind == whatsappmcp.Provider {
		return whatsappmcp.ProjectQuestionCall(arguments)
	}
	if connector.kind == slackmcp.Provider {
		thread, options, err := slackmcp.ProjectQuestionCall(connector.space, arguments)
		return connector.space, thread, options, err
	}
	thread, options, err := googlechatmcp.ProjectQuestionCall(connector.space, arguments)
	return connector.space, thread, options, err
}

func (d *Daemon) projectChatQuestionStillAllowed(ctx context.Context, token string, connector *projectMCPUse,
	tool *projectToolCall, original *wire.ConnectorActionUse, previous wire.ConnectorToolLevel) bool {
	_, current, folder, err := d.projectToolCaller(token, connector)
	if err != nil || current.ID != original.ID || current.Kind != original.Kind || deref(current.Run) != deref(original.Run) {
		return false
	}
	check, err := projectToolScope(connector, tool)
	if err != nil {
		return false
	}
	current.Operation, current.Item = check.Action.Operation, check.Action.Item
	check.Action = current
	level, err := d.projectToolLevel(ctx, folder, tool.Name, &check)
	return err == nil && agentsettings.ConnectorToolLevelOrder(level) <= agentsettings.ConnectorToolLevelOrder(previous)
}

func (d *Daemon) confirmProjectChatQuestion(ctx context.Context, post *wire.ProjectChatQuestionPost, result json.RawMessage) (json.RawMessage, *Error) {
	var response struct {
		IsError bool `json:"isError"`
		Data    struct {
			Question     string `json:"question"`
			Thread       string `json:"thread"`
			Message      string `json:"message"`
			To           string `json:"to"`
			Channel      string `json:"channel"`
			SlackMessage string `json:"ts"`
			SlackThread  string `json:"threadTs"`
		} `json:"structuredContent"`
	}
	if json.Unmarshal(result, &response) != nil {
		return nil, hostedFailure("The chat provider did not confirm the question.")
	}
	if response.IsError {
		return result, nil
	}
	if response.Data.Question != post.Question.ID {
		return nil, hostedFailure("The provider returned a different chat question.")
	}
	switch post.Provider {
	case whatsappmcp.Provider:
		if response.Data.To != post.Space || !whatsappmcp.ValidProjectQuestion(post.Question.ID, post.Space, post.Thread, &response.Data.Message, post.Options) {
			return nil, hostedFailure("WhatsApp did not confirm the question's message and conversation.")
		}
	case slackmcp.Provider:
		if response.Data.SlackThread == "" {
			response.Data.SlackThread = response.Data.SlackMessage
		}
		if response.Data.Channel != post.Space ||
			!slackmcp.ValidProjectQuestion(post.Question.ID, post.Space, &response.Data.SlackThread, &response.Data.SlackMessage, post.Options) {
			return nil, hostedFailure("Slack did not confirm the question's message and channel.")
		}
		response.Data.Message, response.Data.Thread = response.Data.SlackMessage, response.Data.SlackThread
		post.Thread = &response.Data.Thread
	default:
		if !googlechatmcp.ValidProjectQuestion(post.Question.ID, post.Space, &response.Data.Thread, &response.Data.Message, post.Options) {
			return nil, hostedFailure("Google Chat did not confirm the question's message and thread.")
		}
		post.Thread = &response.Data.Thread
	}
	post.Message = &response.Data.Message
	if _, err := projectPollAsk[wire.Empty](ctx, d, wire.CallProjectsChatQuestion.Name, post); err != nil {
		return nil, hostedFailure("The provider posted the question, but registration of its answer failed.")
	}
	return mustRaw(mcpevents.StructuredToolResult(map[string]any{
		"question": post.Question.ID, "topic": string(post.TopicId), "event": googlechatmcp.AnswerEvent,
		"conversation": post.Space, "thread": response.Data.Thread, "message": response.Data.Message,
	})), nil
}
