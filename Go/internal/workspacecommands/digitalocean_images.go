package workspacecommands

import (
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"net/http"
	"os"
	"regexp"
	"sort"
	"strconv"
	"strings"
	"time"
)

// Tested machine images on DigitalOcean (#9619, epic #9616, design approved in #9622): a
// private snapshot in the person's own account, made from a builder droplet that only ran the
// approved base set-up, and booted on a separate droplet before anything uses it. The control
// plane keeps the catalog and drives the steps; this file is the provider's half, one action a
// call of the workspace_image tool:
//
//   - build: make a builder droplet that runs ImageBuildScript and then powers itself off. It
//     has its own tag, so it is never listed as a workspace, and never joins.
//   - status: a builder's state (new, active, off), or that it is gone.
//   - snapshot: snapshot a builder that is off, by name.
//   - inventory: this account's image snapshots and builders, by name prefix and tag, so that
//     the control plane can find what a crash left behind.
//   - delete_image, delete_builder: remove one; one that is already gone is no failure.
//
// An image holds no identity, credentials, history or private code: the build runs before any
// join, sign-in or checkout, and removes what the OS made for the builder itself. A machine
// made from the image with verifyImage runs ImageCheckScript first, as root, before its first
// boot makes anything: any identity file older than this boot, any home directory, credential
// store, history or git repository, or a package list that differs from the build's, powers
// the droplet off, and the control plane fails the candidate (fail closed).

const (
	// ImageNamePrefix starts the name of every snapshot this makes.
	ImageNamePrefix = "agentloops-image-"
	// imageBuilderTag marks a builder droplet. It is not the provider's tag: a builder is no
	// workspace.
	imageBuilderTag = "agentloops-image-builder"
	// imageBuilderSize is the smallest Basic size: its 25 GB disk is the snapshot's minimum,
	// so every size can boot the image.
	imageBuilderSize = "s-1vcpu-1gb"
	// imageInventoryMost bounds one inventory read: the catalog keeps at most 20 a scope.
	imageInventoryMost = 200
)

var (
	imageName        = regexp.MustCompile(`^` + ImageNamePrefix + `[0-9a-z-]{1,60}$`)
	imageFingerprint = regexp.MustCompile(`^[0-9a-f]{64}$`)
	imageSlug        = regexp.MustCompile(`^[0-9a-z][0-9a-z.-]{0,63}$`)
	numericID        = regexp.MustCompile(`^[1-9][0-9]{0,19}$`)
)

// ImageBuildScript is a builder droplet's user data: the approved base set-up, then the
// clean-up that removes the builder's own identity, then power off. It must hold no "${":
// a request's strings are filled in. A failure leaves the droplet on, so it is never
// snapshotted, and the control plane deletes it when its build times out. It runs in
// cloud-init's final stage, so it never waits for cloud-init: that would wait for itself.
const ImageBuildScript = `#!/bin/sh
set -eu
export DEBIAN_FRONTEND=noninteractive NEEDRESTART_MODE=a
apt-get update -q
apt-get -yq -o Dpkg::Options::=--force-confdef -o Dpkg::Options::=--force-confold upgrade
apt-get -yq install git curl ca-certificates build-essential unzip jq
apt-get clean
mkdir -p /etc/agentloops
dpkg-query -W | cut -f1 | sort | sha256sum | cut -d' ' -f1 > /etc/agentloops/image-packages
echo "FINGERPRINT" > /etc/agentloops/image-fingerprint
passwd -l root
rm -f /etc/ssh/ssh_host_*
rm -rf /root/.ssh /root/.bash_history /root/.cache /root/.lesshst /home/* /tmp/* /var/tmp/*
journalctl --rotate >/dev/null 2>&1 || true
journalctl --vacuum-time=1s >/dev/null 2>&1 || true
cloud-init clean --logs --machine-id || { truncate -s 0 /etc/machine-id; rm -f /var/lib/dbus/machine-id; }
sync
poweroff
`

// ImageCheckScript runs first in the user data of a verifier made from a candidate image, as
// root, before the first boot makes the agents user. Each failure says why on the console and
// powers the droplet off. It must hold no "${".
const ImageCheckScript = `agents_image_fail() {
  echo "Agent Loops image check failed: $1" | tee /dev/console >&2
  sync
  poweroff
  exit 1
}
agents_image_check() {
  boot=$(awk '/^btime/ {print $2}' /proc/stat)
  [ -n "$boot" ] || agents_image_fail "no boot time"
  for f in /etc/machine-id /var/lib/dbus/machine-id /etc/ssh/ssh_host_*_key /root/.ssh/authorized_keys; do
    [ -e "$f" ] || continue
    [ "$(stat -L -c %Y "$f")" -ge "$boot" ] || agents_image_fail "$f is from the image"
  done
  for d in /home/*; do
    [ -e "$d" ] && agents_image_fail "home directory $d"
  done
  for p in /root/.bash_history /root/.git-credentials /root/.gitconfig /root/.config/gh /root/.docker/config.json \
    /root/.agents /root/.agents-server /root/.agents-secrets /root/.claude /root/.codex /var/lib/agents-first-boot; do
    [ -e "$p" ] && agents_image_fail "$p is in the image"
  done
  if find /root /srv /opt /var/lib /usr/local -xdev -name .git 2>/dev/null | grep -q .; then
    agents_image_fail "a git repository is in the image"
  fi
  if find /root /srv /opt /var/lib /usr/local -xdev \( -name id_rsa -o -name id_ecdsa -o -name id_ed25519 \) 2>/dev/null | grep -q .; then
    agents_image_fail "a private ssh key is in the image"
  fi
  [ -s /etc/agentloops/image-packages ] || agents_image_fail "no package manifest"
  [ "$(dpkg-query -W | cut -f1 | sort | sha256sum | cut -d' ' -f1)" = "$(cat /etc/agentloops/image-packages)" ] ||
    agents_image_fail "the packages differ from the build's manifest"
  echo "Agent Loops image check passed" | tee /dev/console >&2
}
agents_image_check
`

// ImageSetupDigest names the approved set-up: a new build script or check is a new image.
func ImageSetupDigest() string {
	sum := sha256.Sum256([]byte(ImageBuildScript + "\x00" + ImageCheckScript))
	return hex.EncodeToString(sum[:])
}

// image is the workspace_image tool on DigitalOcean.
func (d *digitalOcean) image(p *Provider, args map[string]any) (map[string]any, error) {
	action, _ := args["action"].(string)
	id, _ := args["id"].(string)
	switch action {
	case "build":
		return d.buildImage(p, args)
	case "status":
		return d.builderStatus(p, id)
	case "snapshot":
		name, _ := args["name"].(string)
		return d.snapshotBuilder(p, id, name)
	case "inventory":
		return d.imageInventory(p)
	case "delete_image":
		return d.deleteImage(p, id)
	case "delete_builder":
		return d.deleteBuilder(p, id)
	}
	return nil, Failure{Reason: "No image action is called " + action + "."}
}

// builderStatus is a builder's state (new, active, off), or that it is gone. A droplet
// without the builder tag is refused: no workspace is ever an image step's.
func (d *digitalOcean) builderStatus(p *Provider, id string) (map[string]any, error) {
	if !numericID.MatchString(id) {
		return nil, Failure{Reason: "A builder needs its Droplet ID."}
	}
	var out struct {
		Droplet struct {
			Status string   `json:"status"`
			Tags   []string `json:"tags"`
		} `json:"droplet"`
	}
	err := d.get(p, "/v2/droplets/"+id, "reading the image builder", &out)
	var refused Failure
	if errors.As(err, &refused) && refused.Status == http.StatusNotFound {
		return map[string]any{"exists": false}, nil
	}
	if err != nil {
		return nil, err
	}
	if !contains(out.Droplet.Tags, imageBuilderTag) {
		return nil, Failure{Reason: "That droplet is not an image builder."}
	}
	return map[string]any{"exists": true, "state": out.Droplet.Status}, nil
}

// snapshotBuilder snapshots a builder that is off, by name.
func (d *digitalOcean) snapshotBuilder(p *Provider, id, name string) (map[string]any, error) {
	if !numericID.MatchString(id) || !imageName.MatchString(name) {
		return nil, Failure{Reason: "A snapshot needs the builder's Droplet ID and an image name."}
	}
	state, err := d.builderStatus(p, id)
	if err != nil {
		return nil, err
	}
	if state["exists"] != true || state["state"] != "off" {
		return nil, Failure{Reason: "The image builder is not off yet.", Again: true}
	}
	var out struct {
		Action struct {
			ID uint64 `json:"id"`
		} `json:"action"`
	}
	data, err := p.call(&Request{Method: http.MethodPost, URL: d.base + "/v2/droplets/" + id + "/actions",
		Headers: d.headers, Body: map[string]any{"type": "snapshot", "name": name}}, nil, p.Timing.Quick,
		"snapshotting the image builder")
	if err != nil {
		return nil, markerRefusal(err, "DigitalOcean needs image:create and droplet:update to make a snapshot.")
	}
	_ = json.Unmarshal(data, &out)
	return map[string]any{"action": strconv.FormatUint(out.Action.ID, 10)}, nil
}

// deleteImage deletes one of this account's Agent Loops snapshots, never another snapshot.
func (d *digitalOcean) deleteImage(p *Provider, id string) (map[string]any, error) {
	if !numericID.MatchString(id) {
		return nil, Failure{Reason: "Deleting an image needs its ID."}
	}
	var out struct {
		Snapshot struct {
			Name string `json:"name"`
		} `json:"snapshot"`
	}
	err := d.get(p, "/v2/snapshots/"+id, "reading the image", &out)
	var refused Failure
	if errors.As(err, &refused) && refused.Status == http.StatusNotFound {
		return map[string]any{"deleted": true}, nil
	}
	if err != nil {
		return nil, err
	}
	if !strings.HasPrefix(out.Snapshot.Name, ImageNamePrefix) {
		return nil, Failure{Reason: "That snapshot is not an Agent Loops image."}
	}
	return d.deleteGone(p, "/v2/snapshots/"+id, "deleting the image",
		"DigitalOcean needs image:delete to delete an image.")
}

// deleteBuilder deletes a builder, never another droplet.
func (d *digitalOcean) deleteBuilder(p *Provider, id string) (map[string]any, error) {
	state, err := d.builderStatus(p, id)
	if err != nil {
		return nil, err
	}
	if state["exists"] != true {
		return map[string]any{"deleted": true}, nil
	}
	return d.deleteGone(p, "/v2/droplets/"+id, "deleting the image builder",
		"DigitalOcean needs droplet:delete to delete the image builder.")
}

func (d *digitalOcean) deleteGone(p *Provider, path, doing, refusedWords string) (map[string]any, error) {
	_, err := p.call(&Request{Method: http.MethodDelete, URL: d.base + path, Headers: d.headers}, nil, p.Timing.Quick, doing)
	var refused Failure
	if errors.As(err, &refused) && refused.Status == http.StatusNotFound {
		err = nil
	}
	if err != nil {
		return nil, markerRefusal(err, refusedWords)
	}
	return map[string]any{"deleted": true}, nil
}

// buildImage makes a builder droplet: the smallest size, the base image, the builder tag, the
// Dragon Rider key (so DigitalOcean sets no root password), and ImageBuildScript.
func (d *digitalOcean) buildImage(p *Provider, args map[string]any) (map[string]any, error) {
	name, _ := args["name"].(string)
	region, _ := args["region"].(string)
	base, _ := args["base"].(string)
	fingerprint, _ := args["fingerprint"].(string)
	if base == "" {
		base = digitalOceanImage
	}
	if !imageName.MatchString(name) || !imageSlug.MatchString(region) || !imageSlug.MatchString(base) ||
		!imageFingerprint.MatchString(fingerprint) {
		return nil, Failure{Reason: "A build needs an image name, a region, a base image and a fingerprint."}
	}
	if missing := missingImageScopes(p); missing != "" {
		return nil, Failure{Reason: "Reconnect DigitalOcean to allow tested images: the connection has no " + missing + ".",
			Status: http.StatusForbidden}
	}
	request := &Request{Method: http.MethodPost, URL: d.base + "/v2/droplets", Headers: d.headers,
		Body: map[string]any{"name": name, "region": region, "size": imageBuilderSize, "image": base,
			"tags":      []any{imageBuilderTag},
			"user_data": strings.Replace(ImageBuildScript, "FINGERPRINT", fingerprint, 1)}}
	request, said, err := d.prepare(p, request, map[string]string{})
	if err != nil {
		return nil, err
	}
	data, err := p.call(request, nil, p.Timing.Quick, "making the image builder")
	if err != nil {
		return nil, err
	}
	id := createdDropletID(data)
	if id == "" {
		return nil, Failure{Reason: "DigitalOcean accepted the image builder but did not return its Droplet ID."}
	}
	out := map[string]any{"id": id, "size": imageBuilderSize}
	if len(said) > 0 {
		out["said"] = strings.Join(said, " ")
	}
	return out, nil
}

// imageInventory is the account's image snapshots and builders, by prefix and tag.
func (d *digitalOcean) imageInventory(p *Provider) (map[string]any, error) {
	var snapshots struct {
		Snapshots []struct {
			ID            string   `json:"id"`
			Name          string   `json:"name"`
			CreatedAt     string   `json:"created_at"`
			Regions       []string `json:"regions"`
			MinDiskSize   int      `json:"min_disk_size"`
			SizeGigabytes float64  `json:"size_gigabytes"`
		} `json:"snapshots"`
	}
	if err := d.get(p, "/v2/snapshots?resource_type=droplet&per_page=200", "reading the account's images", &snapshots); err != nil {
		return nil, err
	}
	images := []any{}
	for _, s := range snapshots.Snapshots {
		if !strings.HasPrefix(s.Name, ImageNamePrefix) || len(images) >= imageInventoryMost {
			continue
		}
		regions := make([]any, len(s.Regions))
		for i, r := range s.Regions {
			regions[i] = r
		}
		image := map[string]any{"id": s.ID, "name": s.Name, "regions": regions, "minDiskGB": s.MinDiskSize,
			"sizeGB": s.SizeGigabytes}
		if at, err := time.Parse(time.RFC3339, s.CreatedAt); err == nil {
			image["createdAt"] = at.UTC().Format(time.RFC3339)
		}
		images = append(images, image)
	}
	var droplets struct {
		Droplets []struct {
			ID     uint64 `json:"id"`
			Name   string `json:"name"`
			Status string `json:"status"`
		} `json:"droplets"`
	}
	if err := d.get(p, "/v2/droplets?per_page=200&tag_name="+imageBuilderTag, "reading the image builders", &droplets); err != nil {
		return nil, err
	}
	builders := []any{}
	for _, b := range droplets.Droplets {
		builders = append(builders, map[string]any{"id": strconv.FormatUint(b.ID, 10), "name": b.Name, "state": b.Status})
	}
	sort.Slice(images, func(i, j int) bool {
		return images[i].(map[string]any)["name"].(string) < images[j].(map[string]any)["name"].(string)
	})
	return map[string]any{"images": images, "builders": builders}, nil
}

// imageCreate readies a create from a tested image: a numeric image is the snapshot's ID, which
// DigitalOcean takes as a number, and verifyImage puts ImageCheckScript first in the user data.
func imageCreate(request *Request, values map[string]string) *Request {
	values["imageCheck"] = ""
	if values["verifyImage"] == "true" {
		values["imageCheck"] = ImageCheckScript
	}
	body, ok := request.Body.(map[string]any)
	if !ok || !numericID.MatchString(values["image"]) || body["image"] != "${image}" {
		return request
	}
	copied := *request
	typed := make(map[string]any, len(body))
	for k, v := range body {
		typed[k] = v
	}
	typed["image"] = json.Number(values["image"])
	copied.Body = typed
	return &copied
}

// DigitalOceanScopeSecret keeps an OAuth connection's scopes (provideroauth). A token pasted by
// hand has none, and is asked as it is.
const DigitalOceanScopeSecret = "DIGITALOCEAN_OAUTH_SCOPE"

// missingImageScopes are the image scopes an OAuth connection lacks, so a build makes no
// builder that could never be snapshotted.
func missingImageScopes(p *Provider) string {
	lookup := p.Env
	if lookup == nil {
		lookup = os.LookupEnv
	}
	granted, ok := lookup(DigitalOceanScopeSecret)
	if !ok || strings.TrimSpace(granted) == "" {
		return ""
	}
	var missing []string
	for _, need := range []string{"image:create", "image:delete"} {
		if !contains(strings.Fields(granted), need) {
			missing = append(missing, need)
		}
	}
	return strings.Join(missing, " or ")
}
