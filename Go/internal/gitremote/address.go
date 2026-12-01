package gitremote

import (
	"net/url"
	"path/filepath"
	"strings"
	"unicode"
)

type Remote struct{ URL, Host, Path, FolderName string }

// ParseAddress reads an HTTPS or SSH address, or an SCP-style address.
func ParseAddress(raw string) (Remote, bool) {
	u := strings.TrimSpace(raw)
	if u == "" || strings.HasPrefix(u, "-") || strings.ContainsAny(u, " \t\n") {
		return Remote{}, false
	}
	var host, path string
	if rest, ok := strings.CutPrefix(u, "https://"); ok {
		host, path, _ = strings.Cut(rest, "/")
	} else if rest, ok := strings.CutPrefix(u, "ssh://"); ok {
		host, path, _ = strings.Cut(rest, "/")
	} else if h, p, ok := strings.Cut(u, ":"); ok && !strings.Contains(h, "/") {
		host, path = h, p
	} else {
		return Remote{}, false
	}
	if at := strings.LastIndex(host, "@"); at >= 0 {
		host = host[at+1:]
	}
	if c := strings.Index(host, ":"); c >= 0 && !strings.HasPrefix(u, "ssh://") {
		host = host[:c]
	}
	path = strings.Trim(path, "/")
	if host == "" || path == "" {
		return Remote{}, false
	}
	name := strings.TrimSuffix(filepath.Base(path), ".git")
	if name == "" || name == "." || name == ".." {
		return Remote{}, false
	}
	return Remote{URL: u, Host: strings.ToLower(host), Path: strings.ToLower(strings.TrimSuffix(path, ".git")), FolderName: name}, true
}

// ValidCloneURL checks the address a project can store and send to another machine.
func ValidCloneURL(raw string) bool {
	if _, ok := ParseAddress(raw); !ok || strings.ContainsAny(raw, "?#\\") ||
		strings.ContainsFunc(raw, func(c rune) bool { return unicode.IsSpace(c) || unicode.IsControl(c) }) {
		return false
	}
	if scheme, _, ok := strings.Cut(raw, "://"); ok {
		u, err := url.Parse(raw)
		return err == nil && (scheme == "https" || scheme == "ssh") && u.User == nil && u.Hostname() != ""
	}
	host, path, _ := strings.Cut(raw, ":")
	// A double colon selects a git remote helper. An SCP host has no user here.
	return !strings.HasPrefix(path, ":") && !strings.HasPrefix(host, "-") &&
		!strings.ContainsAny(host, "@%[]")
}
