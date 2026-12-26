package workspacecommands

import (
	"encoding/json"
	"errors"
	"fmt"
	"math"
	"net"
	"net/http"
	"net/url"
	"regexp"
	"sort"
	"strconv"
	"strings"
	"sync"
	"time"

	"github.com/google/uuid"
)

// Google Compute Engine's set-up on its API (#9933, specs/7796-gce-guided-setup §4, §5, §6):
// the carrier's calls behind Choose a project and a machine, and a make that never makes two
// VMs.
//
//   - gcp_projects: the projects the connection can see, 50 to a page, at most 200, for the
//     picker. Beyond that, the person types the project's ID.
//   - gcp_check: whether the provider's project can be used, with the admin's action for
//     api_disabled, permission_denied, billing_disabled and the other states (§3.4, W-G3).
//   - workspace_options: the project's zones (the provider's zone first chosen, the rest
//     nearest first) and 12 recommended machine types, with a price from a table shipped
//     with the build.
//   - workspace_create: a kept requestId per name and zone, so a retry is the same insert;
//     a labelled VM of that name is adopted; a foreign VM of that name and a used-up quota
//     are refused in words that say what to choose instead.

const (
	// answerComputeAggregated is Request.Answer for Compute Engine's aggregated list.
	answerComputeAggregated = "compute-aggregated"
	// googleProjectsScope lets a token list the projects (spec §2).
	googleProjectsScope = "https://www.googleapis.com/auth/cloudplatformprojects.readonly"
	// googleResourceManager is the Cloud Resource Manager API, which lists the projects.
	googleResourceManager = "https://cloudresourcemanager.googleapis.com"

	// gceProjectsPage is a page of the project picker; gceProjectsMost is the most it shows.
	gceProjectsPage = 50
	gceProjectsMost = 200
	// gceRequestsMost and gceRequestFor bound the kept requestIds: Google treats a repeated
	// requestId as the same call for 60 minutes (spec §6, proved on #9931).
	gceRequestsMost = 20
	gceRequestFor   = time.Hour
	// gceTypePages bounds the aggregated machine type pages read for the form.
	gceTypePages = 5

	// gceRecommendedType is the machine New Machine starts with: 2 vCPUs and 8 GB.
	gceRecommendedType = "e2-standard-2"
	// gceImage and gceDisk are a new VM's image and boot disk.
	gceImage = "projects/debian-cloud/global/images/family/debian-12"
	gceDisk  = "20"
	// gceNetworkTag is the network tag each VM carries, for a firewall rule that opens
	// port 22 (spec §4).
	gceNetworkTag = "agents-ssh"
)

// gceRecommended are the 12 machine types the form offers, smallest first (spec §4).
var gceRecommended = []string{"e2-micro", "e2-small", "e2-medium", "e2-standard-2", "e2-standard-4", "e2-standard-8",
	"e2-highmem-2", "e2-highmem-4", "n2-standard-2", "n2-standard-4", "n2-standard-8", "n2d-standard-2"}

// GCEPricesDated says where and when the shipped prices are from (spec §4).
const GCEPricesDated = "Google's on-demand list price in us-central1, as of December 2026. Google bills the exact amount."

// gceHourly is the shipped price table: dollars an hour, on demand, in us-central1. Any
// other type shows no price rather than a wrong one (spec §4).
var gceHourly = map[string]float64{
	"e2-small":      0.016751,
	"e2-medium":     0.033503,
	"e2-standard-2": 0.067006,
	"e2-standard-4": 0.134012,
	"n2-standard-2": 0.097118,
}

// gceDiskMonthly is a balanced persistent disk's price a GB a month, in us-central1.
const gceDiskMonthly = 0.10

// gceMonthly is the about-a-month price of a machine type, and whether the table has it.
func gceMonthly(machineType string) (int, bool) {
	hourly, ok := gceHourly[machineType]
	if !ok {
		return 0, false
	}
	return int(math.Round(hourly * 730)), true
}

// gceRegions are each region's place, for a zone's title, and its hours from UTC as
// standard time, for the nearest first.
var gceRegions = map[string]struct {
	place  string
	offset float64
}{
	"us-west1": {"Oregon", -8}, "us-west2": {"Los Angeles", -8}, "us-west3": {"Salt Lake City", -7},
	"us-west4": {"Las Vegas", -8}, "us-central1": {"Iowa", -6}, "us-south1": {"Dallas", -6},
	"us-east1": {"South Carolina", -5}, "us-east4": {"Northern Virginia", -5}, "us-east5": {"Columbus", -5},
	"northamerica-northeast1": {"Montréal", -5}, "northamerica-northeast2": {"Toronto", -5},
	"northamerica-south1": {"Querétaro", -6}, "southamerica-east1": {"São Paulo", -3},
	"southamerica-west1": {"Santiago", -4}, "europe-west1": {"Belgium", 1}, "europe-west2": {"London", 0},
	"europe-west3": {"Frankfurt", 1}, "europe-west4": {"Netherlands", 1}, "europe-west6": {"Zürich", 1},
	"europe-west8": {"Milan", 1}, "europe-west9": {"Paris", 1}, "europe-west10": {"Berlin", 1},
	"europe-west12": {"Turin", 1}, "europe-north1": {"Finland", 2}, "europe-north2": {"Stockholm", 1},
	"europe-central2": {"Warsaw", 1}, "europe-southwest1": {"Madrid", 1}, "me-west1": {"Tel Aviv", 2},
	"me-central1": {"Doha", 3}, "me-central2": {"Dammam", 3}, "africa-south1": {"Johannesburg", 2},
	"asia-south1": {"Mumbai", 5.5}, "asia-south2": {"Delhi", 5.5}, "asia-southeast1": {"Singapore", 8},
	"asia-southeast2": {"Jakarta", 7}, "asia-east1": {"Taiwan", 8}, "asia-east2": {"Hong Kong", 8},
	"asia-northeast1": {"Tokyo", 9}, "asia-northeast2": {"Osaka", 9}, "asia-northeast3": {"Seoul", 9},
	"australia-southeast1": {"Sydney", 10}, "australia-southeast2": {"Melbourne", 10},
}

// gceRegionOf is a zone's region: us-west1-b's is us-west1.
func gceRegionOf(zone string) string {
	if i := strings.LastIndexByte(zone, '-'); i > 0 {
		return zone[:i]
	}
	return zone
}

// gceZoneTitle is a zone as a person reads it: us-west1-b (Oregon).
func gceZoneTitle(zone string) string {
	if region, ok := gceRegions[gceRegionOf(zone)]; ok {
		return zone + " (" + region.place + ")"
	}
	return zone
}

// gceNearestFirst sorts zones by how near their region's offset is to this machine's, then
// by name: a guess from its clock, as for DigitalOcean's regions.
func gceNearestFirst(zones []string) {
	here := localOffset()
	distance := func(zone string) float64 {
		region, ok := gceRegions[gceRegionOf(zone)]
		if !ok {
			return 24
		}
		d := math.Abs(region.offset - here)
		return math.Min(d, 24-d)
	}
	sort.SliceStable(zones, func(i, j int) bool {
		a, b := distance(zones[i]), distance(zones[j])
		if a != b {
			return a < b
		}
		return zones[i] < zones[j]
	})
}

// lastSegment is the last part of a Compute Engine address: …/zones/us-west1-b's us-west1-b.
func lastSegment(s string) string {
	return s[strings.LastIndexByte(s, '/')+1:]
}

// computeAggregated reads Compute Engine's aggregated list of instances as one list, each
// instance with its zone's name in zone (#9933): {items: {"zones/z": {instances: […]}}}
// becomes {items: […]}. A zone with none has a warning and no instances.
func computeAggregated(answer []byte) (any, error) {
	value, err := decode(answer)
	if err != nil {
		return nil, err
	}
	top, _ := value.(map[string]any)
	scopes, _ := top["items"].(map[string]any)
	keys := make([]string, 0, len(scopes))
	for key := range scopes {
		keys = append(keys, key)
	}
	sort.Strings(keys)
	items := []any{}
	for _, key := range keys {
		scoped, _ := scopes[key].(map[string]any)
		list, _ := scoped["instances"].([]any)
		for _, item := range list {
			instance, ok := item.(map[string]any)
			if !ok {
				continue
			}
			copied := make(map[string]any, len(instance))
			for k, v := range instance {
				copied[k] = v
			}
			zone, _ := instance["zone"].(string)
			if zone == "" {
				zone = key
			}
			copied["zone"] = lastSegment(zone)
			items = append(items, copied)
		}
	}
	return map[string]any{"items": items}, nil
}

// gce is the gcp-compute-api preset's set-up on the API: its addresses, its project, its
// zone and label, how it signs in, and the requestIds a make keeps for its retries.
type gce struct {
	compute         string // …/compute/v1/projects/<project>
	resourceManager string
	project, zone   string
	auth            *GoogleAuth

	label    string // the label each of its VMs carries
	metadata []any  // a new VM's metadata items, a template (#9934)
	// dial is the port 22 check's connect; nil is net.DialTimeout (#9934).
	dial func(network, address string, timeout time.Duration) (net.Conn, error)

	mu       sync.Mutex
	requests map[string]gceRequest   // zone/name: the insert's requestId
	types    map[string]gceType      // the machine types as last read
	progress map[string]*gceProgress // zone/name: a VM's set-up (#9934)
}

type gceRequest struct {
	id string
	at time.Time
}

// gceType is a machine type as the form says it.
type gceType struct {
	name   string
	vcpus  int
	memory int // MB
	zones  []string
}

// title is a machine type as a person reads it: e2-standard-2 · 2 vCPUs · 8 GB · about $49/month.
func (t *gceType) title() string {
	cpus := "1 vCPU"
	if t.vcpus != 1 {
		cpus = fmt.Sprintf("%d vCPUs", t.vcpus)
	}
	memory := fmt.Sprintf("%d MB", t.memory)
	if t.memory >= 1024 {
		memory = trimmedNumber(float64(t.memory)/1024) + " GB"
	}
	title := t.name + " · " + cpus + " · " + memory
	if monthly, ok := gceMonthly(t.name); ok {
		title += fmt.Sprintf(" · about $%d/month", monthly)
	}
	return title
}

// get is one GET of the API with the provider's sign-in, read into out.
func (g *gce) get(p *Provider, address string, auth *GoogleAuth, doing string, out any) error {
	answer, err := p.call(&Request{Method: http.MethodGet, URL: address, Google: auth}, nil, p.Timing.Quick, doing)
	if err != nil {
		return err
	}
	if err := json.Unmarshal(answer, out); err != nil {
		return Failure{Reason: "Google's answer " + doing + " isn't JSON."}
	}
	return nil
}

// projectsAuth is the provider's sign-in for the project list: the same way, with the
// Resource Manager's read-only scope (a key or a credential file asks for it; a Google
// sign-in has it; an attached identity has it when the VM's access scopes do).
func (g *gce) projectsAuth() *GoogleAuth {
	auth := *g.auth
	auth.Scope = googleProjectsScope
	return &auth
}

// projects is one page of the projects the connection can see (gcp_projects): their IDs,
// names and numbers, at most 200 in all. cursor is the last page's next. A 200 with no
// project is normal (an identity that sees none), so the picker also takes a typed ID.
func (g *gce) projects(p *Provider, cursor string) (map[string]any, error) {
	seen, token := 0, ""
	if cursor != "" {
		count, rest, ok := strings.Cut(cursor, ":")
		n, err := strconv.Atoi(count)
		if !ok || err != nil || n <= 0 || n >= gceProjectsMost || rest == "" {
			return nil, Failure{Reason: "That page of projects can't be read: start again from the first."}
		}
		seen, token = n, rest
	}
	address := g.resourceManager + "/v1/projects?pageSize=" + strconv.Itoa(gceProjectsPage) +
		"&filter=" + url.QueryEscape("lifecycleState:ACTIVE")
	if token != "" {
		address += "&pageToken=" + url.QueryEscape(token)
	}
	var page struct {
		Projects []struct {
			ID     string `json:"projectId"`
			Name   string `json:"name"`
			Number string `json:"projectNumber"`
		} `json:"projects"`
		Next string `json:"nextPageToken"`
	}
	if err := g.get(p, address, g.projectsAuth(), "listing the projects", &page); err != nil {
		var f Failure
		if errors.As(err, &f) && f.Status != 0 {
			f.Reason = "Google didn't list the projects: " + f.Reason + " Type the project's ID instead."
			return nil, f
		}
		return nil, err
	}
	projects := []any{}
	for _, project := range page.Projects {
		if seen+len(projects) >= gceProjectsMost {
			break
		}
		if project.ID == "" {
			continue
		}
		entry := map[string]any{"id": project.ID, "name": project.Name}
		if project.Number != "" {
			entry["number"] = project.Number
		}
		projects = append(projects, entry)
	}
	out := map[string]any{"projects": projects}
	seen += len(projects)
	switch {
	case page.Next != "" && seen < gceProjectsMost:
		out["next"] = strconv.Itoa(seen) + ":" + page.Next
	case page.Next != "":
		// The picker shows 200; beyond, the person types the ID (spec §4).
		out["more"] = true
	}
	return out, nil
}

// gceRequiredPermission reads the permission an IAM refusal names: Required
// 'compute.instances.list' permission for 'projects/p' (proved on #9931).
var gceRequiredPermission = regexp.MustCompile(`Required '([a-zA-Z0-9.]+)' permission`)

// check is gcp_check: whether the provider's project can be used, read with two calls that
// need only read access (spec §5): the labelled VMs and the zone's machine types. Making a
// VM is proved at the first make, and the answer says so. A refusal is its state, with what
// the person or an admin does (W-G3) and a message to copy for an admin.
func (g *gce) check(p *Provider) (map[string]any, error) {
	out := map[string]any{"project": g.project, "state": "connected", "createProven": false}
	calls := []struct{ address, doing string }{
		{g.compute + "/zones/" + url.PathEscape(g.zone) + "/machineTypes?maxResults=1", "reading the zone's machine types"},
		{g.compute + "/aggregated/instances?maxResults=1", "listing the project's VMs"},
	}
	for _, c := range calls {
		var ignored map[string]any
		err := g.get(p, c.address, g.auth, c.doing, &ignored)
		if err == nil {
			continue
		}
		var f Failure
		ok := errors.As(err, &f)
		code := GoogleRefusalCode(err.Error())
		if !ok || code == "" {
			if ok && f.Status == http.StatusNotFound {
				out["state"], out["reason"] = "not_found", "Google has no project "+g.project+", or this connection can't see it."
				out["action"] = "Check the project's ID, or choose another project."
				return out, nil
			}
			return nil, err
		}
		g.refusedCheck(out, code, f.Reason)
		return out, nil
	}
	out["computeOn"], out["canList"] = true, true
	out["reason"] = "Compute Engine is on in " + g.project + ", and this connection can see its VMs. Making a VM is checked at the first make."
	return out, nil
}

// refusedCheck fills a check's answer for a refusal's state: the words, the action, the
// page to open and the message for an admin.
func (g *gce) refusedCheck(out map[string]any, code, said string) {
	project := g.project
	out["state"], out["said"] = code, said
	switch code {
	case "api_disabled":
		page := "https://console.cloud.google.com/apis/library/compute.googleapis.com?project=" + url.QueryEscape(project)
		out["reason"] = "Compute Engine is not turned on in “" + project + "”."
		out["action"] = "Turn It On in Google Cloud, then Check Again."
		out["page"] = page
		out["message"] = "Please turn on the Compute Engine API in the Google Cloud project " + project +
			", so Agent Loops can make and run VMs there: " + page
	case "permission_denied":
		out["computeOn"] = true
		permission := ""
		if m := gceRequiredPermission.FindStringSubmatch(said); m != nil {
			permission = m[1]
			out["permission"] = permission
		}
		out["reason"] = "You can see this project but cannot make VMs."
		out["action"] = "Ask an admin for the role “Compute Instance Admin (v1)” on " + project + ", then Check Again."
		out["page"] = "https://console.cloud.google.com/iam-admin/iam?project=" + url.QueryEscape(project)
		message := "Please give the account that Agent Loops connects with the role Compute Instance Admin (v1) " +
			"(roles/compute.instanceAdmin.v1) on the Google Cloud project " + project + ", so it can make and run VMs there."
		if permission != "" {
			message += " Google said it is missing the permission " + permission + "."
		}
		out["message"] = message
	case "billing_disabled":
		page := "https://console.cloud.google.com/billing/linkedaccount?project=" + url.QueryEscape(project)
		out["reason"] = "This project has no billing account."
		out["action"] = "Open Billing and link a billing account to " + project + ", then Check Again."
		out["page"] = page
		out["message"] = "Please link a billing account to the Google Cloud project " + project +
			", so Agent Loops can make VMs there: " + page
	case "scope_missing":
		out["reason"] = "This connection may not use Compute Engine."
		out["action"] = "Reconnect, and allow Compute Engine."
		if g.auth.Attached {
			out["action"] = "An admin stops the VM that carries this provider, sets its access scopes to allow Compute Engine, and starts it again."
		}
	case "disconnected":
		out["reason"] = "Google stopped the connection. Reconnect to start and stop its VMs."
		out["action"] = "Reconnect."
	}
}

// choices is the New Machine form from the project (workspace_options): its zones that
// are up, the provider's zone the default and the rest nearest first, and the recommended
// machine types, each with its size, the zones that have it, and a price where the
// shipped table has one. The project is not in it: it is on the provider (spec §5).
func (g *gce) choices(p *Provider) (map[string]any, error) {
	var zones struct {
		Items []struct {
			Name   string `json:"name"`
			Status string `json:"status"`
		} `json:"items"`
	}
	if err := g.get(p, g.compute+"/zones", g.auth, "reading the project's zones", &zones); err != nil {
		return nil, err
	}
	up := map[string]bool{}
	var names []string
	for _, z := range zones.Items {
		if z.Name != "" && z.Status == "UP" {
			up[z.Name] = true
			names = append(names, z.Name)
		}
	}
	if len(names) == 0 {
		return nil, Failure{Reason: "Google lists no zone that is up in " + g.project + "."}
	}
	gceNearestFirst(names)
	chosen := names[0]
	if up[g.zone] {
		chosen = g.zone
		names = append([]string{g.zone}, removed(names, g.zone)...)
	}
	types, err := g.machineTypes(p, up)
	if err != nil {
		return nil, err
	}
	zoneEnum, zoneTitles := []any{}, map[string]any{}
	for _, z := range names {
		zoneEnum = append(zoneEnum, z)
		zoneTitles[z] = gceZoneTitle(z)
	}
	typeEnum, titles, costs, sizes := []any{}, map[string]any{}, map[string]any{}, map[string]any{}
	recommended := ""
	for _, name := range gceRecommended {
		t, ok := types[name]
		if !ok {
			continue
		}
		typeEnum = append(typeEnum, name)
		titles[name] = t.title()
		where := make([]any, len(t.zones))
		for i, z := range t.zones {
			where[i] = z
		}
		size := map[string]any{"vcpus": t.vcpus, "memoryMB": t.memory, "zones": where}
		if monthly, ok := gceMonthly(name); ok {
			costs[name] = fmt.Sprintf("about $%d/month", monthly)
			size["priceMonthly"] = monthly
		}
		sizes[name] = size
		if recommended == "" && contains(t.zones, chosen) || name == gceRecommendedType && contains(t.zones, chosen) {
			recommended = name
		}
	}
	if len(typeEnum) == 0 {
		return nil, Failure{Reason: "Google lists none of the recommended machine types in " + g.project + "."}
	}
	if recommended == "" {
		recommended, _ = typeEnum[0].(string)
	}
	disk := fmt.Sprintf("about $%d/month", int(math.Round(gceDiskMonthly*20)))
	description := "Google charges for the VM while it runs, and for its disk (" + disk + ") while it exists. Delete it to stop. " + GCEPricesDated
	if cost, ok := costs[recommended].(string); ok {
		description = "Google charges " + cost + " while the VM runs, and the disk (" + disk + ") while it exists. Delete it to stop. " + GCEPricesDated
	}
	return map[string]any{"type": "object", "properties": map[string]any{
		"zone": map[string]any{"type": "string", "title": "Zone", "enum": zoneEnum, "default": chosen, "x-titles": zoneTitles,
			"description": "Where Google makes the VM: the provider's zone, then the nearest."},
		"machineType": map[string]any{"type": "string", "title": "Machine", "enum": typeEnum, "default": recommended,
			"x-titles": titles, "x-costs": costs, "x-sizes": sizes, "x-recommended": recommended, "x-prices": GCEPricesDated,
			"description": description},
		"image":      gceText("Image", gceImage, "An image with systemd, such as "+gceImage+"."),
		"diskSizeGb": gceText("Disk (GB)", gceDisk, "The boot disk's size."),
	}}, nil
}

func gceText(title, value, description string) map[string]any {
	return map[string]any{"type": "string", "title": title, "default": value, "description": description}
}

func removed(list []string, item string) []string {
	out := make([]string, 0, len(list))
	for _, s := range list {
		if s != item {
			out = append(out, s)
		}
	}
	return out
}

// machineTypes reads the recommended machine types in each zone that is up, from the
// aggregated list, a few pages at most. It keeps them, to say what a make made.
func (g *gce) machineTypes(p *Provider, up map[string]bool) (map[string]gceType, error) {
	filter := url.QueryEscape(`name eq "` + strings.Join(gceRecommended, "|") + `"`)
	types := map[string]gceType{}
	token := ""
	for range gceTypePages {
		address := g.compute + "/aggregated/machineTypes?maxResults=500&filter=" + filter
		if token != "" {
			address += "&pageToken=" + url.QueryEscape(token)
		}
		var page struct {
			Items map[string]struct {
				MachineTypes []struct {
					Name       string          `json:"name"`
					CPUs       int             `json:"guestCpus"`
					Memory     int             `json:"memoryMb"`
					Zone       string          `json:"zone"`
					Deprecated json.RawMessage `json:"deprecated"`
				} `json:"machineTypes"`
			} `json:"items"`
			Next string `json:"nextPageToken"`
		}
		if err := g.get(p, address, g.auth, "reading the machine types", &page); err != nil {
			return nil, err
		}
		for key, scoped := range page.Items {
			for _, m := range scoped.MachineTypes {
				zone := lastSegment(m.Zone)
				if zone == "" {
					zone = lastSegment(key)
				}
				if !up[zone] || len(m.Deprecated) > 0 || !contains(gceRecommended, m.Name) {
					continue
				}
				t := types[m.Name]
				t.name, t.vcpus, t.memory = m.Name, m.CPUs, m.Memory
				t.zones = append(t.zones, zone)
				types[m.Name] = t
			}
		}
		if page.Next == "" {
			break
		}
		token = page.Next
	}
	for name, t := range types {
		gceNearestFirst(t.zones)
		types[name] = t
	}
	g.mu.Lock()
	g.types = types
	g.mu.Unlock()
	return types, nil
}

// gceNameOK is a Compute Engine zone's or machine type's name.
var gceNameOK = regexp.MustCompile(`^[a-z][a-z0-9-]{0,62}$`)

// prepare is a make's first step: the zone and machine type checked, and the insert's
// requestId, the one kept for this name and zone when a try before it did not finish, else
// a new one, kept (spec §6).
func (g *gce) prepare(_ *Provider, request *Request, values map[string]string) (*Request, []string, error) {
	if values["zone"] == "" {
		values["zone"] = g.zone
	}
	if !gceNameOK.MatchString(values["zone"]) {
		return nil, nil, Failure{Reason: "Choose a zone, such as " + g.zone + ". " + gceNotMade}
	}
	if !gceNameOK.MatchString(values["machineType"]) {
		return nil, nil, Failure{Reason: "Choose a machine type, such as " + gceRecommendedType + ". " + gceNotMade}
	}
	values["requestId"] = g.requestFor(values["zone"] + "/" + values["name"])
	// The startup script runs this first boot once; Re-run gives the VM another (#9934).
	values["firstBootId"] = firstBootID(values["firstBoot"])
	return request, nil, nil
}

// requestFor is the requestId kept for key, or a new one, kept: at most 20, each for an hour.
func (g *gce) requestFor(key string) string {
	g.mu.Lock()
	defer g.mu.Unlock()
	now := time.Now()
	if g.requests == nil {
		g.requests = map[string]gceRequest{}
	}
	for k, r := range g.requests {
		if now.Sub(r.at) >= gceRequestFor {
			delete(g.requests, k)
		}
	}
	if kept, ok := g.requests[key]; ok {
		return kept.id
	}
	for len(g.requests) >= gceRequestsMost {
		oldest := ""
		for k, r := range g.requests {
			if oldest == "" || r.at.Before(g.requests[oldest].at) {
				oldest = k
			}
		}
		delete(g.requests, oldest)
	}
	id := uuid.NewString()
	g.requests[key] = gceRequest{id: id, at: now}
	return id
}

// forget drops the requestId kept for a make's name and zone: the make is over.
func (g *gce) forget(values map[string]string) {
	g.mu.Lock()
	defer g.mu.Unlock()
	delete(g.requests, values["zone"]+"/"+values["name"])
}

// made says what a make asked for, with the machine type as last read.
func (g *gce) made(values map[string]string) string {
	g.mu.Lock()
	t, ok := g.types[values["machineType"]]
	g.mu.Unlock()
	what := values["machineType"]
	if ok {
		what = t.title()
	}
	return "Asked Google for VM " + values["name"] + " (" + gceZoneTitle(values["zone"]) + ", " + what + ")."
}

// gceOperation is an insert's operation, as Compute Engine gives it.
type gceOperation struct {
	Name   string `json:"name"`
	Status string `json:"status"`
	Error  *struct {
		Errors []struct {
			Code    string `json:"code"`
			Message string `json:"message"`
		} `json:"errors"`
	} `json:"error"`
}

// settle waits a short time for the insert's operation (zoneOperations.wait), so a refusal
// that comes only in the operation, such as a zone with no room, is said now and its
// requestId dropped. An operation still running, or a wait that fails, leaves the make as
// accepted: the list says the rest.
func (g *gce) settle(p *Provider, answer []byte, values map[string]string) error {
	var op gceOperation
	// An answer that is not an operation leaves the make as accepted.
	_ = json.Unmarshal(answer, &op)
	if op.Status != "DONE" && gceNameOK.MatchString(op.Name) {
		waited, ok := g.wait(p, op.Name, values)
		if !ok {
			return nil
		}
		op = waited
	}
	if op.Error == nil || len(op.Error.Errors) == 0 {
		g.asked(values, op.Name)
		return nil
	}
	g.forget(values)
	first := op.Error.Errors[0]
	f := g.refused(Failure{Reason: "Google didn't make " + values["name"] + ": " + first.Message + " (" + first.Code + ").",
		Status: http.StatusBadRequest}, values)
	f.Reason += " " + gceNotMade
	return f
}

// gceNotMade is said after a make that Google refused.
const gceNotMade = "No VM was made."

// wait is zoneOperations.wait on the insert's operation: Google answers when it is done, or
// after up to two minutes; false when the wait itself failed.
func (g *gce) wait(p *Provider, name string, values map[string]string) (gceOperation, bool) {
	var op gceOperation
	waited, err := p.call(&Request{Method: http.MethodPost, Google: g.auth,
		URL: g.compute + "/zones/" + url.PathEscape(values["zone"]) + "/operations/" + url.PathEscape(name) + "/wait"},
		nil, p.Timing.Quick, "waiting for Google to make "+values["name"])
	if err != nil || json.Unmarshal(waited, &op) != nil {
		return gceOperation{}, false
	}
	return op, true
}

// refused is a create's refusal in words that say what to choose instead (spec §6): a name
// that a VM not of this provider has, a used-up quota, a zone with no room.
func (g *gce) refused(f Failure, values map[string]string) Failure {
	name, zone := values["name"], values["zone"]
	lower := strings.ToLower(f.Reason)
	switch {
	case strings.Contains(lower, "already exists") || strings.Contains(lower, "resource_already_exists"):
		f.Reason = "A VM called " + name + " already exists in " + zone + " (alreadyExists). Choose another name, such as " +
			nextName(name) + "."
	case strings.Contains(lower, "zone_resource_pool_exhausted") || strings.Contains(lower, "does not have enough resources"):
		f.Reason = "Google has no room for " + values["machineType"] + " in " + zone + " now (ZONE_RESOURCE_POOL_EXHAUSTED). " +
			"Choose another zone or machine type."
	case strings.Contains(lower, "quota") && (strings.Contains(lower, "exceeded") || strings.Contains(lower, "quota_exceeded")):
		f.Reason = "The project's quota in " + gceRegionOf(zone) + " is used up (QUOTA_EXCEEDED): " + strings.TrimSpace(f.Reason) +
			" Choose another zone, or ask for more quota in Google Cloud ▸ IAM & Admin ▸ Quotas."
	}
	return f
}

// nextName is a name to suggest after a clash: agents-1's is agents-2, devbox's devbox-2.
func nextName(name string) string {
	i := len(name)
	for i > 0 && name[i-1] >= '0' && name[i-1] <= '9' {
		i--
	}
	if i < len(name) && i > 0 && name[i-1] == '-' {
		if n, err := strconv.Atoi(name[i:]); err == nil {
			return name[:i] + strconv.Itoa(n+1)
		}
	}
	return name + "-2"
}
