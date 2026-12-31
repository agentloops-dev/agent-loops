package coderconnect

import (
	"fmt"
	"net/url"
	"time"
)

// KeyName is the name that Dragon Rider's scoped-token command gives the key (#10557).
const KeyName = "dragon-rider"

// NotRevoked says to the person that a Coder credential is still live in Coder (#10586):
// why it was not revoked, which key it is, and how to revoke it. keyID is "" when it is not
// known here; expires is zero when its end is not known (a scoped key cannot read itself).
// A session or the CLI's session is the person's own sign-in: it is never revoked, so "".
func NotRevoked(deployment, method, keyID, why string, expires time.Time) string {
	where := deploymentHost(deployment)
	switch method {
	case MethodToken:
		key := "dragon-rider (the name Dragon Rider's command gives it)"
		if keyID != "" {
			key = fmt.Sprintf("dragon-rider (the name Dragon Rider's command gives it; key ID %s)", keyID)
		}
		until := "until it expires"
		if !expires.IsZero() {
			until = "until " + expires.UTC().Format("2 Jan 2006")
		}
		return fmt.Sprintf("Dragon Rider did not revoke its key on %s: %s. The key %s works %s. "+
			"Revoke it with `coder tokens remove %s`, or delete it at %s/settings/tokens.",
			where, why, key, until, KeyName, deployment)
	case MethodOAuth:
		return fmt.Sprintf("Dragon Rider did not revoke its sign-in on %s: %s. "+
			"Revoke Dragon Rider on the OAuth2 apps page of your Coder account settings.", where, why)
	}
	return ""
}

// deploymentHost is the host of a deployment's address, for the words: coder.acme.dev.
func deploymentHost(deployment string) string {
	if u, err := url.Parse(deployment); err == nil && u.Host != "" {
		return u.Host
	}
	return deployment
}
