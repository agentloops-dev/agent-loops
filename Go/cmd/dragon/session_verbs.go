package main

// The sessions verbs that act on one session by id or title (#6693): get, send, stop,
// archive, rename, branch, log and delete. Each is one wire call after the lookup, with the
// pairing and the machine lock that every command has. Data goes to stdout; what was done
// goes to stderr. delete asks for --yes and, without it, changes nothing.

import (
	"context"
	"encoding/json"
	"fmt"
	"io"
	"strings"
	"time"

	"github.com/agentloops-dev/agent-loops/Go/wire"
	"github.com/spf13/cobra"
)

// logPage is the entries sessions log reads: one agents/transcript call (Stage 3).
const logPage = 50

func init() {
	register(func(a *app, root *cobra.Command) {
		var sessions *cobra.Command
		for _, c := range root.Commands() {
			if c.Name() == "sessions" {
				sessions = c
			}
		}
		if sessions == nil {
			return
		}
		one := func(use, short string, n int, run func(c caller, p *place, args []string) error) *cobra.Command {
			return &cobra.Command{
				Use: use, Short: short, Args: cobra.ExactArgs(n),
				RunE: func(_ *cobra.Command, args []string) error {
					s, p, err := connect(a.ctx, &a.o)
					if err != nil {
						return err
					}
					defer s.Close()
					return run(s, &p, args)
				},
			}
		}
		sessions.AddCommand(
			one("get <id>", "one session's record", 1, func(c caller, p *place, args []string) error {
				return sessionGet(a.ctx, a.out, c, p, args[0], a.o.json)
			}),
			one("send <id> <text>", "send a prompt to a session; it waits in line while a turn runs", 2, func(c caller, p *place, args []string) error {
				return sessionSend(a.ctx, a.err, c, p, args[0], args[1])
			}),
			one("stop <id>", "stop the turn that is running", 1, func(c caller, p *place, args []string) error {
				return sessionAct(a.ctx, a.err, c, p, args[0], "agents/stop", "Stopped")
			}),
			one("archive <id>", "archive a session; it can be read still", 1, func(c caller, p *place, args []string) error {
				return sessionAct(a.ctx, a.err, c, p, args[0], "agents/archive", "Archived")
			}),
			one("rename <id> <title>", "give a session a new title", 2, func(c caller, p *place, args []string) error {
				return sessionRename(a.ctx, a.err, c, p, args[0], args[1])
			}),
		)
		var entry string
		branch := one("branch <id>", "start a new session from just before a message (the last one of yours, or --entry)", 1, func(c caller, p *place, args []string) error {
			return sessionBranch(a.ctx, a.out, a.err, c, p, args[0], entry)
		})
		branch.Flags().StringVar(&entry, "entry", "", "the transcript entry to branch from")
		sessions.AddCommand(branch)
		sessions.AddCommand(one("log <id>", "the last 50 entries of a session's transcript", 1, func(c caller, p *place, args []string) error {
			return sessionLog(a.ctx, a.out, c, p, args[0], a.o.json)
		}))
		var yes bool
		del := one("delete <id> --yes", "delete a session and its transcript for good", 1, func(c caller, p *place, args []string) error {
			return sessionDelete(a.ctx, a.err, c, p, args[0], yes)
		})
		del.Flags().BoolVar(&yes, "yes", false, "confirm: a deleted session cannot come back")
		sessions.AddCommand(del)
	})
}

func sessHost(p *place) string { return string(p.machine.ID) }

// sessionCall is one mutating call; an error says that nothing changed.
func sessionCall(ctx context.Context, c caller, p *place, method string, params any, what string) error {
	if _, err := c.Call(ctx, sessHost(p), method, params); err != nil {
		return &exit{code: exitError, msg: fmt.Sprintf("Cannot %s: %s.\nNothing changed.", what, reason(err)) + debugLine(err)}
	}
	return nil
}

func sessionGet(ctx context.Context, out io.Writer, c caller, p *place, want string, asJSON bool) error {
	ag, err := findSession(ctx, c, p, want)
	if err != nil {
		return err
	}
	if asJSON {
		return json.NewEncoder(out).Encode(ag)
	}
	_, err = fmt.Fprintf(out, "ID: %s\nTitle: %s\nState: %s\nRuntime: %s\nUpdated: %s\n",
		ag.ID, titleOf(ag), listStateWord(ag.State), runtimeOf(ag), ago(time.Now(), ag.LastActivityAt.Time()))
	return err
}

func sessionSend(ctx context.Context, errOut io.Writer, c caller, p *place, want, text string) error {
	if strings.TrimSpace(text) == "" {
		return &exit{code: exitError, msg: "Nothing to send: the text is empty.\nNothing changed."}
	}
	ag, err := findSession(ctx, c, p, want)
	if err != nil {
		return err
	}
	if err := sessionCall(ctx, c, p, "agents/prompt", wire.PromptRequest{AgentID: ag.ID, Text: text, From: wire.PromptOriginPerson}, "send to "+titleOf(ag)); err != nil {
		return err
	}
	fmt.Fprintf(errOut, "Sent to %s.\n", titleOf(ag))
	return nil
}

func sessionAct(ctx context.Context, errOut io.Writer, c caller, p *place, want, method, done string) error {
	ag, err := findSession(ctx, c, p, want)
	if err != nil {
		return err
	}
	var params any = wire.AgentRequest{AgentID: ag.ID}
	if method == "agents/stop" {
		params = wire.AgentStopRequest{AgentID: ag.ID}
	}
	if err := sessionCall(ctx, c, p, method, params, strings.ToLower(done[:len(done)-2])+" "+titleOf(ag)); err != nil {
		return err
	}
	fmt.Fprintf(errOut, "%s %s.\n", done, titleOf(ag))
	return nil
}

func sessionRename(ctx context.Context, errOut io.Writer, c caller, p *place, want, title string) error {
	title = strings.TrimSpace(title)
	if title == "" {
		return &exit{code: exitError, msg: "The title is empty.\nNothing changed."}
	}
	ag, err := findSession(ctx, c, p, want)
	if err != nil {
		return err
	}
	if err := sessionCall(ctx, c, p, "agents/rename", wire.RenameRequest{AgentID: ag.ID, Title: title}, "rename "+titleOf(ag)); err != nil {
		return err
	}
	fmt.Fprintf(errOut, "Renamed to %s.\n", title)
	return nil
}

// sessionDelete asks for --yes: without it, no call is made.
func sessionDelete(ctx context.Context, errOut io.Writer, c caller, p *place, want string, yes bool) error {
	ag, err := findSession(ctx, c, p, want)
	if err != nil {
		return err
	}
	if !yes {
		return &exit{code: exitError, msg: fmt.Sprintf("Deleting %s cannot be undone: run it again with --yes.\nNothing changed.", titleOf(ag))}
	}
	if err := sessionCall(ctx, c, p, "agents/delete", wire.AgentRequest{AgentID: ag.ID}, "delete "+titleOf(ag)); err != nil {
		return err
	}
	fmt.Fprintf(errOut, "Deleted %s.\n", titleOf(ag))
	return nil
}

func logRead(ctx context.Context, c caller, p *place, id wire.UUID) (wire.TranscriptPage, error) {
	r, err := c.Call(ctx, sessHost(p), "agents/transcript", wire.TranscriptRequest{AgentID: id, Limit: logPage})
	if err != nil {
		return wire.TranscriptPage{}, unreachable(p.machineName(), err)
	}
	var page wire.TranscriptPage
	if err := json.Unmarshal(r, &page); err != nil {
		return page, err
	}
	return page, nil
}

func sessionLog(ctx context.Context, out io.Writer, c caller, p *place, want string, asJSON bool) error {
	ag, err := findSession(ctx, c, p, want)
	if err != nil {
		return err
	}
	page, err := logRead(ctx, c, p, ag.ID)
	if err != nil {
		return err
	}
	if asJSON {
		return json.NewEncoder(out).Encode(page.Entries)
	}
	tr := newTranscript(styleOf(out))
	for i := range page.Entries {
		for _, l := range tr.entry(&page.Entries[i]) {
			fmt.Fprintln(out, l)
		}
	}
	return nil
}

func sessionBranch(ctx context.Context, out, errOut io.Writer, c caller, p *place, want, entry string) error {
	ag, err := findSession(ctx, c, p, want)
	if err != nil {
		return err
	}
	id := wire.UUID(entry)
	if entry == "" {
		page, err := logRead(ctx, c, p, ag.ID)
		if err != nil {
			return err
		}
		for i := len(page.Entries) - 1; i >= 0; i-- {
			if page.Entries[i].Kind.UserMessage != nil {
				id = page.Entries[i].ID
				break
			}
		}
		if id == "" {
			return &exit{code: exitError, msg: "No message of yours in the last 50 entries: name one with --entry.\nNothing changed."}
		}
	}
	r, err := c.Call(ctx, sessHost(p), "agents/branchFrom", wire.BranchFromRequest{AgentID: ag.ID, EntryID: id})
	if err != nil {
		return &exit{code: exitError, msg: fmt.Sprintf("Cannot branch %s: %s.\nNothing changed.", titleOf(ag), reason(err)) + debugLine(err)}
	}
	var nid wire.UUID
	if err := json.Unmarshal(r, &nid); err != nil {
		return err
	}
	fmt.Fprintf(errOut, "Branched %s.\n", titleOf(ag))
	fmt.Fprintln(out, nid)
	return nil
}
