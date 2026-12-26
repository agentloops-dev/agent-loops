package workspacecommands

import (
	"encoding/json"
	"errors"
	"fmt"
	"net/http"
	"net/url"
	"os"
	"regexp"
	"strconv"
	"strings"
	"sync"
)

// GitHub Codespaces' set-up on its API (#9740, the #7786 data model, proved by #9738): the
// carrier's calls behind Choose a machine, and a make that never makes two codespaces.
//
//   - codespaces_repositories: one page of the repositories a codespace can be made from,
//     100 to a page. With a GitHub App user token (ghu_), the repositories of the App's
//     installations, as only they give the token the Codespaces permissions (#9738); with
//     none, the state not_installed and the install page. With another token (a classic
//     token with the codespace scope), the person's own repositories.
//   - codespaces_repository: for one repository, who pays (billable_owner), the default
//     location and the machine types policy lets the person use. GitHub's refusal of
//     codespaces/new (a repository the person can only read) is given as GitHub says it.
//   - workspace_options: the first page of repositories and the machines of the first.
//   - workspace_create: the list is read before each try, and a codespace with the new
//     one's display name is the one an earlier try made (Adopt): GitHub's create has no
//     idempotency key. A 202 (being retried by GitHub) is the codespace: it is waited on,
//     never sent again. A refusal is GitHub's message with its status, matched to no words
//     (U4 of #9738).

const (
	// codespacesPage is a page of the repository picker; codespacesPages bounds the pages,
	// so the picker shows at most 1000 repositories (the person types the rest).
	codespacesPage  = 100
	codespacesPages = 10
	// codespacesAppInstall is where a person installs the Agent Loops Dev App (#9738).
	codespacesAppInstall = "https://github.com/apps/agent-loops-dev/installations/new"
	// codespacesNotMade is said after a create GitHub refused.
	codespacesNotMade = "No codespace was made."
	// codespacesMachinesMost bounds the machine types read for a repository.
	codespacesMachinesMost = 20
)

// codespacesRepositoryOK is a repository as owner/name.
var codespacesRepositoryOK = regexp.MustCompile(`^[A-Za-z0-9-]{1,39}/[A-Za-z0-9._-]{1,100}$`)

// codespacesMachineOK is a machine type's name, such as basicLinux32gb.
var codespacesMachineOK = regexp.MustCompile(`^[A-Za-z0-9]{1,64}$`)

// codespacesSetup is the codespaces-api preset's set-up calls.
type codespacesSetup struct {
	base    string
	headers map[string]string
	// repo is the preset's own repository, when it lists only that one's codespaces.
	repo string

	mu sync.Mutex
	// read is the last repository read, to say what a make made: one, so it is bounded.
	read *codespacesRepository
}

// codespacesMachine is a machine type, as GitHub gives it.
type codespacesMachine struct {
	Name        string `json:"name"`
	DisplayName string `json:"display_name"`
	OS          string `json:"operating_system"`
	CPUs        int    `json:"cpus"`
	Memory      int64  `json:"memory_in_bytes"`
	Storage     int64  `json:"storage_in_bytes"`
	Prebuild    string `json:"prebuild_availability"`
}

// title is a machine's words, such as "4 cores · 16 GB RAM · 32 GB disk".
func (m *codespacesMachine) title() string {
	cores := "cores"
	if m.CPUs == 1 {
		cores = "core"
	}
	return fmt.Sprintf("%d %s · %s RAM · %s disk", m.CPUs, cores, gigabytes(m.Memory), gigabytes(m.Storage))
}

func gigabytes(n int64) string {
	return strconv.FormatInt((n+(1<<29))>>30, 10) + " GB"
}

// codespacesRepository is what Choose a machine shows for one repository.
type codespacesRepository struct {
	repository string
	owner      string
	location   string
	machines   []codespacesMachine
	// refused is GitHub's no to codespaces/new, as it says it: no create is offered.
	refused string
	status  int
}

func (r *codespacesRepository) json() map[string]any {
	machines := make([]any, 0, len(r.machines))
	for _, m := range r.machines {
		machines = append(machines, map[string]any{"name": m.Name, "title": m.title(), "displayName": m.DisplayName,
			"cpus": m.CPUs, "memoryBytes": m.Memory, "storageBytes": m.Storage, "prebuild": m.Prebuild != "" && m.Prebuild != "none"})
	}
	out := map[string]any{"repository": r.repository, "machines": machines, "canCreate": r.refused == ""}
	if r.owner != "" {
		out["billableOwner"] = r.owner
	}
	if r.location != "" {
		out["location"] = r.location
	}
	if r.refused != "" {
		out["refused"] = r.refused
		out["status"] = r.status
	}
	return out
}

func (c *codespacesSetup) get(p *Provider, address, doing string, out any) error {
	answer, err := p.call(&Request{Method: http.MethodGet, URL: address, Headers: c.headers}, nil, p.Timing.Quick, doing)
	if err != nil {
		return err
	}
	if err := json.Unmarshal(answer, out); err != nil {
		return Failure{Reason: "GitHub's answer " + doing + " isn't JSON."}
	}
	return nil
}

// appToken is whether the token is a GitHub App user token, whose repositories are its
// installations' (#9738).
func (c *codespacesSetup) appToken(p *Provider) bool {
	lookup := p.Env
	if lookup == nil {
		lookup = os.LookupEnv
	}
	token, _ := lookup(GitHubSecret)
	return strings.HasPrefix(token, "ghu_")
}

// repositories is one page of the repositories a codespace can be made from
// (codespaces_repositories). cursor is the last page's next.
func (c *codespacesSetup) repositories(p *Provider, cursor string) (map[string]any, error) {
	installation, page := 0, 1
	if cursor != "" {
		first, second, ok := strings.Cut(cursor, ":")
		i, err1 := strconv.Atoi(first)
		n, err2 := strconv.Atoi(second)
		if !ok || err1 != nil || err2 != nil || i < 0 || n < 1 || n > codespacesPages {
			return nil, Failure{Reason: "That page of repositories can't be read: start again from the first."}
		}
		installation, page = i, n
	}
	type repository struct {
		FullName      string `json:"full_name"`
		Private       bool   `json:"private"`
		DefaultBranch string `json:"default_branch"`
		Archived      bool   `json:"archived"`
	}
	var repositories []repository
	next, method := "", "token"
	if c.appToken(p) {
		method = "app"
		var installations struct {
			Installations []struct {
				ID      int64 `json:"id"`
				Account struct {
					Login string `json:"login"`
				} `json:"account"`
			} `json:"installations"`
		}
		if err := c.get(p, c.base+"/user/installations?per_page=100", "reading the App's installations", &installations); err != nil {
			return nil, err
		}
		if len(installations.Installations) == 0 {
			return map[string]any{"method": method, "state": "not_installed", "install": codespacesAppInstall,
				"repositories": []any{}}, nil
		}
		if installation >= len(installations.Installations) {
			return nil, Failure{Reason: "That page of repositories can't be read: start again from the first."}
		}
		var listed struct {
			Total        int          `json:"total_count"`
			Repositories []repository `json:"repositories"`
		}
		id := installations.Installations[installation].ID
		address := fmt.Sprintf("%s/user/installations/%d/repositories?per_page=%d&page=%d", c.base, id, codespacesPage, page)
		if err := c.get(p, address, "reading the installation's repositories", &listed); err != nil {
			return nil, err
		}
		repositories = listed.Repositories
		switch {
		case page*codespacesPage < listed.Total && page < codespacesPages:
			next = fmt.Sprintf("%d:%d", installation, page+1)
		case installation+1 < len(installations.Installations):
			next = fmt.Sprintf("%d:1", installation+1)
		}
	} else {
		address := fmt.Sprintf("%s/user/repos?per_page=%d&page=%d&sort=pushed", c.base, codespacesPage, page)
		if err := c.get(p, address, "reading the repositories", &repositories); err != nil {
			return nil, err
		}
		if len(repositories) == codespacesPage && page < codespacesPages {
			next = fmt.Sprintf("0:%d", page+1)
		}
	}
	out := make([]any, 0, len(repositories))
	for _, r := range repositories {
		if r.Archived || !codespacesRepositoryOK.MatchString(r.FullName) {
			// An archived repository can't have a codespace.
			continue
		}
		out = append(out, map[string]any{"repository": r.FullName, "private": r.Private, "defaultBranch": r.DefaultBranch})
	}
	result := map[string]any{"method": method, "state": "connected", "repositories": out}
	if method == "token" && cursor == "" {
		// The classic token keeps GitHub's blank template (#4260); the App can't use it (U3, #9738).
		result["blank"] = BlankCodespace
	}
	if next != "" {
		result["next"] = next
	}
	return result, nil
}

// repository reads one repository's payer, location and machine types
// (codespaces_repository). GitHub's no to codespaces/new is the answer's refused.
func (c *codespacesSetup) repository(p *Provider, repository string) (*codespacesRepository, error) {
	if !codespacesRepositoryOK.MatchString(repository) {
		return nil, Failure{Reason: "Give the repository as owner/name."}
	}
	owner, name, _ := strings.Cut(repository, "/")
	at := c.base + "/repos/" + url.PathEscape(owner) + "/" + url.PathEscape(name) + "/codespaces"
	read := &codespacesRepository{repository: repository}
	var defaults struct {
		Owner struct {
			Login string `json:"login"`
		} `json:"billable_owner"`
		Defaults struct {
			Location string `json:"location"`
		} `json:"defaults"`
	}
	if err := c.get(p, at+"/new", "reading who pays for "+repository, &defaults); err != nil {
		var refused Failure
		if !errors.As(err, &refused) || refused.Status == 0 || refused.Status >= 500 || refused.Status == http.StatusUnauthorized {
			return nil, err
		}
		// Policy, or a repository the person can only read: GitHub's words, and no create.
		read.refused, read.status = refused.Reason, refused.Status
	}
	read.owner, read.location = defaults.Owner.Login, defaults.Defaults.Location
	var machines struct {
		Machines []codespacesMachine `json:"machines"`
	}
	if err := c.get(p, at+"/machines", "reading the machine types of "+repository, &machines); err != nil {
		if read.refused == "" {
			return nil, err
		}
	}
	for _, m := range machines.Machines {
		if len(read.machines) == codespacesMachinesMost {
			break
		}
		if codespacesMachineOK.MatchString(m.Name) {
			read.machines = append(read.machines, m)
		}
	}
	if read.refused == "" && len(read.machines) == 0 {
		read.refused = "GitHub lets you use no machine type for " + repository + "."
	}
	c.mu.Lock()
	c.read = read
	c.mu.Unlock()
	return read, nil
}

// choices is the New Machine form from the account (workspace_options): the first page of
// repositories, and the machine types of the first, with who pays.
func (c *codespacesSetup) choices(p *Provider) (map[string]any, error) {
	var names []string
	if c.repo != "" {
		names = []string{c.repo}
	} else {
		page, err := c.repositories(p, "")
		if err != nil {
			return nil, err
		}
		if page["state"] == "not_installed" {
			return nil, Failure{Reason: "Agent Loops Dev is not installed on your account. Install it: " + codespacesAppInstall}
		}
		listed, _ := page["repositories"].([]any)
		for _, r := range listed {
			names = append(names, r.(map[string]any)["repository"].(string))
		}
		if blank, ok := page["blank"].(string); ok {
			names = append(names, blank)
		}
	}
	if len(names) == 0 {
		return nil, Failure{Reason: "GitHub lists no repository a codespace can be made from."}
	}
	read, err := c.repository(p, names[0])
	if err != nil {
		return nil, err
	}
	repositoryEnum := make([]any, len(names))
	for i, n := range names {
		repositoryEnum[i] = n
	}
	description := "The repository to make the codespace from."
	if read.owner != "" {
		description += " Paid by " + read.owner + "."
	}
	machineEnum, titles, sizes := []any{}, map[string]any{}, map[string]any{}
	for _, m := range read.machines {
		machineEnum = append(machineEnum, m.Name)
		titles[m.Name] = m.title()
		sizes[m.Name] = map[string]any{"cpus": m.CPUs, "memoryBytes": m.Memory, "storageBytes": m.Storage}
	}
	machine := map[string]any{"type": "string", "title": "Machine type", "x-titles": titles, "x-sizes": sizes,
		"description": "The machine types the policy of " + names[0] + " lets you use."}
	if len(machineEnum) > 0 {
		machine["enum"], machine["default"] = machineEnum, machineEnum[0]
	}
	repository := map[string]any{"type": "string", "title": "Repository", "enum": repositoryEnum, "default": names[0],
		"description": description}
	if read.owner != "" {
		repository["x-billableOwner"] = read.owner
	}
	if read.location != "" {
		repository["x-location"] = read.location
	}
	if read.refused != "" {
		repository["x-refused"] = read.refused
	}
	idle, _ := codespacesOptions()["properties"].(map[string]any)["idleTimeout"]
	return map[string]any{"type": "object", "properties": map[string]any{
		"repository": repository, "machine": machine, "idleTimeout": idle}}, nil
}

// prepare is a make's first step: the repository and machine checked. A machine left out
// is GitHub's default for the repository.
func (c *codespacesSetup) prepare(p *Provider, request *Request, values map[string]string) (*Request, []string, error) {
	if values["repository"] == BlankCodespace && c.appToken(p) {
		return nil, nil, Failure{Reason: "Choose a repository where Agent Loops Dev is installed: GitHub's blank template needs a classic token. " + codespacesNotMade}
	}
	machine := values["machine"]
	if machine != "" && !codespacesMachineOK.MatchString(machine) {
		return nil, nil, Failure{Reason: "Choose a machine type, such as basicLinux32gb. " + codespacesNotMade}
	}
	if body, ok := request.Body.(map[string]any); ok && machine == "" {
		copied := *request
		trimmed := make(map[string]any, len(body))
		for k, v := range body {
			if k != "machine" {
				trimmed[k] = v
			}
		}
		copied.Body = trimmed
		request = &copied
	}
	return request, nil, nil
}

// made says what a make asked GitHub for.
func (c *codespacesSetup) made(values map[string]string) string {
	what := []string{values["repository"]}
	c.mu.Lock()
	read := c.read
	c.mu.Unlock()
	if read != nil && read.repository == values["repository"] {
		for _, m := range read.machines {
			if m.Name == values["machine"] {
				what = append(what, m.title())
			}
		}
		if read.owner != "" {
			what = append(what, "paid by "+read.owner)
		}
	} else if values["machine"] != "" {
		what = append(what, values["machine"])
	}
	return "Asked GitHub for codespace " + values["name"] + " (" + strings.Join(what, ", ") + ")."
}

// createdCodespace is the codespace's name in create's answer, a 201 or a 202 (GitHub
// retries it itself): the make waits on it and never sends the create again.
func createdCodespace(answer []byte) string {
	var made struct {
		Name string `json:"name"`
	}
	if json.Unmarshal(answer, &made) != nil {
		return ""
	}
	return made.Name
}

// codespacesOptions is the plain form, when the account's choices can't be read.
func codespacesOptions() map[string]any {
	return map[string]any{"type": "object", "properties": map[string]any{
		"repository": map[string]any{"type": "string", "title": "Repository", "default": BlankCodespace,
			"description": "The repository to make the codespace from, as owner/name. Empty: " + BlankCodespace + "."},
		"machine": map[string]any{"type": "string", "title": "Machine type", "default": "",
			"description": "A machine type's name, such as basicLinux32gb. Empty: GitHub's default for the repository."},
		// The first choice is the default: the Mac's picker takes the first one.
		"idleTimeout": map[string]any{"type": "integer", "title": "Stops after idle (minutes)",
			"enum": []any{CodespaceIdleTimeout, 120, 60, 30}, "default": CodespaceIdleTimeout,
			"description": "GitHub stops the codespace when nobody has used it for this long. It can't be changed later."},
	}}
}
