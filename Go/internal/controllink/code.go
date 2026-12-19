package controllink

import (
	"crypto/rand"
	"encoding/base64"
	"encoding/hex"
	"errors"
	"fmt"
	"net/url"
	"slices"
	"strconv"
	"strings"
	"time"
)

// CodeLifetime is how long a code works: five minutes, once.
const CodeLifetime = 5 * time.Minute

// JoinRetryWindow bounds a host's retries with one code after its first network error.
const JoinRetryWindow = 15 * time.Minute

// JoinExpiryFile holds the id of a code the control plane reported expired.
const JoinExpiryFile = "control-join-expired"

// Code is ControlCode, version 2, 3 or 4: what a new client or host needs and nothing more.
//
//	agents-control:2:<c|h>:-:<key>:<secret>:<url>:<pin or ->:<name>
//	agents-control:3:<c|h>:-:<key>:<secret>:<url>:<pin or ->:<name>:<personKey or ->
//	agents-control:4:h:-:<key>:<secret>:<url>:<pin or ->:<name>:<personKey or ->:<invite>:<person>:<count>:<head>
//
// with the key and the secret in base64url, and the URL and name percent-encoded. The
// fourth field was a client's grant; every client may do everything now (#111), so it is
// always "-" and not read. The pin is the SHA-256 of the certificate's public key,
// base64url, when that certificate is not publicly trusted. A version 1 code (a list of
// addresses) is not read: no control plane has made one since the first build. Version 3
// (#2957, research R3 path 1) adds a tenth field, the person key's public half in
// base64url, so a host code from the person's own Mac window pins it (PinFromJoinCode); "-"
// when the code carries none, as every version 2 code does. Version 4 (#3491,
// specs/3399-machine-lock D3) is a host code a signer added an invite to: the invite's
// private key (32 bytes, base64url), and the lock as it stood after the invite (the
// person, percent-encoded, the count of entries and the head, base64url). The control
// plane makes a version 2 code; the person's client adds the rest before it shows it, so
// the invite key never goes through the control plane.
type Code struct {
	Host       bool
	ControlKey []byte // X9.63, 65 bytes
	Secret     []byte // a 16-byte id and a 16-byte tag
	URL        string
	Pin        string // "" for none
	Name       string
	// PersonKey is the person key's public half (X9.63), present only on a version 3 host
	// code the person's own Mac window made (research R3 path 1). nil for none.
	PersonKey []byte
	// Invite is the private key of an invite on the person's lock (version 4), and Lock the
	// lock's pin as it stood after it: the machine signs its own addMachine with the one and
	// pins the other. nil for none.
	Invite []byte
	Lock   *LockPin
}

// LockPin is where a person's lock stood when a code was made: whose, its count of
// entries and its head (machinelock.Pin, kept here so controllink does not import it).
type LockPin struct {
	Person string
	Count  int
	Head   []byte
}

// Text is the code as one line, to paste or to put in a QR code: version 4 with an invite,
// version 3 when PersonKey is set, version 2 otherwise, so a code that carries neither keeps
// working with an older copy that only reads version 2.
func (c *Code) Text() string {
	kind := "c"
	if c.Host {
		kind = "h"
	}
	pin := c.Pin
	if pin == "" {
		pin = "-"
	}
	fields := []string{"agents-control", "2", kind, "-", B64URL(c.ControlKey), B64URL(c.Secret),
		escape(c.URL), pin, escape(c.Name)}
	if len(c.PersonKey) > 0 || len(c.Invite) > 0 {
		fields[1] = "3"
		personKey := "-"
		if len(c.PersonKey) > 0 {
			personKey = B64URL(c.PersonKey)
		}
		fields = append(fields, personKey)
	}
	if len(c.Invite) > 0 && c.Lock != nil {
		fields[1] = "4"
		fields = append(fields, B64URL(c.Invite), escape(c.Lock.Person), strconv.Itoa(c.Lock.Count), B64URL(c.Lock.Head))
	}
	return strings.Join(fields, ":")
}

// ParseCode reads a version 2, 3 or 4 code back from its text; whitespace around it, as a
// paste brings, is let go.
func ParseCode(text string) (*Code, error) {
	parts := strings.Split(strings.TrimSpace(text), ":")
	v4 := len(parts) == 14 && parts[1] == "4"
	v3 := len(parts) == 10 && parts[1] == "3" || v4
	if !v3 && (len(parts) != 9 || parts[1] != "2") || parts[0] != "agents-control" {
		return nil, errors.New("not a version 2, 3 or 4 control code")
	}
	key, err := FromB64URL(parts[4])
	if err != nil || len(key) != 65 || key[0] != 4 {
		return nil, errors.New("the code's key is not a P-256 public key")
	}
	secret, err := FromB64URL(parts[5])
	if err != nil || len(secret) != 32 {
		return nil, errors.New("the code's secret is not 32 bytes")
	}
	where, name, err := parseCodeAddress(parts[6], parts[8])
	if err != nil {
		return nil, err
	}
	pin, err := parseCodePin(parts[7])
	if err != nil {
		return nil, err
	}
	c := &Code{ControlKey: key, Secret: secret, URL: where, Pin: pin, Name: name}
	if v3 && parts[9] != "-" {
		personKey, err := FromB64URL(parts[9])
		if err != nil || len(personKey) != 65 || personKey[0] != 4 {
			return nil, errors.New("the code's person key is not a P-256 public key")
		}
		c.PersonKey = personKey
	}
	if v4 {
		if err := c.parseInvite(parts); err != nil {
			return nil, err
		}
	}
	switch {
	case parts[2] == "c" && parts[3] != "":
	case parts[2] == "h" && parts[3] == "-":
		c.Host = true
	default:
		return nil, errors.New("the code is neither a client's nor a host's")
	}
	return c, nil
}

// parseCodeAddress reads a code's address and name, both percent-encoded; the address is
// https only, except on this machine: a walk or a test on loopback.
func parseCodeAddress(rawWhere, rawName string) (where, name string, err error) {
	where, err1 := url.PathUnescape(rawWhere)
	name, err2 := url.PathUnescape(rawName)
	if err1 != nil || err2 != nil {
		return "", "", errors.New("the code's address or name is not percent-encoded")
	}
	u, err := url.Parse(where)
	if err != nil || u.Hostname() == "" {
		return "", "", errors.New("the code's address is not a URL")
	}
	loopback := u.Hostname() == "127.0.0.1" || u.Hostname() == "localhost" || u.Hostname() == "::1"
	if !(u.Scheme == "https" || u.Scheme == "wss" || u.Scheme == "http" && loopback) {
		return "", "", errors.New("the code's address is not https")
	}
	return where, name, nil
}

// parseCodePin reads a code's pin: "-" for none, else 32 bytes of base64url.
func parseCodePin(pin string) (string, error) {
	if pin == "-" {
		return "", nil
	}
	if b, err := FromB64URL(pin); err != nil || len(b) != 32 {
		return "", errors.New("the code's pin is not 32 bytes")
	}
	return pin, nil
}

// parseInvite reads a version 4 code's invite and lock into c; only a host code has them.
func (c *Code) parseInvite(parts []string) error {
	if parts[2] != "h" {
		return errors.New("only a host code carries an invite")
	}
	invite, err := FromB64URL(parts[10])
	if err != nil || len(invite) != 32 {
		return errors.New("the code's invite is not a 32-byte key")
	}
	person, err := url.PathUnescape(parts[11])
	count, cerr := strconv.Atoi(parts[12])
	head, herr := FromB64URL(parts[13])
	if err != nil || person == "" || cerr != nil || count < 1 || herr != nil || len(head) != 32 {
		return errors.New("the code's lock is not a person, a count and a head")
	}
	c.Invite, c.Lock = invite, &LockPin{Person: person, Count: count, Head: head}
	return nil
}

// Digits is the short code the holder shows for this code's token (TokenCode, #5359).
func (c *Code) Digits() string { return TokenCode(c.Secret) }

// ID is what the holder of the code presents: hex of the secret's first 16 bytes.
func (c *Code) ID() string { return hex.EncodeToString(c.Secret[:16]) }

// escape is addingPercentEncoding(withAllowedCharacters: alphanumerics + ".-_"), for
// ASCII (Swift's alphanumerics take other letters too, but no URL or name a control
// plane makes has them unescaped: Foundation escapes them in UTF-8 as here).
func escape(s string) string {
	var b strings.Builder
	for _, c := range []byte(s) {
		if c >= 'a' && c <= 'z' || c >= 'A' && c <= 'Z' || c >= '0' && c <= '9' || c == '.' || c == '-' || c == '_' {
			b.WriteByte(c)
		} else {
			fmt.Fprintf(&b, "%%%02X", c)
		}
	}
	return b.String()
}

// A code's secret is its id and a tag only a copy can make: 16 random bytes, then 16
// bytes of HMAC under a key from the control plane's private key. Any copy can check a
// code another copy showed, and the store holds only the id (rule 7).
func codeTag(controlPrivate, id []byte) []byte {
	key := HKDF(controlPrivate, []byte(CodesSalt), nil, 32)
	return HMAC(key, []byte("agents-code-v1"), id)[:16]
}

// MakeCodeSecret is a new code's id and secret.
func MakeCodeSecret(controlPrivate []byte) (id string, secret []byte) {
	raw := make([]byte, 16)
	rand.Read(raw)
	return hex.EncodeToString(raw), slices.Concat(raw, codeTag(controlPrivate, raw))
}

// CodeSecret is the secret a copy expects for a code id, or nil if the id is not one.
func CodeSecret(controlPrivate []byte, id string) []byte {
	raw, err := hex.DecodeString(id)
	if err != nil || len(raw) != 16 {
		return nil
	}
	return append(raw, codeTag(controlPrivate, raw)...)
}

// IsCodeID says whether s is 32 hex digits.
func IsCodeID(s string) bool {
	b, err := hex.DecodeString(s)
	return err == nil && len(b) == 16
}

// B64URL is base64url with no padding.
func B64URL(b []byte) string { return base64.RawURLEncoding.EncodeToString(b) }

// FromB64URL reads base64url, with or without its padding.
func FromB64URL(s string) ([]byte, error) {
	return base64.RawURLEncoding.DecodeString(strings.TrimRight(s, "="))
}

// InstallCommand is HostInstallScript.command: the one line a server runs to become a host
// of the control plane at url, for a host code.
func InstallCommand(url, pin, code string) string {
	return FetchScript(url, pin) + " | sh -s -- '" + code + "'"
}

// FirstBootCommand downloads the complete script before running it. curl can discard
// a partial download when it retries to a file. The provider appends the host name.
func FirstBootCommand(url, pin, code string) string {
	return `install_script=$(mktemp) && trap 'rm -f "$install_script"' 0 && ` +
		fetchScript(url, pin, " --retry 5 --retry-connrefused --connect-timeout 10 --max-time 120") +
		` -o "$install_script" && AGENTS_FIRST_BOOT=1 sh "$install_script" '` + code + "'"
}

// FetchScript fetches the control plane at url's install.sh, checked against pin when its
// certificate is not publicly trusted.
func FetchScript(url, pin string) string {
	return fetchScript(url, pin, "")
}

func fetchScript(url, pin, options string) string {
	base := strings.TrimSuffix(url, "/")
	curl := "curl -fsSL" + options
	if pin != "" && pin != "-" {
		standard := strings.NewReplacer("-", "+", "_", "/").Replace(pin)
		for len(standard)%4 != 0 {
			standard += "="
		}
		curl += " --insecure --pinnedpubkey sha256//" + standard
	}
	return curl + " " + base + "/v1/install.sh"
}
