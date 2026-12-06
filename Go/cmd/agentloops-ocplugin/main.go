// agentloops-ocplugin exports Agent Loops charge lines through OpenCost's plugin protocol.
package main

import (
	"encoding/json"
	"errors"
	"net/http"
	"net/url"
	"os"
	"path/filepath"
	"strings"
	"time"

	"github.com/agentloops-dev/agent-loops/Go/internal/chargetransfer"
	"github.com/hashicorp/go-plugin"
	ocplugin "github.com/opencost/opencost/core/pkg/plugin"
	"golang.org/x/time/rate"
)

const domain = "agentloops"

type config struct {
	URL      string `json:"url"`
	Token    string `json:"token"`
	Currency string `json:"currency"`
}

func loadConfig(file string) (config, error) {
	var cfg config
	// OpenCost selects the config directory. Read only this plugin's file
	// inside it, including when Kubernetes supplies it through a symlink.
	const name = domain + "_config.json"
	if filepath.Base(file) != name {
		return cfg, errors.New("the config file must be named " + name)
	}
	root, err := os.OpenRoot(filepath.Dir(file))
	if err != nil {
		return cfg, errors.New("cannot open the Agent Loops plugin config directory")
	}
	defer root.Close()
	data, err := root.ReadFile(name)
	if err != nil {
		return cfg, errors.New("cannot read the Agent Loops plugin config")
	}
	if err := json.Unmarshal(data, &cfg); err != nil {
		return cfg, errors.New("the Agent Loops plugin config must be a JSON object")
	}
	u, err := url.Parse(cfg.URL)
	if err != nil || u.Scheme != "https" || u.Hostname() == "" || u.User != nil ||
		u.Path != "/v1/read/reports" || u.RawQuery != "" || u.Fragment != "" {
		return cfg, errors.New("url must be the HTTPS Read API endpoint ending in /v1/read/reports")
	}
	if !strings.HasPrefix(cfg.Token, "agread_") {
		return cfg, errors.New("token must be an Agent Loops Read API token")
	}
	if cfg.Currency == "" {
		cfg.Currency = "USD"
	}
	if !chargetransfer.ValidCurrency(cfg.Currency) {
		return cfg, errors.New("currency must be a three-letter uppercase billing currency")
	}
	return cfg, nil
}

func main() {
	if len(os.Args) != 2 {
		exitWith("Use the Agent Loops plugin config file as the only argument.")
	}
	cfg, err := loadConfig(os.Args[1])
	if err != nil {
		exitWith(err.Error())
	}
	source := &costSource{
		config: cfg,
		// The Read API allows 30 requests per minute per token. The same
		// process serves the hourly and daily OpenCost ingestors.
		limiter: rate.NewLimiter(rate.Every(2*time.Second), 1),
		client: &http.Client{
			Timeout: 45 * time.Second,
			CheckRedirect: func(*http.Request, []*http.Request) error {
				return http.ErrUseLastResponse
			},
		},
	}
	plugin.Serve(&plugin.ServeConfig{
		HandshakeConfig: plugin.HandshakeConfig{
			ProtocolVersion:  1,
			MagicCookieKey:   "PLUGIN_NAME",
			MagicCookieValue: domain,
		},
		Plugins:    map[string]plugin.Plugin{"CustomCostSource": &ocplugin.CustomCostPlugin{Impl: source}},
		GRPCServer: plugin.DefaultGRPCServer,
	})
}

func exitWith(message string) {
	_, _ = os.Stderr.WriteString(message + "\n")
	os.Exit(1)
}
