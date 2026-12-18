package workspacecommands

import (
	"fmt"
	"net/http"
	"net/netip"
	"net/url"
	"strconv"
	"strings"
	"sync"
	"time"
)

const (
	doPoolsPath      = "/v2/droplets/autoscale"
	doInventoryPages = 50
	doGroupCacheTime = 30 * time.Second
)

type doGroupReads struct {
	mu          sync.Mutex
	retryAt     time.Time
	refusal     Failure
	tags        map[string]string
	tagsUntil   time.Time
	inventories map[string]doInventory
}

type doInventory struct {
	until    time.Time
	droplets map[uint64]doDroplet
}

type doPool struct {
	ID     string
	Name   string
	Status string
	Config struct {
		Target *uint64 `json:"target_number_instances"`
		Min    *uint64 `json:"min_instances"`
		Max    *uint64 `json:"max_instances"`
	}
	Template *struct {
		Tags []string
	} `json:"droplet_template"`
}

type doMember struct {
	ID     uint64 `json:"droplet_id"`
	Status string
}

type doDroplet struct {
	ID       uint64
	Name     string
	Networks struct {
		V4 []struct {
			Type string
			IP   string `json:"ip_address"`
		}
	}
}

type doHistory struct {
	ID          string    `json:"history_event_id"`
	CreatedAt   time.Time `json:"created_at"`
	Current     *uint64   `json:"current_instance_count"`
	Desired     *uint64   `json:"desired_instance_count"`
	Reason      string
	Status      string
	ErrorReason string `json:"error_reason"`
}

type doPagination struct {
	Links struct {
		Pages struct{ Next string }
	}
	Meta struct{ Total *int }
}

func (p doPagination) next(page, count int, present bool) (string, error) {
	if !present || count > ListLimit {
		return "", incompleteDigitalOceanPage()
	}
	if p.Links.Pages.Next != "" {
		// Only use the next page number. Requests always use the configured API address.
		link, err := url.Parse(p.Links.Pages.Next)
		if err == nil && count > 0 && link.Query().Get("page") == strconv.Itoa(page+1) {
			return strconv.Itoa(page + 1), nil
		}
		return "", incompleteDigitalOceanPage()
	}
	if p.Meta.Total != nil && *p.Meta.Total > (page-1)*ListLimit+count {
		return "", incompleteDigitalOceanPage()
	}
	return "", nil
}

func incompleteDigitalOceanPage() Failure {
	return Failure{Reason: "DigitalOcean returned an incomplete list."}
}

func groupPage(key string, rows []any, next string) map[string]any {
	result := map[string]any{key: rows}
	if next != "" {
		result["next"] = next
	}
	return result
}

func (d *digitalOcean) groupCall(p *Provider, tool, id, cursor string) (map[string]any, error) {
	page := 1
	if cursor != "" {
		var err error
		page, err = strconv.Atoi(cursor)
		if err != nil || page < 1 || page > 1_000_000 || strconv.Itoa(page) != cursor {
			return nil, Failure{Reason: "The DigitalOcean page cursor is invalid."}
		}
	}
	deadline := time.Now().Add(p.Timing.Quick)
	d.groups.mu.Lock()
	defer d.groups.mu.Unlock()
	read := func(path string, out any) error { return d.readGroupData(p, deadline, path, out) }
	if tool == "groups_list" {
		return d.listGroups(p, read, page)
	}
	if id == "" || id == "." || id == ".." || strings.ContainsAny(id, "/\\") {
		return nil, Failure{Reason: "Give a DigitalOcean pool ID."}
	}
	path := doPoolsPath + "/" + url.PathEscape(id)
	if tool == "group_members" {
		return d.listMembers(p, read, id, path, page)
	}
	return listPoolHistory(read, path, page)
}

type doGroupReader func(path string, out any) error

func (d *digitalOcean) readGroupData(p *Provider, deadline time.Time, path string, out any) error {
	if time.Now().Before(d.groups.retryAt) {
		return d.groups.refusal
	}
	remaining := time.Until(deadline)
	if remaining <= 0 {
		return Failure{Reason: "Reading DigitalOcean's machine groups took too long.", Again: true}
	}
	err := d.getWithin(p, path, "reading DigitalOcean's machine groups", out, remaining)
	if failure, ok := err.(Failure); ok && failure.Status == http.StatusTooManyRequests {
		failure.Reason = "DigitalOcean's API rate limit was reached. Try again later. " + failure.Reason
		d.groups.retryAt = time.Now().Add(max(time.Second, failure.After))
		d.groups.refusal = failure
		return failure
	}
	return err
}

func digitalOceanPage(path, tag string, page int) string {
	query := url.Values{"per_page": {strconv.Itoa(ListLimit)}}
	if page > 1 {
		query.Set("page", strconv.Itoa(page))
	}
	if tag != "" {
		query.Set("tag_name", tag)
	}
	return path + "?" + query.Encode()
}

func (d *digitalOcean) listGroups(p *Provider, read doGroupReader, page int) (map[string]any, error) {
	var result struct {
		doPagination
		Pools []doPool `json:"autoscale_pools"`
	}
	if err := read(digitalOceanPage(doPoolsPath, "", page), &result); err != nil {
		return nil, err
	}
	next, err := result.next(page, len(result.Pools), result.Pools != nil)
	if err != nil {
		return nil, err
	}
	rows := make([]any, 0, len(result.Pools))
	seen := map[string]bool{}
	for _, pool := range result.Pools {
		if pool.ID == "" || pool.Name == "" || seen[pool.ID] {
			return nil, incompleteDigitalOceanPage()
		}
		seen[pool.ID] = true
		row := map[string]any{"id": pool.ID, "name": pool.Name, "state": p.Config.StateFor(pool.Status)}
		if pool.Status == "deleting" {
			row["state"] = Stopping
		}
		for key, number := range map[string]*uint64{"desired": pool.Config.Target, "min": pool.Config.Min, "max": pool.Config.Max} {
			if number != nil {
				row[key] = *number
			}
		}
		rows = append(rows, row)
	}
	for i := range result.Pools {
		d.rememberPool(&result.Pools[i])
	}
	return groupPage("groups", rows, next), nil
}

func (d *digitalOcean) rememberPool(pool *doPool) {
	if pool.Template == nil {
		return
	}
	if time.Now().After(d.groups.tagsUntil) || len(d.groups.tags) >= 2*ListLimit {
		d.groups.tags = map[string]string{}
		d.groups.tagsUntil = time.Now().Add(doGroupCacheTime)
	}
	tag := ""
	if len(pool.Template.Tags) > 0 {
		tag = pool.Template.Tags[0]
	}
	d.groups.tags[pool.ID] = tag
}

func (d *digitalOcean) poolTag(read doGroupReader, id, path string) (string, error) {
	if tag, ok := d.groups.tags[id]; ok && time.Now().Before(d.groups.tagsUntil) {
		return tag, nil
	}
	var result struct {
		Pool doPool `json:"autoscale_pool"`
	}
	if err := read(path, &result); err != nil {
		return "", err
	}
	if result.Pool.ID != id || result.Pool.Template == nil {
		return "", Failure{Reason: "DigitalOcean did not return the pool's Droplet template."}
	}
	d.rememberPool(&result.Pool)
	return d.groups.tags[id], nil
}

func (d *digitalOcean) listMembers(p *Provider, read doGroupReader, id, path string, page int) (map[string]any, error) {
	var result struct {
		doPagination
		Members []doMember `json:"droplets"`
	}
	if err := read(digitalOceanPage(path+"/members", "", page), &result); err != nil {
		return nil, err
	}
	next, err := result.next(page, len(result.Members), result.Members != nil)
	if err != nil {
		return nil, err
	}
	rows := make([]any, 0, len(result.Members))
	seen := map[uint64]bool{}
	for _, member := range result.Members {
		if member.ID == 0 || seen[member.ID] {
			return nil, incompleteDigitalOceanPage()
		}
		seen[member.ID] = true
	}
	if len(seen) == 0 {
		return groupPage("members", rows, next), nil
	}
	if page > 3 || (page-1)*ListLimit+len(seen) > 500 || (result.Meta.Total != nil && *result.Meta.Total > 500) || (page == 3 && next != "") {
		return nil, Failure{Reason: "The DigitalOcean pool has more than 500 members."}
	}
	tag, err := d.poolTag(read, id, path)
	if err != nil {
		return nil, err
	}
	droplets, err := d.inventory(read, tag)
	if err != nil {
		return nil, err
	}
	for _, member := range result.Members {
		w := member.workspace(p, droplets[member.ID])
		rows = append(rows, w.JSON())
	}
	return groupPage("members", rows, next), nil
}

func (m doMember) workspace(p *Provider, droplet doDroplet) Workspace {
	id := strconv.FormatUint(m.ID, 10)
	state := p.Config.StateFor(m.Status)
	switch m.Status {
	case "provisioning":
		state = Starting
	case "deleting":
		state = Stopping
	}
	name := droplet.Name
	if name == "" {
		name = "Droplet " + id
	}
	workspace := Workspace{ID: id, Name: name, State: state}
	for _, network := range droplet.Networks.V4 {
		ip, err := netip.ParseAddr(network.IP)
		if network.Type == "public" && err == nil && ip.Is4() {
			workspace.Values = map[string]string{"ip": ip.String()}
			workspace.Commands = p.Config.Listing.Commands
			break
		}
	}
	return workspace
}

func (d *digitalOcean) inventory(read doGroupReader, tag string) (map[uint64]doDroplet, error) {
	if cached := d.groups.inventories[tag]; time.Now().Before(cached.until) {
		return cached.droplets, nil
	}
	droplets := map[uint64]doDroplet{}
	for page := 1; page <= doInventoryPages; page++ {
		var result struct {
			doPagination
			Droplets []doDroplet
		}
		if err := read(digitalOceanPage("/v2/droplets", tag, page), &result); err != nil {
			return nil, err
		}
		next, err := result.next(page, len(result.Droplets), result.Droplets != nil)
		if err != nil {
			return nil, err
		}
		for _, droplet := range result.Droplets {
			if droplet.ID == 0 || droplets[droplet.ID].ID != 0 {
				return nil, incompleteDigitalOceanPage()
			}
			droplets[droplet.ID] = droplet
		}
		if next == "" {
			// Keep the unfiltered inventory for other pools and the latest tagged read
			// for the following member page. A failed inventory never enters the cache.
			if d.groups.inventories == nil {
				d.groups.inventories = map[string]doInventory{}
			}
			if tag != "" {
				for oldTag := range d.groups.inventories {
					if oldTag != "" {
						delete(d.groups.inventories, oldTag)
					}
				}
			}
			d.groups.inventories[tag] = doInventory{time.Now().Add(doGroupCacheTime), droplets}
			return droplets, nil
		}
	}
	return nil, Failure{Reason: fmt.Sprintf("DigitalOcean lists more than %d pages of Droplets.", doInventoryPages)}
}

func listPoolHistory(read doGroupReader, path string, page int) (map[string]any, error) {
	var result struct {
		doPagination
		History []doHistory
	}
	if err := read(digitalOceanPage(path+"/history", "", page), &result); err != nil {
		return nil, err
	}
	next, err := result.next(page, len(result.History), result.History != nil)
	if err != nil {
		return nil, err
	}
	rows := make([]any, 0, len(result.History))
	for _, event := range result.History {
		if event.ID == "" || event.CreatedAt.IsZero() || event.Current == nil || event.Desired == nil {
			return nil, incompleteDigitalOceanPage()
		}
		row := map[string]any{"id": event.ID, "at": event.CreatedAt, "current": *event.Current,
			"desired": *event.Desired, "reason": event.Reason, "state": event.Status}
		if event.ErrorReason != "" {
			row["error"] = event.ErrorReason
		}
		rows = append(rows, row)
	}
	return groupPage("history", rows, next), nil
}
