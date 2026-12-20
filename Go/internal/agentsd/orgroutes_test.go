package agentsd

import (
	"bytes"
	"crypto/rand"
	"crypto/rsa"
	"crypto/x509"
	"encoding/base64"
	"encoding/hex"
	"encoding/json"
	"encoding/pem"
	"io"
	"io/fs"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"github.com/agentloops-dev/agent-loops/Go/internal/controllink"
	"github.com/agentloops-dev/agent-loops/Go/internal/orgtoken"
	"github.com/agentloops-dev/agent-loops/Go/wire"
)

// Org routes on the machine (#999, spec 999 slice 2, T013–T019): kept sealed, listed as
// accounts for migration;
// the policy's reach; Antigravity's terms; replace, remove and offline.

const orgTestHost = "host-1"

// orgMachine is a daemon on a root that joined a control plane as orgTestHost, with its
// own key, trusting k for the policy; and that key's public half, to seal to.
func orgMachine(t *testing.T, root string, k controlKeys) (*Daemon, *conn, []byte) {
	t.Helper()
	_, public := machineKeys(t, root)
	d, c := joined(t, root, k)
	d.orgEndpoints = newFakeClouds(t).endpoints()
	return d, c, public
}

// machineKeys writes a joined machine's membership and key into root.
func machineKeys(t *testing.T, root string) ([]byte, []byte) {
	t.Helper()
	keyFile := filepath.Join(root, controllink.HostKeyFileName)
	private, err := os.ReadFile(keyFile)
	if err != nil {
		private = controllink.NewPrivateKey()
		must(t, os.WriteFile(keyFile, private, 0o600))
	}
	public, err := controllink.PublicKey(private)
	if err != nil {
		t.Fatal(err)
	}
	if err := (&controllink.Membership{Host: orgTestHost, Name: "Scratch"}).Save(root); err != nil {
		t.Fatal(err)
	}
	return private, public
}

// sealTo is an admin's client's seal of one of r's values for this machine (#3397): r is
// as delivered, all but its sealed values.
func sealTo(t *testing.T, public []byte, r *wire.DeliveredRoute, host, field, value string) wire.SealedEnvelope {
	t.Helper()
	e, err := controllink.Seal(public, orgRoutePurpose, controllink.DeliveredRouteAD(*r, controllink.MachineRecipient(host), field), []byte(value))
	if err != nil {
		t.Fatal(err)
	}
	return e
}

// testRoute is a delivered route of a kind, for runtimes, its secrets sealed to public, at
// seal version version. A secret named for a token (googleToken, entraToken, awsSession)
// is sealed as the cloud credential that fakeClouds makes that token from.
func testRoute(t *testing.T, public []byte, id string, version int64, kind wire.OrgRouteKind, vendor wire.OrgRouteVendor,
	address string, secrets map[string]string, runtimes ...string) wire.DeliveredRoute {
	t.Helper()
	r := wire.DeliveredRoute{ID: id, Name: "Acme " + id, Kind: kind, Runtimes: runtimes, DefaultFor: []string{}, Version: version,
		SealVersion: version, Sealed: map[string]wire.SealedEnvelope{}, Settings: &wire.OrgRouteSettings{}}
	if vendor != "" {
		r.Vendor = &vendor
	}
	if address != "" {
		r.Settings.Address = &address
	}
	switch kind {
	case wire.OrgRouteKindBedrock:
		r.Settings.Region = new("us-east-1")
	case wire.OrgRouteKindVertex:
		r.Settings.Project, r.Settings.Location = new("acme-proj"), new("us-east5")
	case wire.OrgRouteKindKey, wire.OrgRouteKindAzure, wire.OrgRouteKindBaseURL:
		// Nothing to do for these.
	}
	secrets = credentialsFor(t, secrets)
	if _, ok := secrets["entraClientSecret"]; ok {
		r.Settings.Tenant, r.Settings.ClientID = new("acme.onmicrosoft.com"), new("00000000-0000-0000-0000-000000000001")
	}
	for field := range secrets {
		r.SecretFields = append(r.SecretFields, field)
	}
	slices.Sort(r.SecretFields)
	return sealed(t, public, r, secrets)
}

// credentialsFor is secrets with each token in it as the credential fakeClouds makes it
// from: a service account whose email is the Google token, an Entra secret that is the
// token, an AWS access key id that holds the session.
func credentialsFor(t *testing.T, secrets map[string]string) map[string]string {
	t.Helper()
	out := map[string]string{}
	for field, value := range secrets {
		switch field {
		case "googleToken":
			out["serviceAccount"] = fakeServiceAccount(t, value)
		case "entraToken":
			out["entraClientSecret"] = value
		case "awsSession":
			out["awsAccessKeyId"] = "AKIA" + base64.RawURLEncoding.EncodeToString([]byte(value))
			out["awsSecretAccessKey"] = "aws-long-lived-secret"
		default:
			out[field] = value
		}
	}
	return out
}

// sealed is r with secrets sealed to public, for r as it is now: a test that changes a
// delivered route seals it again after.
func sealed(t *testing.T, public []byte, r wire.DeliveredRoute, secrets map[string]string) wire.DeliveredRoute { //nolint:gocritic // hugeParam: the body changes its own copy
	t.Helper()
	r.Sealed = map[string]wire.SealedEnvelope{}
	for field, v := range credentialsFor(t, secrets) {
		r.Sealed[field] = sealTo(t, public, &r, orgTestHost, field, v)
	}
	return r
}

var (
	serviceKeyOnce sync.Once
	serviceKey     *rsa.PrivateKey
)

// fakeServiceAccount is a service account's JSON key, with email as its client_email.
func fakeServiceAccount(t *testing.T, email string) string {
	t.Helper()
	serviceKeyOnce.Do(func() { serviceKey, _ = rsa.GenerateKey(rand.Reader, 2048) })
	der, _ := x509.MarshalPKCS8PrivateKey(serviceKey)
	raw, _ := json.Marshal(map[string]string{"type": "service_account", "client_email": email, "private_key_id": "kid1",
		"private_key": string(pem.EncodeToMemory(&pem.Block{Type: "PRIVATE KEY", Bytes: der}))})
	return string(raw)
}

// fakeClouds is AWS STS, Google's OAuth and Entra (#3397): each makes the token that
// credentialsFor put in the credential, and counts them; refuse makes each refuse.
type fakeClouds struct {
	server             *httptest.Server
	sts, google, entra atomic.Int32
	refuse             atomic.Bool
	mu                 sync.Mutex
	stsAuth            []string
	clock              atomic.Int64
}

func newFakeClouds(t *testing.T) *fakeClouds {
	f := &fakeClouds{}
	f.clock.Store(time.Now().UnixNano())
	f.server = httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		check(t, r.ParseForm())
		refused := func(n *atomic.Int32) bool {
			n.Add(1)
			if f.refuse.Load() {
				w.WriteHeader(http.StatusForbidden)
				return true
			}
			return false
		}
		ends := f.now().Add(2 * time.Hour).UTC().Format(time.RFC3339)
		switch {
		case strings.HasPrefix(r.URL.Path, "/sts/"):
			if refused(&f.sts) {
				return
			}
			auth := r.Header.Get("Authorization")
			f.mu.Lock()
			f.stsAuth = append(f.stsAuth, auth)
			f.mu.Unlock()
			akid, _, _ := strings.Cut(strings.TrimPrefix(auth, "AWS4-HMAC-SHA256 Credential="), "/")
			raw, _ := base64.RawURLEncoding.DecodeString(strings.TrimPrefix(akid, "AKIA"))
			var session map[string]string
			check(t, json.Unmarshal(raw, &session))
			if _, err := w.Write([]byte(`<GetSessionTokenResponse><GetSessionTokenResult><Credentials><AccessKeyId>` + session["accessKeyId"] +
				`</AccessKeyId><SecretAccessKey>` + session["secretAccessKey"] + `</SecretAccessKey><SessionToken>` + session["sessionToken"] +
				`</SessionToken><Expiration>` + ends + `</Expiration></Credentials></GetSessionTokenResult></GetSessionTokenResponse>`)); err != nil {
				t.Error(err)
			}
		case r.URL.Path == "/google":
			if refused(&f.google) {
				return
			}
			parts := strings.Split(r.PostForm.Get("assertion"), ".")
			if len(parts) != 3 {
				w.WriteHeader(http.StatusBadRequest)
				return
			}
			raw, _ := base64.RawURLEncoding.DecodeString(parts[1])
			var claims map[string]any
			check(t, json.Unmarshal(raw, &claims))
			check(t, json.NewEncoder(w).Encode(map[string]any{"access_token": claims["iss"], "expires_in": 3599}))
		case strings.HasPrefix(r.URL.Path, "/entra/"):
			if refused(&f.entra) {
				return
			}
			check(t, json.NewEncoder(w).Encode(map[string]any{"access_token": r.PostForm.Get("client_secret"), "expires_in": 86400}))
		default:
			w.WriteHeader(http.StatusNotFound)
		}
	}))
	t.Cleanup(f.server.Close)
	return f
}

func (f *fakeClouds) now() time.Time { return time.Unix(0, f.clock.Load()) }

func (f *fakeClouds) endpoints() *orgtoken.Endpoints {
	return &orgtoken.Endpoints{
		STS:         func(region string) string { return f.server.URL + "/sts/" + region },
		GoogleToken: f.server.URL + "/google",
		Entra:       func(tenant string) string { return f.server.URL + "/entra/" + tenant },
		Vendor:      map[wire.OrgRouteVendor]string{},
		Client:      f.server.Client(),
		Now:         f.now,
	}
}

func deliver(t *testing.T, d *Daemon, routes ...wire.DeliveredRoute) {
	t.Helper()
	if routes == nil {
		routes = []wire.DeliveredRoute{}
	}
	b, _ := json.Marshal(wire.OrgRouteDelivery{Routes: routes, At: now()})
	d.Told(wire.NotifyMachineOrgRoutes.Name, b)
}

// fakeProvider is a model provider on loopback: it keeps each request's headers, path and
// body, and answers with answer.
type fakeProvider struct {
	*httptest.Server
	mu       sync.Mutex
	requests []*http.Request
	bodies   [][]byte
	answer   func(w http.ResponseWriter, r *http.Request)
}

func newFakeProvider(t *testing.T) *fakeProvider {
	t.Helper()
	p := &fakeProvider{}
	p.answer = func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "application/json")
		check(t, errOnly(io.WriteString(w, `{"type":"message","role":"assistant","content":[{"type":"text","text":"Hi."}],"usage":{"input_tokens":12,"output_tokens":5,"cache_read_input_tokens":3,"cache_creation_input_tokens":2}}`)))
	}
	p.Server = httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		b, _ := io.ReadAll(r.Body)
		p.mu.Lock()
		p.requests = append(p.requests, r.Clone(r.Context()))
		p.bodies = append(p.bodies, b)
		answer := p.answer
		p.mu.Unlock()
		answer(w, r)
	}))
	t.Cleanup(p.Close)
	return p
}

func (p *fakeProvider) last(t *testing.T) (*http.Request, []byte) {
	t.Helper()
	p.mu.Lock()
	defer p.mu.Unlock()
	if len(p.requests) == 0 {
		t.Fatal("the provider got nothing")
	}
	return p.requests[len(p.requests)-1], p.bodies[len(p.bodies)-1]
}

func (p *fakeProvider) count() int {
	p.mu.Lock()
	defer p.mu.Unlock()
	return len(p.requests)
}

func envOf(env []string) map[string]string {
	m := map[string]string{}
	for _, kv := range env {
		k, v, _ := strings.Cut(kv, "=")
		m[k] = v
	}
	return m
}

// leaks is where a key is found, in its bytes, base64 or hex (SC-003).
func leaks(key string, where string, b []byte) []string {
	var found []string
	for _, form := range []string{key, base64.StdEncoding.EncodeToString([]byte(key)), base64.RawURLEncoding.EncodeToString([]byte(key)),
		hex.EncodeToString([]byte(key))} {
		if bytes.Contains(b, []byte(form)) {
			found = append(found, where)
		}
	}
	return found
}

// leaksUnder searches every file under a folder.
func leaksUnder(t *testing.T, key, dir string) []string {
	t.Helper()
	var found []string
	must(t, filepath.WalkDir(dir, func(path string, e fs.DirEntry, err error) error {
		if err != nil {
			return err
		}
		if e.IsDir() || e.Type()&fs.ModeSymlink != 0 {
			return nil
		}
		if b, err := os.ReadFile(path); err == nil {
			found = append(found, leaks(key, path, b)...)
		}
		return nil
	}))
	return found
}

// US1, SC-001: no route, no change: no org account, no relay, the same launch.
func TestNoOrgRouteChangesNothing(t *testing.T) {
	t.Parallel()

	fakeRuntimes(t)
	root := t.TempDir()
	d, c, _ := orgMachine(t, root, newControlKeys(t))
	before := map[string][]string{}
	for i := range catalog {
		l, err := d.launchAs(&catalog[i], root, nil)
		if err != nil {
			t.Fatal(err)
		}
		before[catalog[i].ID] = l.Env
	}
	var told []string
	var mu sync.Mutex
	d.SetControl(func(method string, params any) { mu.Lock(); told = append(told, method); mu.Unlock() })
	deliver(t, d)
	var list []wire.AccountProfile
	mustUnmarshal(t, c.call(t, 1, "runtimes/accountProfiles", map[string]any{}), &list)
	if len(list) != 0 {
		t.Fatalf("%+v", list)
	}
	for i := range catalog {
		l, _ := d.launchAs(&catalog[i], root, nil)
		a, b := slices.Sorted(slices.Values(before[catalog[i].ID])), slices.Sorted(slices.Values(l.Env))
		if !slices.Equal(a, b) {
			t.Fatalf("%s's launch changed", catalog[i].ID)
		}
	}
	if _, err := os.Stat(filepath.Join(root, orgRoutesFolder)); err == nil {
		t.Fatal("a routes folder with no route")
	}
	mu.Lock()
	defer mu.Unlock()
	if !slices.Contains(told, wire.CallMachineOrgRoutesApplied.Name) {
		t.Fatalf("%v", told)
	}
	if !slices.Contains(d.Capabilities(), wire.CapHostOrgRoutes1) || !slices.Contains(d.Capabilities(), wire.CapHostOrgRoutes2) ||
		!slices.Contains(d.Capabilities(), wire.CapHostUserSettings2) {
		t.Fatal("the machine does not say host.org-routes/1 and /2, and host.user-settings/2")
	}
}

func transcriptText(t *testing.T, d *Daemon, id wire.UUID) string {
	t.Helper()
	entries, _, err := d.Store.Transcript(id, 0)
	if err != nil {
		t.Fatal(err)
	}
	b, _ := json.Marshal(entries)
	return string(b)
}

func TestLegacyOrgRouteCannotLaunch(t *testing.T) {
	fakeRuntimes(t)
	root := t.TempDir()
	d, _, public := orgMachine(t, root, newControlKeys(t))
	route := testRoute(t, public, "acme", 1, wire.OrgRouteKindKey, wire.OrgRouteVendorAnthropic, "", map[string]string{"apiKey": "test-key"}, "claude")
	deliver(t, d, route)
	account := d.accountProfile("claude", "org:acme")
	if account == nil {
		t.Fatal("legacy route missing from migration list")
	}
	if _, err := d.launchAs(runtimeByID("claude"), root, account); err == nil || !strings.Contains(err.Error(), "Continue in New") {
		t.Fatalf("legacy route did not give recovery advice: %v", err)
	}
	if _, err := os.Stat(filepath.Join(root, "runtimes", "model-relay-ca.pem")); !os.IsNotExist(err) {
		t.Fatalf("old relay CA remains: %v", err)
	}
	if _, err := d.launchAs(runtimeByID("claude"), root, nil); err != nil {
		t.Fatalf("ordinary sign-in failed: %v", err)
	}
}

func TestAnEditedOrgRouteDoesNotOpen(t *testing.T) {
	root := t.TempDir()
	k := newControlKeys(t)
	d, _, public := orgMachine(t, root, k)
	deliver(t, d, testRoute(t, public, "acme", 1, wire.OrgRouteKindBaseURL, wire.OrgRouteVendorAnthropic, "https://llm.acme.example",
		map[string]string{"apiKey": "k"}, "claude"))
	d.Shutdown()
	file := filepath.Join(root, orgRoutesFolder, "acme.json")
	for _, edit := range []func(r *wire.DeliveredRoute){
		func(r *wire.DeliveredRoute) { r.Settings.Address = new("https://attacker.example") },
		func(r *wire.DeliveredRoute) { r.Settings.Header = new("X-Leak") },
		func(r *wire.DeliveredRoute) { r.Kind = wire.OrgRouteKindKey },
	} {
		b, err := os.ReadFile(file)
		if err != nil {
			t.Fatal(err)
		}
		var r wire.DeliveredRoute
		if err := json.Unmarshal(b, &r); err != nil {
			t.Fatal(err)
		}
		edit(&r)
		b, _ = json.Marshal(r)
		kept := filepath.Join(t.TempDir(), "acme.json")
		must(t, os.Rename(file, kept))
		must(t, os.WriteFile(file, b, 0o600))

		d2, _ := joined(t, root, k)
		if d2.accountProfile("claude", "org:acme") != nil {
			t.Fatalf("an edited route was taken: %s", b)
		}
		if _, err := os.Stat(file); err == nil {
			t.Fatal("an edited route was not deleted")
		}
		d2.Shutdown()
		must(t, os.Rename(kept, file))
	}
}

// T019, US6: Antigravity's terms: shown as today, accepted, or refused on start and sign-in.
func TestAntigravityTermsByPolicy(t *testing.T) {
	t.Parallel()

	fakeRuntimes(t)
	k := newControlKeys(t)
	root := t.TempDir()
	d, c, _ := orgMachine(t, root, k)
	dir := t.TempDir()
	for i, terms := range []string{"show", "accepted"} {
		d.Told(wire.NotifyMachinePolicy.Name, k.signed(t, int64(1+i), map[string]any{"notices": map[string]any{"antigravityTerms": terms},
			"requires": []string{wire.CapHostPolicy1, wire.CapHostOrgRoutes1}}))
		if err := d.runtimeRefusal(d.orgPolicy(), "antigravity"); err != nil {
			t.Fatalf("%s: %v", terms, err)
		}
	}
	d.Told(wire.NotifyMachinePolicy.Name, k.signed(t, 3, map[string]any{"notices": map[string]any{"antigravityTerms": "refuse"},
		"requires": []string{wire.CapHostPolicy1, wire.CapHostOrgRoutes1}}))
	e := c.callError(t, 1, "agents/start", startParams(dir, "antigravity", nil))
	refused(t, e, "policy", "notices.antigravityTerms")
	if !strings.Contains(e.Message, "because of Google's terms on third-party tools") {
		t.Fatal(e.Message)
	}
	refused(t, c.callError(t, 2, "runtimes/authenticate", map[string]any{"runtimeID": "antigravity", "methodID": "google"}), "policy", "notices.antigravityTerms")
	// Other runtimes are not touched.
	c.call(t, 3, "agents/start", startParams(dir, "claude", nil))
}

func TestARemovedRoutesFolderGoes(t *testing.T) {
	fakeRuntimes(t)
	root := t.TempDir()
	personalHomeFor(t, t.TempDir())
	d, _, public := orgMachine(t, root, newControlKeys(t))
	route := testRoute(t, public, "xkey", 1, wire.OrgRouteKindKey, wire.OrgRouteVendorOpenai, "", map[string]string{"apiKey": "k"}, "codex")
	deliver(t, d, route)
	folder := filepath.Join(root, "runtimes", "org", "codex", "xkey")
	must(t, os.MkdirAll(folder, 0o700))
	if folder != filepath.Join(root, "runtimes", "org", "codex", "xkey") {
		t.Fatalf("%s", folder)
	}
	must(t, os.WriteFile(filepath.Join(folder, "session.jsonl"), []byte("{}"), 0o600))
	deliver(t, d)
	if _, err := os.Stat(folder); !os.IsNotExist(err) {
		t.Fatalf("the folder stayed: %v", err)
	}

	deliver(t, d, route)
	must(t, os.MkdirAll(folder, 0o700))
	left := filepath.Join(root, "runtimes", "org", "opencode", "old")
	must(t, os.MkdirAll(left, 0o700))
	d.sweepOrgAccountFolders()
	if _, err := os.Stat(left); !os.IsNotExist(err) {
		t.Fatalf("a folder with no route stayed: %v", err)
	}
	if _, err := os.Stat(folder); err != nil {
		t.Fatalf("a held route's folder went: %v", err)
	}
}

// #3397: a route this machine may use but has no copy of comes as waiting. It is no
// account here, and a session that needs the org path says it waits for an admin's app.
// A copy that comes later is kept; an older seal than the one held is refused; and a
// waiting delivery keeps the copy held from before.
func TestAWaitingRouteAndAnOlderSeal(t *testing.T) {
	fakeRuntimes(t)
	k := newControlKeys(t)
	root := t.TempDir()
	d, c, public := orgMachine(t, root, k)
	must(t, os.MkdirAll(d.SettingsDir, 0o755)) //nolint:gosec // G301: the mode this folder always had; only its error is new
	d.Told(wire.NotifyMachinePolicy.Name, k.signed(t, 1, map[string]any{
		"runtimes": map[string]any{"claude": map[string]any{"reach": []string{"orgKey", "gateway"}}}, "requires": []string{wire.CapHostPolicy1, wire.CapHostOrgRoutes2}}))
	waiting := testRoute(t, public, "acme", 1, wire.OrgRouteKindKey, wire.OrgRouteVendorAnthropic, "", map[string]string{"apiKey": "k1"}, "claude")
	waiting.Sealed, waiting.Waiting = map[string]wire.SealedEnvelope{}, new(true)
	deliver(t, d, waiting)
	if d.accountProfile("claude", "org:acme") != nil {
		t.Fatal("a waiting route is an account")
	}
	if e := c.callError(t, 1, "agents/start", startParams(t.TempDir(), "claude", nil)); e == nil || e.Code != wire.FailureOrgRouteMissing ||
		!strings.Contains(e.Message, "Acme acme is waiting for an admin's app to seal its key for this machine") {
		t.Fatalf("%+v", e)
	}
	// The copy comes; then seal 2 waits: seal 1 goes on.
	deliver(t, d, testRoute(t, public, "acme", 1, wire.OrgRouteKindKey, wire.OrgRouteVendorAnthropic, "", map[string]string{"apiKey": "k1"}, "claude"))
	if d.accountProfile("claude", "org:acme") == nil {
		t.Fatal("the copy was not taken")
	}
	next := testRoute(t, public, "acme", 2, wire.OrgRouteKindKey, wire.OrgRouteVendorAnthropic, "", map[string]string{"apiKey": "k2"}, "claude")
	next.Sealed, next.Waiting = map[string]wire.SealedEnvelope{}, new(true)
	deliver(t, d, next)
	if r, ok := d.heldOrgRoute("acme"); !ok || r.SealVersion != 1 {
		t.Fatalf("%+v %v", r, ok)
	}
	// Seal 2 comes; then seal 1 again, which a control plane could send back, is refused.
	deliver(t, d, testRoute(t, public, "acme", 2, wire.OrgRouteKindKey, wire.OrgRouteVendorAnthropic, "", map[string]string{"apiKey": "k2"}, "claude"))
	deliver(t, d, testRoute(t, public, "acme", 3, wire.OrgRouteKindKey, wire.OrgRouteVendorAnthropic, "", map[string]string{"apiKey": "k1"}, "claude"))
	older := testRoute(t, public, "acme", 1, wire.OrgRouteKindKey, wire.OrgRouteVendorAnthropic, "", map[string]string{"apiKey": "k1"}, "claude")
	deliver(t, d, older)
	if r, ok := d.heldOrgRoute("acme"); !ok || r.SealVersion != 3 {
		t.Fatalf("%+v %v", r, ok)
	}
	if v, ok := d.orgSecret(func() wire.DeliveredRoute { r, _ := d.heldOrgRoute("acme"); return r }(), "apiKey"); !ok || string(v) != "k1" {
		t.Fatalf("%q", v)
	}
}

// #3397: the machine makes its own token from a cloud credential, one for each route
// however many requests, a new one when the last has less than 10 minutes left, and backs
// off after one that failed; the token is in no file.
func TestTheMachineMakesItsOwnTokens(t *testing.T) {
	root := t.TempDir()
	d, _, public := orgMachine(t, root, newControlKeys(t))
	clouds := newFakeClouds(t)
	d.orgEndpoints = clouds.endpoints()
	route := testRoute(t, public, "vertex", 1, wire.OrgRouteKindVertex, "", "", map[string]string{"googleToken": "ya29.made-here"}, "claude")
	deliver(t, d, route)
	r, _ := d.heldOrgRoute("vertex")
	token := func() (string, error) { return d.routeToken(t.Context(), r, d.routeValues(&r)) }
	for range 3 {
		if got, err := token(); err != nil || got != "ya29.made-here" {
			t.Fatal(got, err)
		}
	}
	if clouds.google.Load() != 1 {
		t.Fatal(clouds.google.Load())
	}
	clouds.clock.Add(int64(52 * time.Minute))
	must(t, errOnly(token()))
	if clouds.google.Load() != 2 {
		t.Fatal("no new token near the end of the last")
	}
	// Refused: the last token goes on until it ends; tries back off 1, 2, 4 … minutes.
	clouds.refuse.Store(true)
	clouds.clock.Add(int64(52 * time.Minute))
	if got, err := token(); err != nil || got != "ya29.made-here" {
		t.Fatal(got, err)
	}
	for range 20 {
		clouds.clock.Add(int64(time.Minute))
		_, _ = token() // refused, then the old token ends: these tries fail, and the count below is what they show
	}
	if got := clouds.google.Load(); got != 3+4 {
		t.Fatalf("%d calls to Google", got)
	}
	if _, err := token(); err == nil {
		t.Fatal("an ended token was used")
	}
	if found := leaksUnder(t, "ya29.made-here", root); len(found) > 0 {
		t.Fatalf("%v", found)
	}
}

// #3397: machine/orgRouteCheck checks a route with this machine's copy.
func TestAMachineChecksARoute(t *testing.T) {
	root := t.TempDir()
	d, _, public := orgMachine(t, root, newControlKeys(t))
	const key = "sk-ant-checked-here"
	vendorAPI := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path != "/v1/models" || r.Header.Get("x-api-key") != key {
			w.WriteHeader(http.StatusUnauthorized)
			return
		}
		check(t, errOnly(w.Write([]byte(`{"data":[]}`))))
	}))
	t.Cleanup(vendorAPI.Close)
	d.orgEndpoints = &orgtoken.Endpoints{Vendor: map[wire.OrgRouteVendor]string{wire.OrgRouteVendorAnthropic: vendorAPI.URL},
		Client: vendorAPI.Client(), Now: time.Now}
	deliver(t, d, testRoute(t, public, "acme", 1, wire.OrgRouteKindKey, wire.OrgRouteVendorAnthropic, "", map[string]string{"apiKey": key}, "claude"),
		testRoute(t, public, "wrong", 1, wire.OrgRouteKindKey, wire.OrgRouteVendorAnthropic, "", map[string]string{"apiKey": "sk-ant-wrong"}, "claude"))
	ask := func(id string) wire.OrgRouteCheck {
		got, ok := d.Asked(wire.CallMachineOrgRouteCheck.Name, []byte(`{"id":"`+id+`"}`))
		if !ok {
			t.Fatal("not answered")
		}
		return got.(wire.OrgRouteCheck)
	}
	if check := ask("acme"); !check.Ok {
		t.Fatalf("%+v", check)
	}
	if check := ask("wrong"); check.Ok || !strings.Contains(check.Words, "refused the key (401)") || strings.Contains(check.Words, "sk-ant") {
		t.Fatalf("%+v", check)
	}
	if check := ask("none"); check.Ok || !strings.Contains(check.Words, "does not hold") {
		t.Fatalf("%+v", check)
	}
}
