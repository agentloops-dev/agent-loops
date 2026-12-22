package agentsd

import (
	"context"
	"encoding/json"

	"github.com/agentloops-dev/agent-loops/Go/internal/agentsd/store"
	"github.com/agentloops-dev/agent-loops/Go/internal/googlechatmcp"
	"github.com/agentloops-dev/agent-loops/Go/internal/mcpevents"
	"github.com/agentloops-dev/agent-loops/Go/wire"
)

func (d *Daemon) postProjectChatQuestion(ctx context.Context, token string, server *hostedServer, tool *projectToolCall, params json.RawMessage) (json.RawMessage, *Error) {
	connector := server.project
	if !d.controlHas(wire.CapProjectsChatQuestions1) || connector.topic.Organisation() == "" {
		return nil, &Error{Code: CodeNotPermitted, Message: "The project cannot receive Google Chat answers on this connection."}
	}
	id, caller, _, err := d.projectToolCaller(token, connector)
	if err != nil {
		return nil, &Error{Code: CodeNotPermitted, Message: err.Error()}
	}
	thread, options, err := googlechatmcp.ProjectQuestionCall(connector.space, tool.Arguments)
	if err != nil {
		return nil, &Error{Code: CodeInvalidParams, Message: err.Error()}
	}
	question := googlechatmcp.ProjectQuestionPrefix + string(store.NewUUID())
	post := wire.ProjectChatQuestionPost{
		Scope:   wire.ProjectDeliveryScope{OrganisationId: connector.topic.Organisation(), ProjectId: connector.project},
		TopicId: connector.topic, Connector: connector.name, Revision: connector.revision,
		Question: wire.ProjectChatQuestionWait{ID: question, Session: id}, Caller: caller,
		Space: connector.space, Thread: thread, Options: options,
	}
	if _, err := projectPollAsk[wire.Empty](ctx, d, wire.CallProjectsChatQuestion.Name, &post); err != nil {
		return nil, &Error{Code: CodeNotPermitted, Message: err.Error()}
	}
	if _, current, _, err := d.projectToolCaller(token, connector); err != nil || current.ID != caller.ID ||
		current.Kind != caller.Kind || deref(current.Run) != deref(caller.Run) {
		return nil, &Error{Code: CodeNotPermitted, Message: "The session's connector approval changed before posting."}
	}
	var args, request map[string]json.RawMessage
	if json.Unmarshal(tool.Arguments, &args) != nil || args == nil || json.Unmarshal(params, &request) != nil || request == nil {
		return nil, &Error{Code: CodeInvalidParams, Message: "Give a project Google Chat question."}
	}
	args["id"] = mustRaw(question)
	request["arguments"] = mustRaw(args)
	result, problem := d.hostedSend(server, "tools/call", mustRaw(request), hostedCallTimeout)
	if problem != nil {
		return nil, problem
	}
	return d.confirmProjectChatQuestion(ctx, &post, result)
}

func (d *Daemon) confirmProjectChatQuestion(ctx context.Context, post *wire.ProjectChatQuestionPost, result json.RawMessage) (json.RawMessage, *Error) {
	var response struct {
		IsError bool `json:"isError"`
		Data    struct {
			Question string `json:"question"`
			Thread   string `json:"thread"`
			Message  string `json:"message"`
		} `json:"structuredContent"`
	}
	if json.Unmarshal(result, &response) != nil {
		return nil, hostedFailure("Google Chat did not confirm the question.")
	}
	if response.IsError {
		return result, nil
	}
	if response.Data.Question != post.Question.ID ||
		!googlechatmcp.ValidProjectQuestion(post.Question.ID, post.Space, &response.Data.Thread, &response.Data.Message, post.Options) {
		return nil, hostedFailure("Google Chat did not confirm the question's message and thread.")
	}
	post.Message, post.Thread = &response.Data.Message, &response.Data.Thread
	if _, err := projectPollAsk[wire.Empty](ctx, d, wire.CallProjectsChatQuestion.Name, post); err != nil {
		return nil, hostedFailure("Google Chat posted the question, but registration of its answer failed.")
	}
	return mustRaw(mcpevents.StructuredToolResult(map[string]any{
		"question": post.Question.ID, "topic": string(post.TopicId), "event": googlechatmcp.AnswerEvent,
		"thread": response.Data.Thread, "message": response.Data.Message,
	})), nil
}
