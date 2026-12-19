// github-mcp: the `github` MCP server (#1232), on stdio. The official GitHub MCP server's
// tools (github/github-mcp-server, as a library) and the events the ci server had (#383):
// checks.failed, run.completed (#3444), pr.opened, pr.merged, pr.closed, pr.conflicted, pr.blocked, issue.opened,
// issue.labelled, issue.commented and issue.closed, polled; CodeRabbit's review.posted and
// review.comment, with tools that ask it to review, answer and resolve (#1344); and views (#1341): Pull
// requests, Issues and a pull request's page. As the person: its token is the host's GitHub
// connection (#1335, in the store connections.EnvName names), so there is no account of its
// own and no gh. The Agents daemon starts it
// from `.agents/mcp.json` by bare name; Agents Host and a Linux host carry it beside agentsd.
//
//	github-mcp                       serve on stdio
//	github-mcp --toolsets a,b        the official toolsets offered (default context,repos,issues,pull_requests,actions,labels)
//	github-mcp --read-only           the read-only tools only
//	github-mcp --version
//
//	GITHUB_TOOLSETS                  as --toolsets
//	GITHUB_MCP_API_URL               the REST API the events read (https://api.github.com/), for a fake in tests and walks
package main

import (
	"context"
	"flag"
	"fmt"
	"log/slog"
	"os"
	"os/signal"
	"strings"
	"syscall"
	"time"

	"github.com/agentloops-dev/agent-loops/Go/internal/apicalls"
	"github.com/agentloops-dev/agent-loops/Go/internal/buildinfo"
	"github.com/agentloops-dev/agent-loops/Go/internal/githubmcp"
)

func main() {
	toolsets := flag.String("toolsets", os.Getenv("GITHUB_TOOLSETS"), "the official toolsets offered, comma-separated")
	readOnly := flag.Bool("read-only", false, "the read-only tools only")
	version := flag.Bool("version", false, "say the version")
	flag.Parse()
	if *version {
		fmt.Println("github-mcp " + buildinfo.String())
		return
	}
	if err := serve(*toolsets, *readOnly); err != nil {
		fmt.Fprintln(os.Stderr, "github-mcp:", err)
		os.Exit(1)
	}
}

// serve runs the server on stdio until stdin ends. main exits after it returns, so that
// the signal context's stop runs first.
func serve(toolsets string, readOnly bool) error {
	logger := slog.New(slog.NewTextHandler(os.Stderr, &slog.HandlerOptions{Level: slog.LevelWarn}))
	ctx, stop := signal.NotifyContext(context.Background(), os.Interrupt, syscall.SIGTERM)
	defer stop()

	token := githubmcp.Token()
	// Each call to GitHub is counted, and the log gets a line every 10 minutes (#6164).
	meter := apicalls.New("github", func(line string) { fmt.Fprintln(os.Stderr, line) })
	go meter.Run(ctx)
	var sets []string
	for _, s := range strings.Split(toolsets, ",") {
		if s = strings.TrimSpace(s); s != "" {
			sets = append(sets, s)
		}
	}
	// The official toolsets post as the person's bot when it is installed on this folder's
	// owner (#3858). Views and person-only tools keep the user token.
	identity := githubmcp.NewIdentity(token, githubmcp.GitRepo())
	upstream, issueReader, err := githubmcp.NewUpstreamWithIssueReader(ctx, githubmcp.UpstreamConfig{
		Version: buildinfo.Version, Token: identity.Token, Toolsets: sets, ReadOnly: readOnly, Logger: logger,
		Bot: identity.Bot, Meter: meter,
	})
	if err != nil {
		return err
	}
	// A host with only the bot (a Linux host that never signed the person in, #8238) has no
	// user token: the views and the events then use the bot's installation token, as the
	// official toolsets do, and never ask GitHub with an empty one.
	viewToken := githubmcp.UserOrBot(token, identity.Token)
	gh := githubmcp.NewRealGitHub(os.Getenv("GITHUB_MCP_API_URL"), viewToken, githubmcp.GitRepo(), issueReader)
	meter.Client(gh.Client)
	githubmcp.AddViews(upstream, gh, os.Getenv(githubmcp.HostedEnv) == "1")
	bot := githubmcp.NewRealGitHub(os.Getenv("GITHUB_MCP_API_URL"), func() string {
		ctx, cancel := context.WithTimeout(ctx, 20*time.Second)
		defer cancel()
		return identity.InstallationToken(ctx, "")
	}, gh.Repo)
	meter.Client(bot.Client)
	events := &githubmcp.Events{GitHub: gh, InstallationGitHub: func(ctx context.Context, repo string) githubmcp.GitHub {
		if identity.InstallationToken(ctx, repo) == "" {
			return nil
		}
		return bot
	}}
	front := &githubmcp.Front{
		Events:   events,
		Upstream: upstream, Version: buildinfo.Version, Logger: logger,
	}
	// A signal ends it at once: the front would otherwise wait on stdin.
	go func() {
		<-ctx.Done()
		os.Exit(0)
	}()
	fmt.Fprintf(os.Stderr, "github-mcp %s on stdio\n", buildinfo.String())
	return front.Serve(ctx, os.Stdin, os.Stdout)
}
