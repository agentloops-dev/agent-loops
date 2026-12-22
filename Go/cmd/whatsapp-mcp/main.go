// whatsapp-mcp: the `whatsapp` MCP server (#1352), on stdio, in the Google Chat server's shape
// (Go/cmd/googlechat-mcp): one WhatsApp Business number on Meta's Cloud API. What people send
// it comes by Meta's webhook, which the server serves itself (the Cloud API has no pull), and
// is raised as the polled events message.received and question.answered; tools send a text, a
// question with its options as buttons or a list, and an approved template, and list and read
// the conversations of the messaging contract (#4341) from a bounded store of what it received
// and sent. Each event names its sender, so it acts only for a person who linked their
// WhatsApp number (#1762). Its secrets are named as ${WHATSAPP_TOKEN} and so on in
// `.agents/mcp.json`, so their values stay in ~/.agents-secrets/secrets.env.
//
//	whatsapp-mcp                     serve on stdio
//	whatsapp-mcp --version
//
//	WHATSAPP_TOKEN                   the access token: a system user's, with whatsapp_business_messaging
//	WHATSAPP_PHONE_NUMBER_ID         the business number's id, from the app's WhatsApp ▸ API Setup
//	WHATSAPP_APP_SECRET              the Meta app's secret, which signs each webhook call
//	WHATSAPP_VERIFY_TOKEN            a word of your own, given to Meta when the webhook is set up
//	WHATSAPP_WEBHOOK_ADDR            where the webhook listens; 127.0.0.1:8797 when left out
//	WHATSAPP_STORE_DIR               where the store of messages is; ~/.agents/whatsapp when left out
//	WHATSAPP_API_URL                 for a fake on this machine: where the Graph API is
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

	"github.com/modelcontextprotocol/go-sdk/mcp"

	"github.com/agentloops-dev/agent-loops/Go/internal/buildinfo"
	"github.com/agentloops-dev/agent-loops/Go/internal/whatsappmcp"
)

func main() {
	os.Exit(run())
}

// run serves until stdin ends, and gives the exit code: main's os.Exit would skip a defer here.
func run() int {
	version := flag.Bool("version", false, "say the version")
	flag.Parse()
	if *version {
		fmt.Println("whatsapp-mcp " + buildinfo.String())
		return 0
	}
	logger := slog.New(slog.NewTextHandler(os.Stderr, &slog.HandlerOptions{Level: slog.LevelWarn}))
	ctx, stop := signal.NotifyContext(context.Background(), os.Interrupt, syscall.SIGTERM)
	defer stop()
	if endpoint := os.Getenv("WHATSAPP_PROJECT_ENDPOINT"); endpoint != "" {
		return runProject(ctx, logger, endpoint)
	}

	// The account is read at each call, so a secret saved after the server started is used.
	account := func() (whatsappmcp.Account, error) { return whatsappmcp.AccountFrom(os.Getenv) }
	meta := &whatsappmcp.Meta{Account: account}
	inbox := whatsappmcp.NewInbox(account, logger)
	inbox.Seen = whatsappmcp.MarkRead(meta, logger)
	// Every copy of the server (one for each session) shares the store's file.
	if dir := whatsappmcp.DefaultStoreDir(os.Getenv); dir != "" {
		inbox.Store = &whatsappmcp.Store{Dir: dir, Logger: logger}
	}
	// The webhook listens from the start when the account is set, so Meta's check of it, when
	// it is set up, finds it; otherwise the first poll after the secrets are saved starts it.
	if _, err := account(); err == nil {
		inbox.Start(ctx)
	}
	front := whatsappmcp.NewFront(buildinfo.Version, &whatsappmcp.Events{Inbox: inbox, Context: ctx}, whatsappmcp.NewServer(buildinfo.Version, meta, inbox))
	// A signal ends it at once: the front would otherwise wait on stdin.
	go func() {
		<-ctx.Done()
		os.Exit(0)
	}()
	fmt.Fprintf(os.Stderr, "whatsapp-mcp %s on stdio\n", buildinfo.String())
	if err := front.Serve(ctx, os.Stdin, os.Stdout); err != nil {
		fmt.Fprintln(os.Stderr, "whatsapp-mcp:", err)
		return 1
	}
	return 0
}

func runProject(ctx context.Context, logger *slog.Logger, endpoint string) int {
	business, number, ok := whatsappmcp.ParseProjectEndpoint(endpoint)
	token := strings.TrimSpace(os.Getenv("WHATSAPP_TOKEN"))
	dir := whatsappmcp.DefaultStoreDir(os.Getenv)
	if !ok || token == "" || dir == "" {
		fmt.Fprintln(os.Stderr, "whatsapp-mcp: the project WhatsApp credentials or history directory are unavailable")
		return 2
	}
	account := func() (whatsappmcp.Account, error) {
		return whatsappmcp.Account{Token: token, PhoneNumberID: number, APIURL: whatsappmcp.DefaultAPIURL}, nil
	}
	meta := &whatsappmcp.Meta{Account: account}
	inbox := whatsappmcp.NewInbox(account, logger)
	inbox.Store = &whatsappmcp.Store{Dir: dir, Logger: logger}
	server := whatsappmcp.NewProjectServer(buildinfo.Version, meta, inbox, business)
	if err := server.Run(ctx, &mcp.StdioTransport{}); err != nil && ctx.Err() == nil {
		fmt.Fprintln(os.Stderr, "whatsapp-mcp:", err)
		return 1
	}
	return 0
}
