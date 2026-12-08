package main

import (
	"os"
	"strings"
	"testing"

	"go.yaml.in/yaml/v3"
)

// A control plane started as deploy/compose.public.yaml and compose.hosted.yaml start
// one has a release folder in the data volume (#8835). With the variable unset, and no
// --home, it has none.
func TestReleaseFolderComesFromTheComposeFiles(t *testing.T) {
	for _, c := range []struct{ file, service string }{
		{"../../../deploy/compose.public.yaml", "control"},
		{"../../../deploy/compose.hosted.yaml", "hosted"},
	} {
		t.Run(c.service, func(t *testing.T) {
			folder := composeReleaseFolder(t, c.file, c.service)
			t.Setenv("AGENTS_CONTROL_RELEASES", folder)
			if got := releaseFolder(); got != folder {
				t.Fatalf("releaseFolder() = %q, want %q", got, folder)
			}
		})
	}
	t.Run("none", func(t *testing.T) {
		t.Setenv("AGENTS_CONTROL_RELEASES", "")
		if got := releaseFolder(); got != "" {
			t.Fatalf("releaseFolder() = %q, want none", got)
		}
	})
}

// composeReleaseFolder is the AGENTS_CONTROL_RELEASES of service in a compose file, which
// has to be a folder of the data volume mounted at /data.
func composeReleaseFolder(t *testing.T, path, service string) string {
	t.Helper()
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
	svc, ok := file.Services[service]
	if !ok {
		t.Fatalf("%s has no %s service", path, service)
	}
	folder := svc.Environment["AGENTS_CONTROL_RELEASES"]
	if folder == "" {
		t.Fatalf("%s: %s sets no AGENTS_CONTROL_RELEASES", path, service)
	}
	if !strings.HasPrefix(folder, "/data/") {
		t.Fatalf("%s: %q is not in the data volume", path, folder)
	}
	for _, v := range svc.Volumes {
		if v == "data:/data" || strings.HasPrefix(v, "data:/data:") {
			return folder
		}
	}
	t.Fatalf("%s: %s does not mount the data volume at /data", path, service)
	return ""
}
