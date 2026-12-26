package providers

import (
	"crypto/sha256"
	"encoding/base64"
	"encoding/hex"
	"encoding/json"
	"strings"
	"time"

	"github.com/agentloops-dev/agent-loops/Go/wire"
)

// A Compute Engine provider's projects and project check for the clients (#10602,
// specs/7796-gce-guided-setup §4 W-G2, W-G3, §5). No new method: providers/discover with
// provider and read asks the provider's carrier for gcp_projects or gcp_check
// (providers.carry/15). The control plane keeps nothing of either answer. A page's cursor
// wraps the carrier's, bound to the person and the provider, for 10 minutes.

// The discover reads (wire ProviderDiscover.read).
const (
	ReadProjects = "projects"
	ReadCheck    = "check"
)

const (
	gceCursorFor     = 10 * time.Minute
	gceCursorMost    = 4096
	gceProjectsPage  = 50
	gceReadPatience  = time.Minute
	googleDeployment = "https://compute.googleapis.com"
)

// gceCursor is a page's cursor: the carrier's, bound to who read it and which provider.
type gceCursor struct {
	Bind  string `json:"b"`
	Next  string `json:"t"`
	Until int64  `json:"u"`
}

// gceBind binds a cursor to the person and the provider.
func gceBind(person, provider string) string {
	sum := sha256.Sum256([]byte(strings.Join([]string{"gcp_projects", person, provider}, "\x00")))
	return hex.EncodeToString(sum[:16])
}

func (c *gceCursor) encode() string {
	data, _ := json.Marshal(c) //nolint:errcheck // strings and numbers always encode
	return base64.RawURLEncoding.EncodeToString(data)
}

func readGCECursor(s string) (gceCursor, bool) {
	var c gceCursor
	if len(s) > gceCursorMost {
		return c, false
	}
	data, err := base64.RawURLEncoding.DecodeString(s)
	if err != nil || json.Unmarshal(data, &c) != nil || c.Next == "" {
		return c, false
	}
	return c, true
}

// gceProjectsPageResult is gcp_projects' answer on the carrier.
type gceProjectsPageResult struct {
	Projects []wire.ProviderGoogleProject `json:"projects"`
	Next     string                       `json:"next"`
	More     bool                         `json:"more"`
}

// googleRead is providers/discover with provider: a gcp-compute-api provider's page of
// projects or its project check, read on its carrier.
func (p *Providers) googleRead(request *wire.ProviderDiscover, caller Caller) (wire.ProviderDiscovered, error) {
	id := string(*request.Provider)
	r, ok := p.record(id)
	if !ok {
		return wire.ProviderDiscovered{}, invalid("There is no such provider.")
	}
	if r.preset() != GooglePreset {
		return wire.ProviderDiscovered{}, invalid("%s isn’t a Google Compute Engine provider.", r.Name)
	}
	machine := deref(r.Machine)
	out := wire.ProviderDiscovered{Deployment: googleDeployment, Methods: []wire.ProviderConnectMethod{},
		Provider: request.Provider, Machine: optional(wire.MachineRef(machine)), MachineName: optional(p.hostName(machine))}
	switch deref(request.Read) {
	case ReadProjects:
		bind := gceBind(caller.Person, r.ID)
		options := map[string]string{}
		if cursor := deref(request.Cursor); cursor != "" {
			at, ok := readGCECursor(cursor)
			if !ok || at.Bind != bind {
				return wire.ProviderDiscovered{}, invalid("That page is not one of this provider’s: read from the first page again.")
			}
			if time.Now().Unix() > at.Until {
				return wire.ProviderDiscovered{}, invalid("That page was read more than 10 minutes ago: read from the first page again.")
			}
			options["cursor"] = at.Next
		}
		var page gceProjectsPageResult
		if err := p.askCarrier(&r, wire.CapProvidersCarry15, "list Google Cloud projects", "gcp_projects",
			options, &page, gceReadPatience); err != nil {
			return wire.ProviderDiscovered{}, err
		}
		out.Projects = []wire.ProviderGoogleProject{}
		for _, project := range page.Projects {
			if project.ID != "" && len(out.Projects) < gceProjectsPage {
				out.Projects = append(out.Projects, project)
			}
		}
		if page.Next != "" {
			next := gceCursor{Bind: bind, Next: page.Next, Until: time.Now().Add(gceCursorFor).Unix()}
			out.NextCursor = optional(next.encode())
		}
		if page.More {
			out.More = optional(true)
		}
	case ReadCheck:
		var check wire.ProviderGoogleCheck
		if err := p.askCarrier(&r, wire.CapProvidersCarry15, "check Google Cloud projects", "gcp_check",
			map[string]string{}, &check, gceReadPatience); err != nil {
			return wire.ProviderDiscovered{}, err
		}
		if check.State == "" {
			return wire.ProviderDiscovered{}, providerFailure("%s answered with something this control plane can’t read.", p.hostName(machine))
		}
		out.Check = &check
	default:
		return wire.ProviderDiscovered{}, invalid("Say what to read of the provider: projects or check.")
	}
	return out, nil
}
