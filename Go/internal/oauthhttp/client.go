// Package oauthhttp adapts token endpoint conventions used by existing OAuth providers.
package oauthhttp

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"io"
	"net/http"
	"net/url"

	"golang.org/x/oauth2"
)

// Response records the HTTP status and, when requested, a bounded copy of the JSON reply.
type Response struct {
	Status int
	Body   []byte
}

// Context uses the caller's client settings for one token operation. These endpoints
// return JSON even when they omit the media type, and Atlassian takes a JSON request.
func Context(ctx context.Context, client *http.Client, response *Response, jsonRequest, keepBody bool) context.Context {
	if client == nil {
		client = http.DefaultClient
	}
	copy := *client
	next := copy.Transport
	if next == nil {
		next = http.DefaultTransport
	}
	copy.Transport = tokenTransport{next, response, jsonRequest, keepBody}
	return context.WithValue(ctx, oauth2.HTTPClient, &copy)
}

type tokenTransport struct {
	next                  http.RoundTripper
	response              *Response
	jsonRequest, keepBody bool
}

func (t tokenTransport) RoundTrip(req *http.Request) (*http.Response, error) {
	out := req.Clone(req.Context())
	out.Header.Set("Accept", "application/json")
	if t.jsonRequest && req.Body != nil && req.Method == http.MethodPost {
		data, err := io.ReadAll(req.Body)
		if err := errors.Join(err, req.Body.Close()); err != nil {
			return nil, err
		}
		values, err := url.ParseQuery(string(data))
		if err != nil {
			return nil, err
		}
		fields := make(map[string]string, len(values))
		for key := range values {
			fields[key] = values.Get(key)
		}
		body, err := json.Marshal(fields)
		if err != nil {
			return nil, err
		}
		out.Body = io.NopCloser(bytes.NewReader(body))
		out.ContentLength = int64(len(body))
		out.Header.Set("Content-Type", "application/json")
	}
	resp, err := t.next.RoundTrip(out)
	if err != nil {
		return nil, err
	}
	t.response.Status = resp.StatusCode
	resp.Header = resp.Header.Clone()
	if resp.Header == nil {
		resp.Header = make(http.Header)
	}
	resp.Header.Set("Content-Type", "application/json")
	if t.keepBody {
		body, err := io.ReadAll(io.LimitReader(resp.Body, 1<<20))
		if err := errors.Join(err, resp.Body.Close()); err != nil {
			return nil, err
		}
		t.response.Body = body
		resp.Body = io.NopCloser(bytes.NewReader(body))
	}
	return resp, nil
}
