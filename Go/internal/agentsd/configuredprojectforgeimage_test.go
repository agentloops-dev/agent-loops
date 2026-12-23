package agentsd

import (
	"bytes"
	"encoding/base64"
	"net/http"
	"os"
	"path/filepath"
	"testing"
	"time"

	"github.com/agentloops-dev/agent-loops/Go/internal/connections"
	"github.com/agentloops-dev/agent-loops/Go/wire"
)

func projectImageCall(t *testing.T, definition *wire.ProjectConnectorDefinition, u string) *wire.ForgeProjectExecute {
	t.Helper()
	return &wire.ForgeProjectExecute{Project: "p1", Repository: "group/repo", Operation: wire.CallForgeImage.Name,
		Person: new("alex"), Target: &wire.ConnectorActionTarget{Provider: definition.Kind, Account: "topic", Container: "group/repo"},
		Request: mustRaw(wire.ForgeImageRequest{URL: u})}
}

// #10319: a project's GitLab, Forgejo or Bitbucket connector reads an image with the connector's own
// token, not the machine's sign-in; a redirect to a signed host carries no token; a host of another
// forge, or the machine's own GitLab, is not read through the project.
func TestProjectForgeImageUsesTheConnectorsToken(t *testing.T) {
	t.Parallel()

	d, _, _, file := forgeDaemon(t)
	const secret = "0123456789abcdef0123456789abcdef"
	const uuid = "01234567-89ab-cdef-0123-456789abcdef"
	api := "https://gitlab.acme.test/api/v4/projects/group%2Frepo/uploads/" + secret + "/a.png"
	attachment := "https://forge.acme.test/group/repo/attachments/" + uuid
	upload := "https://bbuseruploads.s3.amazonaws.com/x/a.png?sig=1"
	page := "https://bitbucket.org/repo/abc/images/a.png"
	// The answers are functions that make a response when asked: nothing is open to close here.
	web := &fakeImageWeb{answers: map[string]func() *http.Response{ //nolint:bodyclose
		api:        imageAnswer("image/png", pngBytes), //nolint:bodyclose
		attachment: imageAnswer("image/png", pngBytes), //nolint:bodyclose
		page:       redirectTo(upload),                 //nolint:bodyclose
		upload:     imageAnswer("image/png", pngBytes), //nolint:bodyclose
	}}
	d.forgeImageTransport = web
	must(t, file.Put(connections.Connection{Provider: connections.GitLab, Login: "kim", Access: "machine-secret", URL: "https://gitlab.acme.test/",
		AccessExpiresAt: time.Now().Add(time.Hour), ConnectedAt: time.Now()}))
	secrets := filepath.Join(d.personalHome(), ".agents-secrets")
	must(t, os.MkdirAll(secrets, 0o700))
	must(t, os.WriteFile(filepath.Join(secrets, "secrets.env"), []byte("PROJECT_TOKEN=project-secret\nPROJECT_EMAIL=kim@example.test\n"), 0o600))

	gitlab := &wire.ProjectConnectorDefinition{Kind: "gitlab", Endpoint: "group/repo", Server: new("https://gitlab.acme.test"), UserSecret: "PROJECT_TOKEN"}
	image, err := d.configuredProjectForgeImage(t.Context(), gitlab, projectImageCall(t, gitlab, "https://gitlab.acme.test/group/repo/uploads/"+secret+"/a.png"))
	if err != nil || !bytes.Equal(image.Data, pngBytes) {
		t.Fatalf("gitlab image: %d bytes, %v", len(image.Data), err)
	}
	if asked := web.requests(); len(asked) != 1 || asked[0] != api+" auth=Bearer project-secret" {
		t.Fatalf("gitlab asked %q", asked)
	}

	forgejo := &wire.ProjectConnectorDefinition{Kind: "forgejo", Endpoint: "group/repo", Server: new("https://forge.acme.test"), UserSecret: "PROJECT_TOKEN"}
	if _, err := d.configuredProjectForgeImage(t.Context(), forgejo, projectImageCall(t, forgejo, attachment)); err != nil {
		t.Fatalf("forgejo image: %v", err)
	}
	if asked := web.requests(); asked[len(asked)-1] != attachment+" auth=token project-secret" {
		t.Fatalf("forgejo asked %q", asked)
	}

	bitbucket := &wire.ProjectConnectorDefinition{Kind: "bitbucket", Endpoint: "ws/repo", UserSecret: "PROJECT_TOKEN", IdentitySecret: new("PROJECT_EMAIL")}
	if _, err := d.configuredProjectForgeImage(t.Context(), bitbucket, projectImageCall(t, bitbucket, page)); err != nil {
		t.Fatalf("bitbucket image: %v", err)
	}
	basic := "Basic " + base64.StdEncoding.EncodeToString([]byte("kim@example.test:project-secret"))
	if asked := web.requests(); asked[len(asked)-2] != page+" auth="+basic || asked[len(asked)-1] != upload {
		t.Fatalf("bitbucket asked %q", asked)
	}

	// The machine's own GitLab root is not the project's: nothing is asked of it.
	before := len(web.requests())
	other := &wire.ProjectConnectorDefinition{Kind: "gitlab", Endpoint: "group/repo", Server: new("https://other.acme.test"), UserSecret: "PROJECT_TOKEN"}
	if _, err := d.configuredProjectForgeImage(t.Context(), other, projectImageCall(t, other,
		"https://gitlab.acme.test/group/repo/uploads/"+secret+"/a.png")); err == nil || len(web.requests()) != before {
		t.Fatalf("read the machine's GitLab through another project's connector: %v", err)
	}
	// A connector whose secret this machine lacks reads nothing.
	lacking := &wire.ProjectConnectorDefinition{Kind: "gitlab", Endpoint: "group/repo", UserSecret: "NO_SUCH_SECRET"}
	if _, err := d.configuredProjectForgeImage(t.Context(), lacking, projectImageCall(t, lacking, "https://gitlab.com/uploads/-/system/user/avatar/7/a.png")); err == nil {
		t.Fatal("read an image with no credential")
	}
	// GitHub has no project image read.
	github := &wire.ProjectConnectorDefinition{Kind: "github", UserSecret: "PROJECT_TOKEN"}
	if _, err := d.configuredProjectForgeImage(t.Context(), github, projectImageCall(t, github, "https://github.com/user-attachments/assets/abc")); err == nil {
		t.Fatal("read a GitHub image through the project connector")
	}
}

func TestProjectForgeImageGrantScope(t *testing.T) {
	t.Parallel()
	for provider, want := range map[string]bool{"gitlab": true, "forgejo": true, "bitbucket": true, "azuredevops": false, "github": false, "linear": false} {
		action, ok := wire.ProjectForgeActionScope(provider, wire.CallForgeImage.Name, nil)
		if ok != want || action.Item != nil || action.Operation.Writes {
			t.Fatalf("%s: %+v, %v", provider, action, ok)
		}
	}
	if wire.GitHubActionToolName(wire.CallForgeImage.Name) != "read_image" {
		t.Fatal("tool name")
	}
}
