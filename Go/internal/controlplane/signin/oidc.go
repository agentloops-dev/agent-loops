// Package signin checks a person's sign-in with Google, Apple or GitHub (#995, spec 736
// FR-008 to FR-015). The client signs in with the app's own client id and sends what it
// got; this package checks it and says who it names. Nothing here keeps or logs a token.
package signin

import (
	"bytes"
	"context"
	"crypto/sha256"
	"crypto/subtle"
	"encoding/base64"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"slices"
	"strings"
	"sync"
	"time"

	"github.com/coreos/go-oidc/v3/oidc"
)

// Providers, as a sign-in's provider says them.
const (
	Google = "google"
	Apple  = "apple"
	GitHub = "github"
)

// Skew is how far the control plane's clock may be from the provider's (spec 736, edge
// cases).
const Skew = 5 * time.Minute

// Refused is a sign-in that is not good, with the reason a person reads.
type Refused struct{ Reason string }

func (r *Refused) Error() string { return r.Reason }

func refuse(format string, args ...any) error { return &Refused{fmt.Sprintf(format, args...)} }

// Unavailable is a provider that could not be reached or answered wrongly: the sign-in is
// neither good nor bad, and the person is told why (FR-015).
type Unavailable struct{ Reason string }

func (u *Unavailable) Error() string { return u.Reason }

// IsRefused says err is a sign-in that is not good.
func IsRefused(err error) bool {
	var r *Refused
	return errors.As(err, &r)
}

// IsUnavailable says err is a provider that could not be asked.
func IsUnavailable(err error) bool {
	var u *Unavailable
	return errors.As(err, &u)
}

// Nonce is what a client signs in with on one connection to one control plane (R2):
// SHA-256 of the control plane's key id and the hello's nonce, in hex. A token made for
// another control plane, or for an earlier connection, names another nonce.
func Nonce(controlKeyID string, helloNonce []byte) string {
	h := sha256.New()
	h.Write([]byte("agents-signin-v1\x00"))
	h.Write([]byte(controlKeyID))
	h.Write([]byte{0})
	h.Write(helloNonce)
	return hex.EncodeToString(h.Sum(nil))
}

// Claims are what a checked ID token says of its person.
type Claims struct {
	Subject       string
	Email         string
	EmailVerified bool
	// Google Workspace's domain, for an allowed domain (FR-006); "" for any other account.
	Domain string
	Name   string
	// Tenant is Entra's tid; "" for another provider.
	Tenant string
	// Raw is every claim as it came, for an org provider's account claim (D5).
	Raw map[string]json.RawMessage
}

// Claim is a claim as a string: one that is a string, or a number written as one.
func (c *Claims) Claim(name string) string {
	raw, ok := c.Raw[name]
	if !ok {
		return ""
	}
	var s string
	if json.Unmarshal(raw, &s) == nil {
		return s
	}
	var n json.Number
	if json.Unmarshal(raw, &n) == nil {
		return n.String()
	}
	return ""
}

// OIDC checks the ID tokens of one issuer: its signature against the issuer's JWKS, iss,
// aud, the expiry and the nonce.
type OIDC struct {
	Provider string
	// Issuers are the iss values the issuer signs with (Google has two).
	Issuers []string
	// Audiences are the app's own client ids (FR-012).
	Audiences []string
	JWKSURL   string
	HTTP      *http.Client
	Now       func() time.Time
	// Name is the provider as people read it, for an org provider (#1002); "" is Title.
	Name string
	// Algs are what ID tokens may be signed with; none is RS256 alone (Google, Apple). An
	// org provider takes RS256 and ES256 (research R1).
	Algs []string
	// Discovery, when set, is the issuer's discovery document (#1002), whose metadata
	// names the key set that checks the tokens. Without it, JWKSURL does.
	Discovery *Discovery

	mu       sync.Mutex
	verifier *oidc.IDTokenVerifier
	// jwks, kids and fetched are the JWKS read last, the key ids it had, and when it was
	// read: an unknown key id within a minute reads nothing, so a stream of made-up ids
	// cannot hammer the provider (#995).
	jwks    []byte
	kids    map[string]bool
	fetched time.Time
}

// GoogleOIDC is Google's issuer, for the app's client ids.
func GoogleOIDC(audiences []string) *OIDC {
	return &OIDC{Provider: Google, Issuers: []string{"https://accounts.google.com", "accounts.google.com"},
		Audiences: audiences, JWKSURL: "https://www.googleapis.com/oauth2/v3/certs"}
}

// AppleOIDC is Apple's issuer, for the app's bundle ids and Services id.
func AppleOIDC(audiences []string) *OIDC {
	return &OIDC{Provider: Apple, Issuers: []string{"https://appleid.apple.com"}, Audiences: audiences,
		JWKSURL: "https://appleid.apple.com/auth/keys"}
}

func (o *OIDC) now() time.Time {
	if o.Now != nil {
		return o.Now()
	}
	return time.Now()
}

func (o *OIDC) client() *http.Client {
	if o.HTTP != nil {
		return o.HTTP
	}
	return &http.Client{Timeout: 10 * time.Second}
}

func (o *OIDC) algs() []string {
	if len(o.Algs) > 0 {
		return o.Algs
	}
	return []string{"RS256"}
}

// refetchAfter is how soon an unknown key id reads the JWKS again: a provider's new key
// works with no restart (#995).
const refetchAfter = time.Minute

// tokenVerifier is go-oidc's check of the signature and the expiry, kept for as long as
// this checker is.
func (o *OIDC) tokenVerifier() *oidc.IDTokenVerifier {
	o.mu.Lock()
	defer o.mu.Unlock()
	if o.verifier != nil {
		return o.verifier
	}
	config := &oidc.Config{
		// The issuer and the audience are checked below: one issuer may sign with two
		// names (Google), and a token may be made for any of the app's ids (Apple).
		SkipIssuerCheck:   true,
		SkipClientIDCheck: true,
		// Only what the provider signs with: never "none", never a key the token brings.
		SupportedSigningAlgs: o.algs(),
		// A clock a little behind the provider's made its token good, not bad (spec 736).
		Now: func() time.Time { return o.now().Add(-Skew) },
	}
	ctx := oidc.ClientContext(context.Background(), o.keysClient(true))
	if o.Discovery != nil && o.Discovery.config.JWKSURL != "" {
		o.verifier = o.Discovery.config.NewProvider(ctx).Verifier(config)
		return o.verifier
	}
	issuer := ""
	if len(o.Issuers) > 0 {
		issuer = o.Issuers[0]
	}
	o.verifier = oidc.NewVerifier(issuer, oidc.NewRemoteKeySet(ctx, o.jwksURL()), config)
	return o.verifier
}

// jwksURL is where the issuer's keys are: the discovery document's, or the one given.
func (o *OIDC) jwksURL() string {
	if o.JWKSURL != "" {
		return o.JWKSURL
	}
	if o.Discovery != nil {
		return o.Discovery.JWKSURI
	}
	return ""
}

// keysClient reads the JWKS. With cached, a read within a minute is answered from the
// JWKS read last, as the keys kept are: a token whose signature is wrong makes the key
// set read again, and that must not be a call to the provider for each attempt.
func (o *OIDC) keysClient(cached bool) *http.Client {
	c := *o.client()
	base := c.Transport
	if base == nil {
		base = http.DefaultTransport
	}
	c.Transport = &keysRead{base: base, o: o, cached: cached}
	return &c
}

// keysRead is the client's transport as the key set reads the JWKS with: a read records
// the keys and when, and gives back the keys kept when they are a minute old at most.
type keysRead struct {
	base   http.RoundTripper
	o      *OIDC
	cached bool
}

func (t *keysRead) RoundTrip(req *http.Request) (*http.Response, error) {
	if t.cached {
		if b, ok := t.o.keysKept(); ok {
			return &http.Response{StatusCode: http.StatusOK, Status: "200 OK", Request: req,
				Header: http.Header{"Content-Type": {"application/json"}}, Body: io.NopCloser(bytes.NewReader(b))}, nil
		}
	}
	resp, err := t.base.RoundTrip(req)
	if err != nil || resp.StatusCode != http.StatusOK {
		return resp, err
	}
	b, err := io.ReadAll(resp.Body)
	closeErr := resp.Body.Close()
	if err != nil {
		return nil, err
	}
	if closeErr != nil {
		return nil, closeErr
	}
	resp.Body = io.NopCloser(bytes.NewReader(b))
	t.o.recordKeys(b)
	return resp, nil
}

func (o *OIDC) recordKeys(b []byte) {
	var set struct {
		Keys []struct {
			Kid string `json:"kid"`
		} `json:"keys"`
	}
	if json.Unmarshal(b, &set) != nil || len(set.Keys) == 0 {
		return
	}
	kids := make(map[string]bool, len(set.Keys))
	for _, k := range set.Keys {
		kids[k.Kid] = true
	}
	o.mu.Lock()
	o.jwks, o.kids, o.fetched = b, kids, o.now()
	o.mu.Unlock()
}

// keysKept is the JWKS read last, if that was a minute ago at most.
func (o *OIDC) keysKept() ([]byte, bool) {
	o.mu.Lock()
	defer o.mu.Unlock()
	if len(o.jwks) == 0 || o.fetched.IsZero() || o.now().Sub(o.fetched) >= refetchAfter {
		return nil, false
	}
	return o.jwks, true
}

// knownKid says the JWKS as last read had that key id.
func (o *OIDC) knownKid(kid string) bool {
	o.mu.Lock()
	defer o.mu.Unlock()
	return o.kids[kid]
}

// readKeysRecently says the JWKS was read within the last minute.
func (o *OIDC) readKeysRecently() bool {
	o.mu.Lock()
	defer o.mu.Unlock()
	return !o.fetched.IsZero() && o.now().Sub(o.fetched) < refetchAfter
}

// Check checks an ID token against the nonce this connection gave, and says who it names.
func (o *OIDC) Check(ctx context.Context, token, nonce string) (*Claims, error) {
	parts := strings.Split(token, ".")
	if len(parts) != 3 {
		return nil, refuse("That is not an ID token.")
	}
	var header struct {
		Alg string `json:"alg"`
		Kid string `json:"kid"`
	}
	if err := decodePart(parts[0], &header); err != nil {
		return nil, refuse("That is not an ID token.")
	}
	algs := o.algs()
	if !slices.Contains(algs, header.Alg) {
		return nil, refuse("The ID token is signed with %q, not %s.", header.Alg, strings.Join(algs, " or "))
	}
	// A key id the provider did not have a minute ago fetches nothing: a stream of
	// made-up ids cannot hammer the provider (#995).
	if !o.knownKid(header.Kid) && o.readKeysRecently() {
		return nil, refuse("The ID token's signature is not %s's.", o.title())
	}
	checked, err := o.tokenVerifier().Verify(ctx, token)
	if err != nil {
		return nil, o.unchecked(err)
	}
	if !slices.Contains(o.Issuers, checked.Issuer) {
		return nil, refuse("The ID token is not from %s.", o.title())
	}
	if !slices.ContainsFunc(checked.Audience, func(a string) bool { return slices.Contains(o.Audiences, a) }) {
		return nil, refuse("The ID token was made for another app.")
	}
	if !checked.IssuedAt.IsZero() && checked.IssuedAt.After(o.now().Add(Skew)) {
		return nil, refuse("The ID token is from the future. Check this machine's clock.")
	}
	if nonce == "" || subtle.ConstantTimeCompare([]byte(checked.Nonce), []byte(nonce)) != 1 {
		return nil, refuse("The ID token was made for another sign-in. Sign in again.")
	}
	if checked.Subject == "" {
		return nil, refuse("The ID token names nobody.")
	}
	var claims struct {
		Email         string          `json:"email"`
		EmailVerified json.RawMessage `json:"email_verified"`
		HD            string          `json:"hd"`
		Name          string          `json:"name"`
		Tid           string          `json:"tid"`
	}
	if err := checked.Claims(&claims); err != nil {
		return nil, refuse("The ID token's claims are not readable.")
	}
	var raw map[string]json.RawMessage
	if err := checked.Claims(&raw); err != nil {
		return nil, refuse("The ID token's claims are not readable.")
	}
	verified := string(claims.EmailVerified) == "true" || string(claims.EmailVerified) == `"true"`
	return &Claims{Subject: checked.Subject, Email: claims.Email, EmailVerified: verified, Domain: claims.HD, Name: claims.Name,
		Tenant: claims.Tid, Raw: raw}, nil
}

// unchecked says why go-oidc would not check an ID token: it has expired, it is from the
// future, the provider's keys could not be read (not the person's fault), or it is not
// signed by the provider.
func (o *OIDC) unchecked(err error) error {
	var expired *oidc.TokenExpiredError
	switch {
	case errors.As(err, &expired):
		return refuse("The ID token has expired. If it was just made, check this machine's clock.")
	case strings.Contains(err.Error(), "before the nbf"):
		return refuse("The ID token is from the future. Check this machine's clock.")
	case strings.Contains(err.Error(), "fetching keys"):
		return o.unavailable()
	}
	return refuse("The ID token's signature is not %s's.", o.title())
}

func (o *OIDC) unavailable() *Unavailable {
	return &Unavailable{fmt.Sprintf("%s's keys could not be read, so sign-in with %s is not available now. Try again later.",
		o.title(), o.title())}
}

func (o *OIDC) title() string {
	if o.Name != "" {
		return o.Name
	}
	return Title(o.Provider)
}

func decodePart(part string, v any) error {
	b, err := base64.RawURLEncoding.DecodeString(part)
	if err != nil {
		return err
	}
	d := json.NewDecoder(strings.NewReader(string(b)))
	d.UseNumber()
	return d.Decode(v)
}

// Keys is how many signing keys the issuer's JWKS has now, read again (FR-004).
func (o *OIDC) Keys(ctx context.Context) (int, error) {
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, o.jwksURL(), nil)
	if err != nil {
		return 0, o.unavailable()
	}
	resp, err := o.keysClient(false).Do(req)
	if err != nil {
		return 0, o.unavailable()
	}
	defer resp.Body.Close()
	if resp.StatusCode != http.StatusOK {
		return 0, o.unavailable()
	}
	var set struct {
		Keys []struct {
			Use string `json:"use"`
		} `json:"keys"`
	}
	if json.NewDecoder(io.LimitReader(resp.Body, 1<<20)).Decode(&set) != nil {
		return 0, o.unavailable()
	}
	n := 0
	for _, k := range set.Keys {
		if k.Use == "" || k.Use == "sig" {
			n++
		}
	}
	if n == 0 {
		return 0, o.unavailable()
	}
	return n, nil
}

// Title is a provider as the screen says it.
func Title(provider string) string {
	switch provider {
	case Google:
		return "Google"
	case Apple:
		return "Apple"
	case GitHub:
		return "GitHub"
	}
	return provider
}
