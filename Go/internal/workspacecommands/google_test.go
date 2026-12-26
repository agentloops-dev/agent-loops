package workspacecommands

// The Compute Engine preset (#1346) and Google's service-account sign-in, against a fake
// token endpoint and a fake Compute Engine API. No real account is reached.

import (
	"crypto"
	"crypto/rand"
	"crypto/rsa"
	"crypto/sha256"
	"crypto/x509"
	"encoding/base64"
	"encoding/json"
	"encoding/pem"
	"fmt"
	"io"
	"net/http"
	"net/http/httptest"
	"net/url"
	"os"
	"strconv"
	"strings"
	"sync"
	"testing"
	"time"
)

// fakeGoogle is a token endpoint and a Compute Engine zone's instances.
type fakeGoogle struct {
	mu        sync.Mutex
	public    *rsa.PublicKey
	tokens    int
	states    map[string]string
	requests  []string
	made      map[string]any
	badSigner bool
	// The metadata server of a Compute Engine VM (#9932): the tokens it gave, its access
	// scopes, and a refusal for each Compute Engine call.
	metadataTokens int
	scopes         string
	refuse         int
	refusal        string
	// The set-up calls (#9933): the zones of each VM, the requestIds an insert was sent
	// with and the operation each gave, an operation's error, and the projects.
	zones        map[string]string
	inserts      map[string]string
	opError      string
	projects     []string
	refuseFor    string
	foreign      map[string]bool
	unavailable  int
	requestIDs   []string
	projectsAuth string
	// The set-up after the insert (#9934): each VM's metadata items, its network interface's
	// address (none for no external address), and the restarts asked.
	metadataOf map[string][]any
	noAddress  map[string]bool
	restarts   []string
}

func (f *fakeGoogle) serve(t *testing.T) *httptest.Server {
	var s *httptest.Server
	s = httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		f.mu.Lock()
		defer f.mu.Unlock()
		body, _ := io.ReadAll(r.Body)
		if r.URL.Path == "/token" {
			form, _ := url.ParseQuery(string(body))
			parts := strings.Split(form.Get("assertion"), ".")
			if form.Get("grant_type") != "urn:ietf:params:oauth:grant-type:jwt-bearer" || len(parts) != 3 {
				w.WriteHeader(http.StatusBadRequest)
				return
			}
			signature, _ := base64.RawURLEncoding.DecodeString(parts[2])
			digest := sha256.Sum256([]byte(parts[0] + "." + parts[1]))
			claims, _ := base64.RawURLEncoding.DecodeString(parts[1])
			var said map[string]any
			_ = json.Unmarshal(claims, &said)
			if f.badSigner || rsa.VerifyPKCS1v15(f.public, crypto.SHA256, digest[:], signature) != nil ||
				said["iss"] != "walker@p.iam.gserviceaccount.com" || said["aud"] != s.URL+"/token" ||
				said["scope"] != "https://www.googleapis.com/auth/compute" && said["scope"] != googleProjectsScope {
				w.WriteHeader(http.StatusBadRequest)
				fmt.Fprint(w, `{"error":"invalid_grant","error_description":"Invalid JWT Signature."}`)
				return
			}
			f.tokens++
			if said["scope"] == googleProjectsScope {
				fmt.Fprint(w, `{"access_token":"ya29.projects","expires_in":3599,"token_type":"Bearer"}`)
				return
			}
			fmt.Fprint(w, `{"access_token":"ya29.fake","expires_in":3599,"token_type":"Bearer"}`)
			return
		}
		if f.answeredFirst(w, r) {
			return
		}
		if f.compute(w, r, body) {
			return
		}
		w.WriteHeader(http.StatusNotFound)
		fmt.Fprint(w, `{"error":{"code":404,"message":"The resource was not found"}}`)
	}))
	t.Cleanup(s.Close)
	return s
}

// answeredFirst answers the metadata server's asks, and keeps a Compute Engine ask, which
// it refuses when the test says (#9932). f.mu is held.
func (f *fakeGoogle) answeredFirst(w http.ResponseWriter, r *http.Request) bool {
	if strings.HasPrefix(r.URL.Path, "/computeMetadata/v1/") {
		f.metadata(w, r)
		return true
	}
	f.requests = append(f.requests, strings.TrimSpace(r.Method+" "+r.URL.RequestURI()))
	if f.refuse == 0 {
		return false
	}
	w.WriteHeader(f.refuse)
	fmt.Fprint(w, f.refusal)
	return true
}

// metadata answers as a Compute Engine VM's metadata server (#9932). f.mu is held.
func (f *fakeGoogle) metadata(w http.ResponseWriter, r *http.Request) {
	if r.Header.Get("Metadata-Flavor") != "Google" {
		w.WriteHeader(http.StatusForbidden)
		return
	}
	w.Header().Set("Metadata-Flavor", "Google")
	switch strings.TrimPrefix(r.URL.Path, "/computeMetadata/v1/") {
	case "instance/service-accounts/default/token":
		f.metadataTokens++
		fmt.Fprint(w, `{"access_token":"ya29.fake","expires_in":3599,"token_type":"Bearer"}`)
	case "instance/service-accounts/default/email":
		fmt.Fprint(w, "carrier@p.iam.gserviceaccount.com")
	case "project/project-id":
		fmt.Fprint(w, "p")
	case "instance/service-accounts/default/scopes":
		fmt.Fprint(w, f.scopes)
	default:
		w.WriteHeader(http.StatusNotFound)
	}
}

// gcpProvider is the preset's provider at a fake Google, with a key made for the test.
func gcpProvider(t *testing.T, f *fakeGoogle) (*Provider, string) {
	t.Helper()
	private, err := rsa.GenerateKey(rand.Reader, 2048)
	if err != nil {
		t.Fatal(err)
	}
	f.public = &private.PublicKey
	der, _ := x509.MarshalPKCS8PrivateKey(private)
	s := f.serve(t)
	key, _ := json.Marshal(map[string]string{"type": "service_account", "client_email": "walker@p.iam.gserviceaccount.com",
		"private_key": string(pem.EncodeToMemory(&pem.Block{Type: "PRIVATE KEY", Bytes: der})), "token_uri": s.URL + "/token"})
	p, _ := apiProvider(t, fmt.Sprintf(`{"preset":"gcp-compute-api","project":"p","zone":"us-west1-b","api":%q,"sshKeys":["ssh-ed25519 AAAA walk"]}`, s.URL),
		GoogleSecret, string(key))
	return p, string(key)
}

func TestComputeListsLabelledVMsWithATokenFromTheKey(t *testing.T) {
	f := &fakeGoogle{states: map[string]string{"vm-a": "TERMINATED", "vm-b": "RUNNING"}}
	p, _ := gcpProvider(t, f)
	all, err := p.List()
	if err != nil || len(all) != 2 {
		t.Fatalf("%v %+v", err, all)
	}
	for _, w := range all {
		if w.Name == "vm-a" && (w.State != Stopped || w.SSH() != nil) || w.Name == "vm-b" && (w.State != Running || *w.SSH() != "agents@203.0.113.20") {
			t.Errorf("%+v", w)
		}
	}
	if f.requests[0] != "GET /compute/v1/projects/p/aggregated/instances?filter=labels.agents%3A%2A" {
		t.Errorf("%s", f.requests[0])
	}
	// The token is kept: a second list asks for none.
	if _, err := p.List(); err != nil || f.tokens != 1 {
		t.Errorf("%v tokens %d", err, f.tokens)
	}
}

func TestComputeWithNoVMsListsNone(t *testing.T) {
	f := &fakeGoogle{states: map[string]string{}}
	p, _ := gcpProvider(t, f)
	if all, err := p.List(); err != nil || len(all) != 0 {
		t.Errorf("%v %+v", err, all)
	}
}

func TestComputeStartsStopsMakesAndDeletes(t *testing.T) {
	f := &fakeGoogle{states: map[string]string{"vm-a": "TERMINATED"}}
	p, _ := gcpProvider(t, f)
	if w, err := p.Start("vm-a"); err != nil || w.State != Running {
		t.Fatalf("%v %+v", err, w)
	}
	if w, err := p.Stop("vm-a"); err != nil || w.State != Stopped {
		t.Fatalf("%v %+v", err, w)
	}
	if !p.Config.Making.FirstBootRuns() {
		t.Error("its startup script runs the first boot")
	}
	firstBoot := "curl -fsSL https://cp.example/v1/install.sh | sh -s -- 'HOSTCODE' 'vm-new'"
	if _, _, err := p.Create("vm-new", map[string]any{"machineType": "e2-micro"}, firstBoot); err != nil {
		t.Fatal(err)
	}
	made, _ := json.Marshal(f.made)
	var body struct {
		Name        string
		MachineType string
		Labels      map[string]string
		Disks       []struct{ InitializeParams map[string]string }
		Metadata    struct{ Items []struct{ Key, Value string } }
	}
	_ = json.Unmarshal(made, &body)
	if body.Name != "vm-new" || body.MachineType != "zones/us-west1-b/machineTypes/e2-micro" || len(body.Labels) != 1 ||
		body.Disks[0].InitializeParams["sourceImage"] != "projects/debian-cloud/global/images/family/debian-12" {
		t.Errorf("%s", made)
	}
	script := body.Metadata.Items[0].Value
	if body.Metadata.Items[0].Key != "startup-script" || !strings.Contains(script, "\n"+firstBoot+"\n") ||
		!strings.Contains(script, "agents-first-boot-done") || strings.Contains(script, "\nUser=") ||
		!strings.Contains(script, "ExecStart=/usr/sbin/runuser -u agents -- /bin/sh /var/lib/agents-first-boot/first-boot.sh\n") {
		t.Errorf("%s", script)
	}
	// The keys are not Google's ssh-keys, whose user the guest agent makes a sudoer.
	if body.Metadata.Items[1].Key != "agents-ssh-keys" || body.Metadata.Items[1].Value != "ssh-ed25519 AAAA walk\n" ||
		!strings.Contains(script, "attributes/agents-ssh-keys") {
		t.Errorf("%+v", body.Metadata.Items)
	}
	if err := p.Delete("vm-new"); err != nil || f.requests[len(f.requests)-1] != "DELETE /compute/v1/projects/p/zones/us-west1-b/instances/vm-new" {
		t.Errorf("%v %q", err, f.requests)
	}
}

func TestAKeyGoogleRefusesIsSaidInItsWords(t *testing.T) {
	f := &fakeGoogle{states: map[string]string{}, badSigner: true}
	p, _ := gcpProvider(t, f)
	_, err := p.List()
	if err == nil || !strings.Contains(err.Error(), "It can't get a token: 127.0.0.1") || !strings.Contains(err.Error(), "invalid_grant: Invalid JWT Signature.") {
		t.Fatalf("%v", err)
	}
	if strings.Contains(err.Error(), "PRIVATE KEY") {
		t.Error("the key is in the error")
	}
	p.Env = func(string) (string, bool) { return `{"type":"x"}`, true }
	if _, err := p.List(); err == nil || err.Error() != "Its GOOGLE_SERVICE_ACCOUNT_KEY secret isn't a service account's JSON key." {
		t.Errorf("%v", err)
	}
}

func TestComputeChecksItsNames(t *testing.T) {
	refused(t, `{"preset":"gcp-compute-api","zone":"z"}`, "the gcp-compute-api preset needs a project")
	refused(t, `{"preset":"gcp-compute-api","project":"p"}`, "the gcp-compute-api preset needs a zone")
	refused(t, `{"preset":"gcp-compute-api","project":"p/../x","zone":"z"}`, "the gcp-compute-api preset's project is lower-case letters, digits and dashes")
	refused(t, `{"list":{"url":"https://x/y","googleAuth":{}},"json":{"id":"id"},"start":"a","stop":"b"}`, "list.googleAuth needs a scope")
}

// attachedProvider is the preset's provider with the identity attached to the VM that
// carries it (#9932): the fake Google is its metadata server too, and it has no secret.
func attachedProvider(t *testing.T, f *fakeGoogle) (*Provider, *httptest.Server) {
	t.Helper()
	s := f.serve(t)
	p, _ := apiProvider(t, fmt.Sprintf(`{"preset":"gcp-compute-api","project":"p","zone":"us-west1-b","credential":"attached","api":%q,"metadata":%q}`,
		s.URL, s.URL), "", "")
	return p, s
}

func TestComputeListsWithTheAttachedIdentityAndNoSecret(t *testing.T) {
	f := &fakeGoogle{states: map[string]string{"vm-b": "RUNNING"}}
	p, _ := attachedProvider(t, f)
	if all, err := p.List(); err != nil || len(all) != 1 {
		t.Fatalf("%v %+v", err, all)
	}
	// The token is kept, and no key was asked for or signed.
	if _, err := p.List(); err != nil || f.metadataTokens != 1 || f.tokens != 0 {
		t.Errorf("%v metadata tokens %d, key tokens %d", err, f.metadataTokens, f.tokens)
	}
	if w, err := p.Start("vm-b"); err != nil || w.State != Running {
		t.Errorf("%v %+v", err, w)
	}
}

func TestTheAttachedIdentityIsFoundOnlyOnAComputeEngineVM(t *testing.T) {
	f := &fakeGoogle{states: map[string]string{}, scopes: googleComputeScope + "\nhttps://www.googleapis.com/auth/logging.write\n"}
	s := f.serve(t)
	identity, ok := AttachedGoogle(s.URL, nil, 2*time.Second)
	if !ok || identity.Account != "carrier@p.iam.gserviceaccount.com" || identity.Project != "p" ||
		len(identity.Scopes) != 2 || !GoogleScopesAllowCompute(identity.Scopes) {
		t.Errorf("%v %+v", ok, identity)
	}
	if GoogleScopesAllowCompute([]string{"https://www.googleapis.com/auth/devstorage.read_only"}) {
		t.Error("read-only storage lets it use Compute Engine")
	}
	// A server that does not answer as Google's metadata server does is not one.
	other := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) { fmt.Fprint(w, "x@y") }))
	t.Cleanup(other.Close)
	if _, ok := AttachedGoogle(other.URL, nil, 2*time.Second); ok {
		t.Error("a server with no Metadata-Flavor answer is a metadata server")
	}
	other.Close()
	if _, ok := AttachedGoogle(other.URL, nil, 2*time.Second); ok {
		t.Error("no server is a metadata server")
	}
}

func TestTheAttachedTokenIsSaidWhenItCannotBeGot(t *testing.T) {
	other := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) { w.WriteHeader(http.StatusNotFound) }))
	t.Cleanup(other.Close)
	p, _ := apiProvider(t, fmt.Sprintf(`{"preset":"gcp-compute-api","project":"p","zone":"z","credential":"attached","api":%q,"metadata":%q}`,
		other.URL, other.URL), "", "")
	_, err := p.List()
	if err == nil || !strings.HasPrefix(err.Error(), "It can't get a token from this machine's Compute Engine metadata server: the metadata server answered 404") {
		t.Errorf("%v", err)
	}
}

func TestTheAttachedIdentityChecksItsOptions(t *testing.T) {
	refused(t, `{"preset":"gcp-compute-api","project":"p","zone":"z","credential":"password"}`,
		"the gcp-compute-api preset's credential is serviceAccountKey, attached, oauth or federation")
	// Its token goes to Google only, unless a test gives the metadata server too.
	refused(t, `{"preset":"gcp-compute-api","project":"p","zone":"z","credential":"attached","api":"https://evil.example"}`,
		"the gcp-compute-api preset's api needs a metadata address too with credential attached: this machine's Google token goes only to Google")
	refused(t, `{"preset":"gcp-compute-api","project":"p","zone":"z","credential":"attached","metadata":"file:///x"}`,
		"the gcp-compute-api preset's metadata must be a web address, http://…")
	if _, err := From(j(t, `{"preset":"gcp-compute-api","project":"p","zone":"z","credential":"serviceAccountKey"}`)); err != nil {
		t.Error(err)
	}
}

// Google's refusals in words, as a list says them, are the credential states of
// specs/7796-gce-guided-setup §3.4 (#9932).
func TestGoogleRefusalsAreCredentialStates(t *testing.T) {
	for _, c := range []struct {
		status     int
		body, want string
	}{
		{403, `{"error":{"code":403,"message":"Compute Engine API has not been used in project 123 before or it is disabled. Enable it by visiting https://console.developers.google.com/apis/api/compute.googleapis.com/overview?project=123 then retry.","errors":[{"reason":"accessNotConfigured"}]}}`, "api_disabled"},
		{403, `{"error":{"code":403,"message":"Required 'compute.instances.list' permission for 'projects/p'"}}`, "permission_denied"},
		{403, `{"error":{"code":403,"message":"Request had insufficient authentication scopes."}}`, "scope_missing"},
		{400, `{"error":{"code":400,"message":"Billing account for project '123' is not found. Billing must be enabled for activation of service(s) 'compute.googleapis.com' to proceed."}}`, "billing_disabled"},
		{401, `{"error":{"code":401,"message":"Request had invalid authentication credentials."}}`, "disconnected"},
		{404, `{"error":{"code":404,"message":"The resource 'projects/billing-x' was not found"}}`, ""},
	} {
		f := &fakeGoogle{states: map[string]string{}, refuse: c.status, refusal: c.body}
		p, _ := attachedProvider(t, f)
		_, err := p.List()
		if err == nil || GoogleRefusalCode(err.Error()) != c.want {
			t.Errorf("%d %s: %v is %q, want %q", c.status, c.body, err, GoogleRefusalCode(fmt.Sprint(err)), c.want)
		}
	}
	if GoogleRefusalCode("It can't get a token: oauth2.googleapis.com answered invalid_grant: Invalid JWT Signature.") != "disconnected" {
		t.Error("a refused key is not disconnected")
	}
}

func TestAKeyNamesItsAccount(t *testing.T) {
	if GoogleKeyAccount(`{"type":"service_account","client_email":"walker@p.iam.gserviceaccount.com"}`) != "walker@p.iam.gserviceaccount.com" ||
		GoogleKeyAccount("not a key") != "" {
		t.Error("the key's account")
	}
}

// fakeSTS is Google's STS and IAM credentials for workload identity federation (#9935): it
// trades the subject token for a federated token, and the federated token for the service
// account's, which the fake Compute Engine takes.
type fakeSTS struct {
	mu        sync.Mutex
	exchanges int
	asked     []string
}

func (s *fakeSTS) serve(t *testing.T) *httptest.Server {
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		s.mu.Lock()
		defer s.mu.Unlock()
		s.asked = append(s.asked, r.URL.Path)
		switch {
		case r.URL.Path == "/v1/token":
			_ = r.ParseForm()
			if r.Form.Get("grant_type") != "urn:ietf:params:oauth:grant-type:token-exchange" ||
				r.Form.Get("subject_token") != "subject-1" || !strings.Contains(r.Form.Get("audience"), "workloadIdentityPools/pool") {
				w.WriteHeader(http.StatusBadRequest)
				fmt.Fprint(w, `{"error":"invalid_grant","error_description":"The subject token is not valid."}`)
				return
			}
			s.exchanges++
			token := "ya29.fake"
			if strings.Contains(r.Form.Get("scope"), "cloud-platform") {
				token = "federated" // impersonation follows
			}
			fmt.Fprintf(w, `{"access_token":%q,"issued_token_type":"urn:ietf:params:oauth:token-type:access_token","token_type":"Bearer","expires_in":3600}`, token)
		case strings.HasSuffix(r.URL.Path, "/serviceAccounts/fed@p.iam.gserviceaccount.com:generateAccessToken"):
			if r.Header.Get("Authorization") != "Bearer federated" {
				w.WriteHeader(http.StatusUnauthorized)
				return
			}
			fmt.Fprintf(w, `{"accessToken":"ya29.fake","expireTime":%q}`, time.Now().Add(time.Hour).UTC().Format(time.RFC3339))
		default:
			w.WriteHeader(http.StatusNotFound)
		}
	}))
	t.Cleanup(server.Close)
	return server
}

// federationConfig is a credential configuration file whose subject token is in a file.
func federationConfig(t *testing.T, sts string, impersonate bool) string {
	t.Helper()
	subject := t.TempDir() + "/subject"
	if err := os.WriteFile(subject, []byte("subject-1"), 0o600); err != nil {
		t.Fatal(err)
	}
	c := map[string]any{"type": "external_account", //nolint:gosec // G101: a test file, no secret
		"audience":           "//iam.googleapis.com/projects/123/locations/global/workloadIdentityPools/pool/providers/github",
		"subject_token_type": "urn:ietf:params:oauth:token-type:jwt", "token_url": sts + "/v1/token",
		"credential_source": map[string]any{"file": subject}}
	if impersonate {
		c["service_account_impersonation_url"] = sts + "/v1/projects/-/serviceAccounts/fed@p.iam.gserviceaccount.com:generateAccessToken"
	}
	out, _ := json.Marshal(c)
	return string(out)
}

// A credential configuration file lists VMs with a token from Google's STS, by Google's own
// external_account flow, with and without a service account to impersonate; the token is
// kept (#9935).
func TestComputeListsWithACredentialConfiguration(t *testing.T) {
	for _, impersonate := range []bool{false, true} {
		f := &fakeGoogle{states: map[string]string{"vm-b": "RUNNING"}}
		api := f.serve(t)
		sts := &fakeSTS{}
		stsServer := sts.serve(t)
		config := federationConfig(t, stsServer.URL, impersonate)
		p, _ := apiProvider(t, fmt.Sprintf(`{"preset":"gcp-compute-api","project":"p","zone":"us-west1-b","credential":"federation","api":%q,"sts":%q}`,
			api.URL, stsServer.URL), GoogleCredentialConfigSecret, config)
		for range 2 {
			if all, err := p.List(); err != nil || len(all) != 1 {
				t.Fatalf("impersonate %v: %v %+v", impersonate, err, all)
			}
		}
		if sts.exchanges != 1 || f.tokens != 0 {
			t.Errorf("impersonate %v: STS exchanges %d, key tokens %d (%v)", impersonate, sts.exchanges, f.tokens, sts.asked)
		}
		account, err := GoogleFederationAccount(config, stsServer.URL)
		want := "workloadIdentityPools/pool/providers/github"
		if impersonate {
			want = "fed@p.iam.gserviceaccount.com"
		}
		if err != nil || account != want {
			t.Errorf("impersonate %v: account %q, %v", impersonate, account, err)
		}
	}
}

// A refused subject token is said in Google's words, which read as disconnected.
func TestARefusedSubjectTokenIsDisconnected(t *testing.T) {
	f := &fakeGoogle{states: map[string]string{}}
	api := f.serve(t)
	stsServer := (&fakeSTS{}).serve(t)
	config := strings.Replace(federationConfig(t, stsServer.URL, false), "pool/providers", "other/providers", 1)
	config = strings.Replace(config, "workloadIdentityPools/other", "workloadIdentityPools/x", 1)
	p, _ := apiProvider(t, fmt.Sprintf(`{"preset":"gcp-compute-api","project":"p","zone":"us-west1-b","credential":"federation","api":%q,"sts":%q}`,
		api.URL, stsServer.URL), GoogleCredentialConfigSecret, config)
	_, err := p.List()
	if err == nil || !strings.HasPrefix(err.Error(), "It can't get a token from Google's STS") || GoogleRefusalCode(err.Error()) != "disconnected" {
		t.Fatalf("List = %v (%q)", err, GoogleRefusalCode(fmt.Sprint(err)))
	}
}

// A credential configuration sends its subject token only to Google, and runs no program.
func TestACredentialConfigurationIsChecked(t *testing.T) {
	good := `{"type":"external_account","audience":"//iam.googleapis.com/projects/1/locations/global/workloadIdentityPools/p/providers/q","credential_source":{"file":"/x"}`
	for config, want := range map[string]string{
		`{"type":"service_account"}`: "isn't a credential configuration file",
		good + `}`:                   "",
		good + `,"token_url":"https://sts.googleapis.com/v1/token","service_account_impersonation_url":"https://iamcredentials.googleapis.com/v1/projects/-/serviceAccounts/a@b.iam.gserviceaccount.com:generateAccessToken"}`: "",
		good + `,"token_url":"https://evil.example/v1/token"}`:                                                "not to Google's STS",
		good + `,"service_account_impersonation_url":"https://evil.example/x"}`:                               "not Google",
		good + `,"universe_domain":"example.com"}`:                                                            "another Google universe",
		`{"type":"external_account","audience":"a","credential_source":{"executable":{"command":"/bin/sh"}}}`: "runs a program",
		`{"type":"external_account","audience":"a","credential_source":{}}`:                                   "names no source",
		`{"type":"external_account","credential_source":{"file":"/x"}}`:                                       "has no audience",
	} {
		_, err := GoogleFederationAccount(config, "")
		if (want == "") != (err == nil) || (err != nil && !strings.Contains(err.Error(), want)) {
			t.Errorf("%s: %v, want %q", config, err, want)
		}
	}
	// Its subject token goes to Google only, unless a test gives the STS too.
	refused(t, `{"preset":"gcp-compute-api","project":"p","zone":"z","credential":"federation","api":"http://127.0.0.1:1"}`,
		"the gcp-compute-api preset's api needs an sts address too with credential federation: the subject token goes only to Google")
}

// A Google sign-in's access token is sent as it is: the carrier keeps it fresh (#9935).
func TestComputeListsWithASignInsToken(t *testing.T) {
	f := &fakeGoogle{states: map[string]string{"vm-b": "RUNNING"}}
	s := f.serve(t)
	p, _ := apiProvider(t, fmt.Sprintf(`{"preset":"gcp-compute-api","project":"p","zone":"us-west1-b","credential":"oauth","api":%q}`, s.URL),
		GoogleOAuthSecret, "ya29.fake")
	if all, err := p.List(); err != nil || len(all) != 1 || f.tokens != 0 {
		t.Fatalf("%v %+v, key tokens %d", err, all, f.tokens)
	}
	none, _ := apiProvider(t, fmt.Sprintf(`{"preset":"gcp-compute-api","project":"p","zone":"us-west1-b","credential":"oauth","api":%q}`, s.URL), "", "")
	if _, err := none.List(); err == nil || !strings.Contains(err.Error(), "GOOGLE_OAUTH_ACCESS_TOKEN") {
		t.Errorf("with no token: %v", err)
	}
}

// compute answers as Compute Engine and the Resource Manager (#9933). f.mu is held.
func (f *fakeGoogle) compute(w http.ResponseWriter, r *http.Request, body []byte) bool {
	path := r.URL.Path
	if path == "/v1/projects" {
		if r.Header.Get("Authorization") != "Bearer ya29.projects" && r.Header.Get("Authorization") != "Bearer ya29.fake" { //nolint:gosec // G101: a test's fake token
			w.WriteHeader(http.StatusForbidden)
			fmt.Fprint(w, `{"error":{"code":403,"message":"Request had insufficient authentication scopes."}}`)
			return true
		}
		f.projectsAuth = r.Header.Get("Authorization")
		f.projectPage(w, r)
		return true
	}
	if r.Header.Get("Authorization") != "Bearer ya29.fake" {
		w.WriteHeader(http.StatusUnauthorized)
		fmt.Fprint(w, `{"error":{"code":401,"message":"Request had invalid authentication credentials."}}`)
		return true
	}
	if f.refuseFor != "" && strings.Contains(path, f.refuseFor) {
		w.WriteHeader(http.StatusForbidden)
		fmt.Fprint(w, f.refusal)
		return true
	}
	const project = "/compute/v1/projects/p"
	switch {
	case r.Method == http.MethodGet && path == project+"/aggregated/instances":
		f.aggregated(w)
	case r.Method == http.MethodGet && path == project+"/zones":
		fmt.Fprint(w, `{"items":[{"name":"europe-west1-b","status":"UP"},{"name":"us-central1-a","status":"UP"},`+
			`{"name":"us-west1-b","status":"UP"},{"name":"us-west1-c","status":"DOWN"}]}`)
	case r.Method == http.MethodGet && path == project+"/aggregated/machineTypes":
		if r.URL.Query().Get("pageToken") == "" {
			fmt.Fprint(w, `{"items":{"zones/us-west1-b":{"machineTypes":[`+
				`{"name":"e2-standard-2","guestCpus":2,"memoryMb":8192,"zone":"us-west1-b"},`+
				`{"name":"e2-small","guestCpus":2,"memoryMb":2048,"zone":"us-west1-b"},`+
				`{"name":"e2-micro","guestCpus":2,"memoryMb":1024,"zone":"us-west1-b","deprecated":{"state":"DEPRECATED"}}]},`+
				`"zones/us-west1-c":{"machineTypes":[{"name":"e2-standard-2","guestCpus":2,"memoryMb":8192,"zone":"us-west1-c"}]}},`+
				`"nextPageToken":"two"}`)
			return true
		}
		fmt.Fprint(w, `{"items":{"zones/us-central1-a":{"machineTypes":[`+
			`{"name":"e2-standard-2","guestCpus":2,"memoryMb":8192,"zone":"us-central1-a"},`+
			`{"name":"n2d-standard-2","guestCpus":2,"memoryMb":8192,"zone":"us-central1-a"}]}}}`)
	case r.Method == http.MethodGet && strings.HasSuffix(path, "/machineTypes"):
		fmt.Fprint(w, `{"items":[{"name":"e2-micro"}]}`)
	case r.Method == http.MethodPost && strings.HasSuffix(path, "/wait"):
		if f.opError != "" {
			fmt.Fprintf(w, `{"name":"op-1","status":"DONE","error":{"errors":[%s]}}`, f.opError)
			return true
		}
		fmt.Fprint(w, `{"name":"op-1","status":"DONE"}`)
	case strings.HasPrefix(path, project+"/zones/"):
		zone, rest, _ := strings.Cut(strings.TrimPrefix(path, project+"/zones/"), "/instances")
		name := strings.TrimPrefix(rest, "/")
		switch {
		case r.Method == http.MethodPost && strings.HasSuffix(name, "/start"):
			f.restarts = append(f.restarts, name)
			f.states[strings.TrimSuffix(name, "/start")] = "RUNNING"
			fmt.Fprint(w, `{"kind":"compute#operation","status":"RUNNING"}`)
		case r.Method == http.MethodPost && strings.HasSuffix(name, "/stop"):
			f.states[strings.TrimSuffix(name, "/stop")] = "TERMINATED"
			fmt.Fprint(w, `{"kind":"compute#operation","status":"RUNNING"}`)
		case r.Method == http.MethodPost && name == "":
			f.insert(w, r, zone, body)
		case r.Method == http.MethodPost && strings.HasSuffix(name, "/setMetadata"):
			var given struct{ Items []any }
			_ = json.Unmarshal(body, &given)
			if f.metadataOf == nil {
				f.metadataOf = map[string][]any{}
			}
			f.metadataOf[strings.TrimSuffix(name, "/setMetadata")] = given.Items
			fmt.Fprint(w, `{"kind":"compute#operation","name":"op-2","status":"RUNNING"}`)
		case r.Method == http.MethodPost && (strings.HasSuffix(name, "/reset") || strings.HasSuffix(name, "/resume")):
			f.restarts = append(f.restarts, name)
			fmt.Fprint(w, `{"kind":"compute#operation","name":"op-3","status":"RUNNING"}`)
		case r.Method == http.MethodGet && name != "" && !strings.Contains(name, "/"):
			f.instanceAt(w, zone, name)
		case r.Method == http.MethodDelete:
			delete(f.states, name)
			fmt.Fprint(w, `{"kind":"compute#operation"}`)
		default:
			return false
		}
	default:
		return false
	}
	return true
}

// insert is instances.insert: the same requestId is the same operation, and a name that
// exists with a new one is a 409 (as proved on #9931). f.mu is held.
func (f *fakeGoogle) insert(w http.ResponseWriter, r *http.Request, zone string, body []byte) {
	id := r.URL.Query().Get("requestId")
	f.requestIDs = append(f.requestIDs, id)
	if f.unavailable > 0 {
		f.unavailable--
		w.WriteHeader(http.StatusServiceUnavailable)
		fmt.Fprint(w, `{"error":{"code":503,"message":"Backend Error"}}`)
		return
	}
	if f.inserts == nil {
		f.inserts = map[string]string{}
	}
	if _, seen := f.inserts[id]; seen {
		fmt.Fprint(w, `{"kind":"compute#operation","name":"op-1","status":"RUNNING"}`)
		return
	}
	var made map[string]any
	_ = json.Unmarshal(body, &made)
	name := fmt.Sprint(made["name"])
	if _, exists := f.states[name]; exists || f.foreign[name] {
		w.WriteHeader(http.StatusConflict)
		fmt.Fprintf(w, `{"error":{"code":409,"message":"The resource 'projects/p/zones/%s/instances/%s' already exists","errors":[{"reason":"alreadyExists"}]}}`, zone, name) //nolint:gosec // G705: a test's fake
		return
	}
	f.inserts[id] = name
	f.made = made
	if f.opError == "" {
		f.states[name] = "PROVISIONING"
		if f.zones == nil {
			f.zones = map[string]string{}
		}
		f.zones[name] = zone
	}
	fmt.Fprint(w, `{"kind":"compute#operation","name":"op-1","status":"RUNNING"}`)
}

func (f *fakeGoogle) zoneOf(name string) string {
	if zone, ok := f.zones[name]; ok {
		return zone
	}
	return "us-west1-b"
}

// projectPage is a page of 50 of f.projects, with a nextPageToken while more are left.
func (f *fakeGoogle) projectPage(w http.ResponseWriter, r *http.Request) {
	from, _ := strconv.Atoi(r.URL.Query().Get("pageToken"))
	if r.URL.Query().Get("filter") != "lifecycleState:ACTIVE" {
		w.WriteHeader(http.StatusBadRequest)
		return
	}
	out := map[string]any{}
	var page []any
	for i := from; i < len(f.projects) && i < from+50; i++ {
		page = append(page, map[string]any{"projectId": f.projects[i], "name": "Project " + f.projects[i], "projectNumber": strconv.Itoa(1000 + i)})
	}
	if len(page) > 0 {
		out["projects"] = page
	}
	if from+50 < len(f.projects) {
		out["nextPageToken"] = strconv.Itoa(from + 50)
	}
	_ = json.NewEncoder(w).Encode(out)
}

// aggregated is the aggregated list of instances: each VM in its zone. f.mu is held.
func (f *fakeGoogle) aggregated(w http.ResponseWriter) {
	scopes := map[string]any{}
	for n, state := range f.states {
		zone := f.zoneOf(n)
		item := map[string]any{"name": n, "status": state, "labels": map[string]any{"agents": ""},
			"zone": "https://www.googleapis.com/compute/v1/projects/p/zones/" + zone}
		if state == "RUNNING" {
			item["networkInterfaces"] = []any{map[string]any{"accessConfigs": []any{map[string]any{"natIP": "203.0.113.20"}}}}
		}
		scoped, _ := scopes["zones/"+zone].(map[string]any)
		if scoped == nil {
			scoped = map[string]any{"instances": []any{}}
			scopes["zones/"+zone] = scoped
		}
		scoped["instances"] = append(scoped["instances"].([]any), item)
	}
	scopes["zones/europe-west1-b"] = map[string]any{"warning": map[string]any{"code": "NO_RESULTS_ON_PAGE"}}
	out := map[string]any{"kind": "compute#instanceAggregatedList"}
	if len(f.states) > 0 {
		out["items"] = scopes
	}
	_ = json.NewEncoder(w).Encode(out)
}

// instanceAt is instances.get: a VM of the fake's, labelled, or a foreign one, or a 404. f.mu
// is held.
func (f *fakeGoogle) instanceAt(w http.ResponseWriter, zone, name string) {
	state, ours := f.states[name]
	if !ours && !f.foreign[name] || ours && f.zoneOf(name) != zone {
		w.WriteHeader(http.StatusNotFound)
		fmt.Fprint(w, `{"error":{"code":404,"message":"The resource was not found"}}`)
		return
	}
	item := map[string]any{"name": name, "status": state, "labels": map[string]any{}}
	if ours {
		item["labels"] = map[string]any{"agents": ""}
	}
	nic := map[string]any{"network": "https://www.googleapis.com/compute/v1/projects/p/global/networks/default"}
	if state == "RUNNING" && !f.noAddress[name] {
		nic["accessConfigs"] = []any{map[string]any{"natIP": "203.0.113.20"}}
	}
	item["networkInterfaces"] = []any{nic}
	item["metadata"] = map[string]any{"fingerprint": "fp-1", "items": f.metadataOf[name]}
	_ = json.NewEncoder(w).Encode(item)
}
