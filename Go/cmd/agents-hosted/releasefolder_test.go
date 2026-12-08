package main

import (
	"os"
	"strings"
	"testing"

	"go.yaml.in/yaml/v3"
)

// An account's control plane started as deploy/compose.hosted.yaml starts the service
// keeps release files where that file says, in the data volume (#8835).
func TestHostedComposeGivesEachCopyAReleaseFolder(t *testing.T) {
	folder := hostedComposeReleaseFolder(t)
	t.Setenv("AGENTS_CONTROL_RELEASES", folder)
	cfg, err := hostedConfig("file:///data/store", nil, func(string) {})
	if err != nil {
		t.Fatal(err)
	}
	if cfg.ReleaseFolder != folder {
		t.Fatalf("ReleaseFolder = %q, want %q", cfg.ReleaseFolder, folder)
	}
}

func hostedComposeReleaseFolder(t *testing.T) string {
	t.Helper()
	const path = "../../../deploy/compose.hosted.yaml"
	b, err := os.ReadFile(path) //nolint:gosec // G304: a compose file in this repository
	if err != nil {
		t.Fatal(err)
	}
	var file struct {
		Services map[string]struct {
			Environment map[string]string `yaml:"environment"`
			Volumes     []string          `yaml:"volumes"`
		} `yaml:"services"`
	}
	if err := yaml.Unmarshal(b, &file); err != nil {
		t.Fatal(err)
	}
	svc, ok := file.Services["hosted"]
	if !ok {
		t.Fatal("compose.hosted.yaml has no hosted service")
	}
	folder := svc.Environment["AGENTS_CONTROL_RELEASES"]
	if folder == "" || !strings.HasPrefix(folder, "/data/") {
		t.Fatalf("AGENTS_CONTROL_RELEASES = %q", folder)
	}
	for _, v := range svc.Volumes {
		if v == "data:/data" || strings.HasPrefix(v, "data:/data:") {
			return folder
		}
	}
	t.Fatal("hosted does not mount the data volume at /data")
	return ""
}
