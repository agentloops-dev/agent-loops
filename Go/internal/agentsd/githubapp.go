package agentsd

import (
	"log"
	"os"
	"path/filepath"
	"sync"
	"time"

	"github.com/agentloops-dev/agent-loops/Go/internal/connections"
)

// The organisation's GitHub App (#4929) is the only GitHub App this host keeps. The person's own
// agents' bot (#3858) is gone (#10643): GitHub's posts and pushes use the person's user token.

// appSetupLimit is how long the person has to make the App on GitHub. GitHub's code lasts an
// hour; the setup does not need that long.
var appSetupLimit = 30 * time.Minute

type appBook struct {
	githubAppMu sync.Mutex
	// platformGitHubSetups is each setup under way, by its state.
	platformGitHubSetups map[string]gitHubPlatformSetup
	// newAppClient is GitHub's API for the App; a test gives a fake GitHub's.
	newAppClient func() *connections.AppClient
}

func (d *Daemon) appClient() *connections.AppClient {
	if d.newAppClient != nil {
		return d.newAppClient()
	}
	return connections.NewAppClient()
}

func (d *Daemon) registerGitHubApp() {
	d.registerGitHubPlatformTools()
	d.goJob("forget the github bot", d.forgetGitHubBot)
}

// forgetGitHubBot deletes what an earlier build kept of the person's bot (#10643): its key in the
// connection store and the list of the machines that held a copy. Nothing else reads them.
func (d *Daemon) forgetGitHubBot() {
	if d.Store.Loc.Root != "" {
		err := os.Remove(filepath.Join(d.Store.Loc.Root, "github-bot-copies.json"))
		if err != nil && !os.IsNotExist(err) {
			log.Printf("connections: github bot copies not removed")
		}
	}
	s, err := d.connectionStore()
	if err != nil {
		return
	}
	d.connRenew.Lock()
	defer d.connRenew.Unlock()
	if _, ok, _ := s.Get(legacyGitHubBot); !ok {
		return
	}
	if err := s.Delete(legacyGitHubBot); err != nil {
		log.Printf("connections: github bot key not removed")
		return
	}
	log.Printf("connections: github bot key removed")
}

// legacyGitHubBot is the store provider that an earlier build kept the bot's key under.
const legacyGitHubBot = "github-bot"
