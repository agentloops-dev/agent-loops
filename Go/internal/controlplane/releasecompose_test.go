package controlplane

import (
	"io"
	"net/http"
	"net/http/httptest"
	"testing"

	"github.com/agentloops-dev/agent-loops/Go/internal/controllink"
	"github.com/agentloops-dev/agent-loops/Go/internal/controlplane/store"
)

// A control plane with a release folder serves SHA256SUMS. One with none answers 404,
// which is what the cloud compose files did before they set AGENTS_CONTROL_RELEASES
// (#8835). The folder here stands in for /data/releases, the data volume's path.
func TestAControlPlaneWithAReleaseFolderServesSums(t *testing.T) {
	const version = "0.20.0"
	const sums = "e3b0c44298fc1c149afbf4c8996fb92427ae41e4649b934ca495991b7852b855  Agent-Loops-0.20.0.zip\n"
	sig := releaseSig(t, "current", sums)
	down := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch r.URL.Path {
		case "/v" + version + "/SHA256SUMS":
			_, _ = io.WriteString(w, sums)
		case "/v" + version + "/SHA256SUMS.sig":
			_, _ = io.WriteString(w, sig)
		default:
			http.NotFound(w, r)
		}
	}))
	t.Cleanup(down.Close)

	with := startPlaneWith(t, store.NewMemory(), controllink.NewPrivateKey(), func(cfg *Config) {
		cfg.Version = "0.20.1-dev.50+g0f615183b"
		cfg.ReleaseVersion = version
		cfg.ReleaseFolder = t.TempDir()
		cfg.ReleaseSource = down.URL
	})
	if code, body := getText(t, with.url+"/v1/releases/VERSION"); code != http.StatusOK || body != version+"\n" {
		t.Fatalf("VERSION: %d %q", code, body)
	}
	if code, body := getText(t, with.url+"/v1/releases/"+version+"/SHA256SUMS"); code != http.StatusOK || body != sums {
		t.Fatalf("with a folder: %d %q", code, body)
	}
	if code, body := getText(t, with.url+"/v1/releases/"+version+"/SHA256SUMS.sig"); code != http.StatusOK || body != sig {
		t.Fatalf("signature: %d %q", code, body)
	}

	bare := startPlaneWith(t, store.NewMemory(), controllink.NewPrivateKey(), func(cfg *Config) {
		cfg.Version = version
	})
	if code, body := getText(t, bare.url+"/v1/releases/"+version+"/SHA256SUMS"); code != http.StatusNotFound {
		t.Fatalf("with no folder: %d %q", code, body)
	}
}

func getText(t *testing.T, url string) (int, string) {
	t.Helper()
	res, err := http.Get(url) //nolint:gosec // G107: the test's own control plane
	if err != nil {
		t.Fatal(err)
	}
	defer res.Body.Close()
	b, err := io.ReadAll(res.Body)
	if err != nil {
		t.Fatal(err)
	}
	return res.StatusCode, string(b)
}
