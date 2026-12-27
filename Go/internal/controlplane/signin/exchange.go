package signin

import (
	"bytes"
	"context"
	"encoding/json"
	"net/http"
	"slices"

	"github.com/agentloops-dev/agent-loops/Go/internal/oauthhttp"
	"golang.org/x/oauth2"
)

// The code flow's token exchange, as a confidential client: the hosted sign-up page's
// Apple and Google sign-in (#3386).

// Discovery is the part of an issuer's discovery document the token exchange needs.
type Discovery struct {
	TokenEndpoint    string   `json:"token_endpoint"`
	TokenAuthMethods []string `json:"token_endpoint_auth_methods_supported"`
}

// Tokens is what the token endpoint answered. The ID token is checked, and none of it is
// kept.
type Tokens struct {
	IDToken      string `json:"id_token"`
	RefreshToken string `json:"refresh_token"`
}

func tokenConfig(d *Discovery, clientID, secret, redirectURI string) oauth2.Config {
	style := oauth2.AuthStyleInHeader
	if len(d.TokenAuthMethods) > 0 && !slices.Contains(d.TokenAuthMethods, "client_secret_basic") {
		style = oauth2.AuthStyleInParams
	}
	return oauth2.Config{ClientID: clientID, ClientSecret: secret, RedirectURL: redirectURI,
		Endpoint: oauth2.Endpoint{TokenURL: d.TokenEndpoint, AuthStyle: style}}
}

// Exchange trades an authorization code and its PKCE verifier for tokens, as a
// confidential client: client_secret_basic, or client_secret_post when the issuer lists
// only that. No verifier sends none, for an issuer with no PKCE (Apple).
func Exchange(ctx context.Context, client *http.Client, d *Discovery, clientID, secret, code, redirectURI, verifier, name string) (*Tokens, error) {
	config := tokenConfig(d, clientID, secret, redirectURI)
	var options []oauth2.AuthCodeOption
	if verifier != "" {
		options = append(options, oauth2.VerifierOption(verifier))
	}
	var response oauthhttp.Response
	tok, err := config.Exchange(oauthhttp.Context(ctx, client, &response, false, true), code, options...)
	var answer struct {
		Tokens
		Error string `json:"error"`
	}
	// Keep accepting issuers that return an ID token without an access token.
	var decodeErr error
	if err != nil {
		decodeErr = json.NewDecoder(bytes.NewReader(response.Body)).Decode(&answer)
	} else {
		answer.IDToken, _ = tok.Extra("id_token").(string)
		answer.RefreshToken = tok.RefreshToken
	}
	switch {
	case response.Status == 0 || response.Status >= 500:
		return nil, &Unavailable{name + " cannot be reached."}
	case response.Status == http.StatusUnauthorized || answer.Error == "invalid_client":
		return nil, &Refused{name + " did not accept the client secret."}
	case response.Status != http.StatusOK || decodeErr != nil || answer.IDToken == "":
		return nil, &Refused{name + " did not finish the sign-in. Sign in again."}
	}
	return &answer.Tokens, nil
}
