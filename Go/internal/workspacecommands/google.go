package workspacecommands

import (
	"bytes"
	"context"
	"crypto/rsa"
	"crypto/sha256"
	"crypto/x509"
	"encoding/hex"
	"encoding/json"
	"encoding/pem"
	"errors"
	"io"
	"net/http"
	"net/url"
	"regexp"
	"strings"
	"sync"
	"time"

	"github.com/golang-jwt/jwt/v5"
	"golang.org/x/oauth2"
	"golang.org/x/oauth2/google"
)

// GoogleSecret is the secret a Google Cloud request reads (#1346): a service account's
// whole JSON key.
const GoogleSecret = "GOOGLE_SERVICE_ACCOUNT_KEY"

// GoogleOAuthSecret is a Google sign-in's access token (#9935), which the machine that
// carries the provider refreshes before a call (provideroauth).
const GoogleOAuthSecret = "GOOGLE_OAUTH_ACCESS_TOKEN" //nolint:gosec // G101: a secret's name

// GoogleCredentialConfigSecret is a workload identity federation credential configuration
// (#9935): an external_account JSON file. It holds no secret, but it is kept with the rest.
const GoogleCredentialConfigSecret = "GOOGLE_CREDENTIAL_CONFIG" //nolint:gosec // G101: a secret's name

// GoogleMetadata is the Compute Engine metadata server (#9932): on a Compute Engine VM it
// gives the attached service account's email and tokens, with no secret.
const GoogleMetadata = "http://metadata.google.internal"

// GoogleAuth is how a request to Google Cloud is authorised: an OAuth access token for the
// scope, which the service account's key gets by a signed JWT (RFC 7523), kept until just
// before it ends. When Attached (#9932), the token is the attached service account's, from
// the metadata server of the Compute Engine VM that carries the provider: no secret.
type GoogleAuth struct {
	Scope    string
	Attached bool
	// Metadata is the metadata server's address; GoogleMetadata when "".
	Metadata string
	// OAuth (#9935): the token is a Google sign-in's, GoogleOAuthSecret, which the carrier
	// keeps fresh.
	OAuth bool
	// Federation (#9935): the token comes from Google's STS for the subject token that the
	// credential configuration in GoogleCredentialConfigSecret names.
	Federation bool
	// STS is a test's address for Google's STS and IAM credentials; Google's when "".
	STS string
}

// Secret is the secret auth reads, or "" for none (attached).
func (a *GoogleAuth) Secret() string {
	switch {
	case a.Attached:
		return ""
	case a.OAuth:
		return GoogleOAuthSecret
	case a.Federation:
		return GoogleCredentialConfigSecret
	}
	return GoogleSecret
}

// The scopes that let a token use Compute Engine (#9932).
const (
	googleComputeScope  = "https://www.googleapis.com/auth/compute"
	googlePlatformScope = "https://www.googleapis.com/auth/cloud-platform"
)

// GoogleScopesAllowCompute says a VM's access scopes let its attached account use Compute
// Engine (#9932).
func GoogleScopesAllowCompute(scopes []string) bool {
	for _, s := range scopes {
		if s == googleComputeScope || s == googlePlatformScope {
			return true
		}
	}
	return false
}

// GoogleKeyAccount is the service account a JSON key is for (#9932), or "" when it is not one.
func GoogleKeyAccount(key string) string {
	var account serviceAccount
	if json.Unmarshal([]byte(key), &account) != nil {
		return ""
	}
	return account.Email
}

// GoogleIdentity is the identity attached to the Compute Engine VM that asks (#9932): its
// service account's email, its project and its access scopes.
type GoogleIdentity struct {
	Account string
	Project string
	Scopes  []string
}

// AttachedGoogle asks the metadata server at metadata ("" for GoogleMetadata) for the
// identity attached to this machine (#9932). ok is false when no metadata server answers
// as Google's does: this machine is not a Compute Engine VM, or it has no service account.
// fetch is Fetch when nil.
func AttachedGoogle(metadata string, fetch func(*http.Request, time.Duration) (int, http.Header, []byte, error),
	deadline time.Duration) (identity GoogleIdentity, ok bool) {
	if metadata == "" {
		metadata = GoogleMetadata
	}
	if fetch == nil {
		fetch = Fetch
	}
	read := func(path string) (string, bool) {
		request, err := http.NewRequestWithContext(context.Background(), http.MethodGet,
			strings.TrimRight(metadata, "/")+"/computeMetadata/v1/"+path, http.NoBody)
		if err != nil {
			return "", false
		}
		request.Header.Set("Metadata-Flavor", "Google")
		status, header, answer, err := fetch(request, deadline)
		if err != nil || status != http.StatusOK || header.Get("Metadata-Flavor") != "Google" {
			return "", false
		}
		return strings.TrimSpace(string(answer)), true
	}
	account, ok := read("instance/service-accounts/default/email")
	if !ok || account == "" {
		return GoogleIdentity{}, false
	}
	identity.Account = account
	identity.Project, _ = read("project/project-id")
	if scopes, found := read("instance/service-accounts/default/scopes"); found {
		identity.Scopes = strings.Fields(scopes)
	}
	return identity, true
}

// GoogleRefusalCode is the credential state a Google refusal in words stands for (#9932,
// specs/7796-gce-guided-setup §3.4), or "" for none: disconnected, scope_missing,
// api_disabled, billing_disabled or permission_denied.
func GoogleRefusalCode(words string) string {
	lower := strings.ToLower(words)
	refused := strings.Contains(lower, " answered 400") || strings.Contains(lower, " answered 403")
	switch {
	case strings.Contains(words, "(QUOTA_EXCEEDED)"), strings.Contains(words, "(ZONE_RESOURCE_POOL_EXHAUSTED)"),
		strings.Contains(words, "(alreadyExists)"):
		// A make's refusal in the preset's words (#9933): the credential is as it was.
		return ""
	case refused && (strings.Contains(lower, "billing account") || strings.Contains(lower, "billing must be enabled") ||
		strings.Contains(lower, "requires billing") || strings.Contains(lower, "billing_disabled")):
		return "billing_disabled"
	case strings.Contains(lower, "invalid_grant"), strings.Contains(lower, " answered 401"):
		return "disconnected"
	case !strings.Contains(lower, " answered 403"):
		return ""
	case strings.Contains(lower, "insufficient authentication scopes"), strings.Contains(lower, "access_token_scope_insufficient"):
		return "scope_missing"
	case strings.Contains(lower, "accessnotconfigured"), strings.Contains(lower, "has not been used in project"),
		strings.Contains(lower, "it is disabled"), strings.Contains(lower, "service_disabled"):
		return "api_disabled"
	default:
		return "permission_denied"
	}
}

// googleAuthToken is the token for a request's GoogleAuth: the attached account's, a
// sign-in's, one from a credential configuration, or the key's. secret is auth.Secret()'s value.
func (p *Provider) googleAuthToken(auth *GoogleAuth, secret string, deadline time.Duration) (string, error) {
	switch {
	case auth.Attached:
		return p.attachedToken(auth, deadline)
	case auth.OAuth:
		return secret, nil
	case auth.Federation:
		return p.federationToken(auth, secret, deadline)
	}
	return p.googleToken(secret, auth.Scope, deadline)
}

// credentialConfig is what a credential configuration file says that is checked here.
type credentialConfig struct {
	Type           string `json:"type"`
	Audience       string `json:"audience"`
	TokenURL       string `json:"token_url"`
	Impersonation  string `json:"service_account_impersonation_url"`
	UniverseDomain string `json:"universe_domain"`
	Source         *struct {
		File          string          `json:"file"`
		URL           string          `json:"url"`
		EnvironmentID string          `json:"environment_id"`
		Executable    json.RawMessage `json:"executable"`
	} `json:"credential_source"`
}

// The Google addresses a credential configuration may send its subject token to.
const (
	googleSTS         = "https://sts.googleapis.com/"
	googleCredentials = "https://iamcredentials.googleapis.com/" //nolint:gosec // G101: an address, not a credential
)

var impersonatedAccount = regexp.MustCompile(`/serviceAccounts/([^/:]+):generateAccessToken$`)

// GoogleFederationAccount checks a credential configuration file (#9935) and gives whose it
// is: the service account it impersonates, else its pool and provider. sts is a test's
// address for Google's ("" for Google's own). The file must be external_account, send the
// subject token only to Google's STS (and the service account's token to Google's IAM
// credentials), and not run a program: a file is data, and Dragon Rider runs no command it names.
func GoogleFederationAccount(config, sts string) (string, error) {
	var c credentialConfig
	if json.Unmarshal([]byte(config), &c) != nil || c.Type != "external_account" {
		return "", errors.New("isn't a credential configuration file (type external_account)")
	}
	if c.Audience == "" || c.Source == nil {
		return "", errors.New("has no audience or no credential_source: download it again from Google Cloud")
	}
	if len(c.Source.Executable) > 0 && string(c.Source.Executable) != "null" {
		return "", errors.New("runs a program for its subject token, which Dragon Rider doesn't do: use a file, a URL or AWS as its source")
	}
	if c.Source.File == "" && c.Source.URL == "" && c.Source.EnvironmentID == "" {
		return "", errors.New("names no source for its subject token: a file, a URL or AWS")
	}
	if c.UniverseDomain != "" && c.UniverseDomain != "googleapis.com" {
		return "", errors.New("is for another Google universe than googleapis.com")
	}
	allowed := func(address, google string) bool {
		if sts != "" {
			return strings.HasPrefix(address, strings.TrimRight(sts, "/")+"/")
		}
		return strings.HasPrefix(address, google)
	}
	if c.TokenURL != "" && !allowed(c.TokenURL, googleSTS) {
		return "", errors.New("sends its subject token to " + c.TokenURL + ", not to Google's STS")
	}
	if c.Impersonation != "" && !allowed(c.Impersonation, googleCredentials) {
		return "", errors.New("asks " + c.Impersonation + " for its service account's token, not Google")
	}
	if m := impersonatedAccount.FindStringSubmatch(c.Impersonation); m != nil {
		return m[1], nil
	}
	for _, pool := range []string{"workloadIdentityPools/", "workforcePools/"} {
		if i := strings.Index(c.Audience, pool); i >= 0 {
			return c.Audience[i:], nil
		}
	}
	return c.Audience, nil
}

// federationToken is an access token for a credential configuration (#9935), by Google's own
// external_account flow (golang.org/x/oauth2/google): it reads the subject token from the
// source the file names, trades it at Google's STS, and impersonates the service account
// when the file says so. The one kept, or a new one.
func (p *Provider) federationToken(auth *GoogleAuth, config string, deadline time.Duration) (string, error) {
	if _, err := GoogleFederationAccount(config, auth.STS); err != nil {
		return "", Failure{Reason: "Its " + GoogleCredentialConfigSecret + " secret " + err.Error() + "."}
	}
	sum := sha256.Sum256([]byte(config))
	id := "federation " + hex.EncodeToString(sum[:8]) + " " + auth.Scope
	if kept, ok := p.google.get(id); ok {
		return kept, nil
	}
	fetch := p.Fetch
	if fetch == nil {
		fetch = Fetch
	}
	ctx, cancel := context.WithTimeout(context.Background(), deadline)
	defer cancel()
	ctx = context.WithValue(ctx, oauth2.HTTPClient, &http.Client{Transport: fetchTransport{fetch: fetch, deadline: deadline}})
	credentials, err := google.CredentialsFromJSONWithTypeAndParams(ctx, []byte(config), google.ExternalAccount,
		google.CredentialsParams{Scopes: []string{auth.Scope}})
	if err != nil {
		return "", Failure{Reason: "Its credential configuration can't be used: " + err.Error()}
	}
	token, err := credentials.TokenSource.Token()
	if err != nil {
		return "", Failure{Reason: "It can't get a token from Google's STS: " + err.Error()}
	}
	life := time.Until(token.Expiry)
	if token.Expiry.IsZero() || life <= 0 {
		life = time.Hour
	}
	if life > time.Minute {
		p.google.put(id, token.AccessToken, life)
	}
	return token.AccessToken, nil
}

// fetchTransport sends the library's requests through Fetch, as the preset's own are sent.
type fetchTransport struct {
	fetch    func(*http.Request, time.Duration) (int, http.Header, []byte, error)
	deadline time.Duration
}

func (t fetchTransport) RoundTrip(request *http.Request) (*http.Response, error) {
	status, header, body, err := t.fetch(request, t.deadline)
	if err != nil {
		return nil, err
	}
	if header == nil {
		header = http.Header{}
	}
	return &http.Response{StatusCode: status, Status: http.StatusText(status), Header: header,
		Body: io.NopCloser(bytes.NewReader(body)), ContentLength: int64(len(body)), Request: request}, nil
}

// attachedToken is an access token of the service account attached to this VM, from its
// metadata server (#9932): the one kept, or a new one. Its scopes are the VM's access scopes.
func (p *Provider) attachedToken(auth *GoogleAuth, deadline time.Duration) (string, error) {
	metadata := auth.Metadata
	if metadata == "" {
		metadata = GoogleMetadata
	}
	id := "attached " + metadata
	if kept, ok := p.google.get(id); ok {
		return kept, nil
	}
	const noToken = "It can't get a token from this machine's Compute Engine metadata server" //nolint:gosec // words, not a credential
	request, err := http.NewRequestWithContext(context.Background(), http.MethodGet,
		strings.TrimRight(metadata, "/")+"/computeMetadata/v1/instance/service-accounts/default/token", http.NoBody)
	if err != nil {
		return "", Failure{Reason: noToken + "."}
	}
	request.Header.Set("Metadata-Flavor", "Google")
	fetch := p.Fetch
	if fetch == nil {
		fetch = Fetch
	}
	status, _, answer, err := fetch(request, deadline)
	if err != nil {
		return "", Failure{Reason: noToken + ": it can't be reached. Is the machine that carries it a Compute Engine VM?", Again: true}
	}
	if status < 200 || status > 299 {
		return "", Failure{Reason: noToken + ": " + refusal(status, answer, "the metadata server"), Status: status}
	}
	token, life, ok := tokenOf(answer)
	if !ok {
		return "", Failure{Reason: noToken + ": it gave none."}
	}
	if life <= time.Minute {
		// The metadata server gives a token that ends soon only when it has a new one ready.
		life = 2 * time.Minute
	}
	p.google.put(id, token, life)
	return token, nil
}

// tokenOf is a token answer's access token and life (0 when it says none).
func tokenOf(answer []byte) (token string, life time.Duration, ok bool) {
	var got struct {
		Token   string `json:"access_token"`
		Expires int    `json:"expires_in"`
	}
	if json.Unmarshal(answer, &got) != nil || got.Token == "" {
		return "", 0, false
	}
	return got.Token, time.Duration(got.Expires) * time.Second, true
}

// get is the token kept for id while it lasts.
func (g *googleTokens) get(id string) (string, bool) {
	g.mu.Lock()
	defer g.mu.Unlock()
	if kept, ok := g.kept[id]; ok && time.Now().Before(kept.until) {
		return kept.value, true
	}
	return "", false
}

// put keeps token for id until a minute before its life ends.
func (g *googleTokens) put(id, token string, life time.Duration) {
	g.mu.Lock()
	defer g.mu.Unlock()
	if g.kept == nil {
		g.kept = map[string]googleToken{}
	}
	g.kept[id] = googleToken{value: token, until: time.Now().Add(life - time.Minute)}
}

// serviceAccount is what a key gives: who it is, its private key, and where tokens come from.
type serviceAccount struct {
	Email    string `json:"client_email"`
	Key      string `json:"private_key"`
	TokenURI string `json:"token_uri"`
}

// googleTokens keeps each account's token per scope.
type googleTokens struct {
	mu   sync.Mutex
	kept map[string]googleToken
}

type googleToken struct {
	value string
	until time.Time
}

// token is an access token for the key and scope: the one kept, or a new one.
func (p *Provider) googleToken(key string, scope string, deadline time.Duration) (string, error) {
	var account serviceAccount
	if err := json.Unmarshal([]byte(key), &account); err != nil || account.Email == "" || account.Key == "" {
		return "", Failure{Reason: "Its " + GoogleSecret + " secret isn't a service account's JSON key."}
	}
	if account.TokenURI == "" {
		account.TokenURI = "https://oauth2.googleapis.com/token"
	}
	parsed, err := url.Parse(account.TokenURI)
	if err != nil || (parsed.Scheme != "https" && parsed.Scheme != "http") || parsed.Host == "" {
		return "", Failure{Reason: "Its service account key's token_uri isn't a web address."}
	}
	id := account.Email + " " + scope
	if kept, ok := p.google.get(id); ok {
		return kept, nil
	}
	assertion, err := googleJWT(account, scope, time.Now())
	if err != nil {
		return "", Failure{Reason: "Its service account key can't sign: " + err.Error()}
	}
	form := url.Values{"grant_type": {"urn:ietf:params:oauth:grant-type:jwt-bearer"}, "assertion": {assertion}}
	request, err := http.NewRequest(http.MethodPost, account.TokenURI, strings.NewReader(form.Encode()))
	if err != nil {
		return "", Failure{Reason: "Its service account key's token_uri can't be asked."}
	}
	request.Header.Set("Content-Type", "application/x-www-form-urlencoded")
	fetch := p.Fetch
	if fetch == nil {
		fetch = Fetch
	}
	status, _, answer, err := fetch(request, deadline)
	if err != nil {
		return "", Failure{Reason: "It can't get a token: " + parsed.Host + " can't be reached."}
	}
	if status < 200 || status > 299 {
		var said struct {
			Error       string `json:"error"`
			Description string `json:"error_description"`
		}
		_ = json.Unmarshal(answer, &said)
		words := strings.TrimSpace(said.Error + ": " + said.Description)
		if said.Error == "" {
			words = http.StatusText(status)
		}
		return "", Failure{Reason: "It can't get a token: " + parsed.Host + " answered " + words}
	}
	token, life, ok := tokenOf(answer)
	if !ok {
		return "", Failure{Reason: "It can't get a token: " + parsed.Host + " gave none."}
	}
	if life <= 0 {
		life = time.Hour
	}
	p.google.put(id, token, life)
	return token, nil
}

// googleJWT is the signed assertion a service account trades for a token: RS256 over
// {iss, scope, aud, iat, exp}, for an hour.
func googleJWT(account serviceAccount, scope string, now time.Time) (string, error) {
	block, _ := pem.Decode([]byte(account.Key))
	if block == nil {
		return "", errString("its private_key isn't PEM")
	}
	parsed, err := x509.ParsePKCS8PrivateKey(block.Bytes)
	if err != nil {
		if rsaKey, err1 := x509.ParsePKCS1PrivateKey(block.Bytes); err1 == nil {
			parsed = rsaKey
		} else {
			return "", errString("its private_key isn't an RSA key")
		}
	}
	key, ok := parsed.(*rsa.PrivateKey)
	if !ok {
		return "", errString("its private_key isn't an RSA key")
	}
	claims := jwt.MapClaims{"iss": account.Email, "scope": scope, "aud": account.TokenURI,
		"iat": now.Unix(), "exp": now.Add(time.Hour).Unix()}
	return jwt.NewWithClaims(jwt.SigningMethodRS256, claims).SignedString(key)
}

type errString string

func (e errString) Error() string { return string(e) }
