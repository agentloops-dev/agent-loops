// Package s3store is S3Store.swift: a store in an S3-compatible bucket (058,
// contracts/store.md rule 6). It talks to the bucket through aws-sdk-go-v2, as
// blobstore.Bucket does (#7668). Every change is a conditional put. Path-style addressing is
// for MinIO.
package s3store

import (
	"bytes"
	"context"
	"errors"
	"fmt"
	"io"
	"net/http"
	"net/url"
	"os"
	"path/filepath"
	"sort"
	"strings"
	"time"

	"github.com/aws/aws-sdk-go-v2/aws"
	"github.com/aws/aws-sdk-go-v2/credentials"
	"github.com/aws/aws-sdk-go-v2/service/s3"
	"github.com/aws/smithy-go"
	smithyhttp "github.com/aws/smithy-go/transport/http"

	"github.com/agentloops-dev/agent-loops/Go/internal/blobstore"
	"github.com/agentloops-dev/agent-loops/Go/internal/controlplane/store"
)

// Credentials are the bucket's keys. SessionToken is for temporary keys, and may be
// empty.
type Credentials struct {
	AccessKey    string
	SecretKey    string
	SessionToken string
}

// Location is where the store is.
type Location struct {
	// Endpoint is https://s3.eu-west-2.amazonaws.com, or MinIO's http://127.0.0.1:9000.
	Endpoint *url.URL
	Bucket   string
	// Prefix has no slash at either end. It is empty for the top of the bucket.
	Prefix string
	Region string
	// PathStyle is https://endpoint/bucket/key, not https://bucket.endpoint/key.
	PathStyle bool
}

// NewLocation trims the slashes from the prefix. An empty region is us-east-1.
func NewLocation(endpoint *url.URL, bucket, prefix, region string, pathStyle bool) Location {
	if region == "" {
		region = "us-east-1"
	}
	return Location{Endpoint: endpoint, Bucket: bucket, Prefix: strings.Trim(prefix, "/"),
		Region: region, PathStyle: pathStyle}
}

// ParseLocation reads s3://bucket/prefix. The endpoint, the region and the addressing
// come from the environment (contracts/store.md "Configuration"). It returns false when
// the text is not such a URL.
func ParseLocation(text string, env func(string) string) (Location, bool) {
	u, err := url.Parse(text)
	if err != nil || u.Scheme != "s3" || u.Host == "" {
		return Location{}, false
	}
	// A variable set but empty is unset: compose passes ${X:-} through as "".
	region := first(env("AGENTS_STORE_REGION"), env("AWS_REGION"), env("AWS_DEFAULT_REGION"), "us-east-1")
	var endpoint *url.URL
	if e := env("AGENTS_STORE_ENDPOINT"); e != "" {
		if p, err := url.Parse(e); err == nil && p.Scheme != "" && p.Host != "" {
			endpoint = p
		}
	}
	if endpoint == nil {
		endpoint = &url.URL{Scheme: "https", Host: "s3." + region + ".amazonaws.com"}
	}
	return NewLocation(endpoint, u.Host, u.Path, region, env("AGENTS_STORE_PATH_STYLE") == "1"), true
}

func first(values ...string) string {
	for _, v := range values {
		if v != "" {
			return v
		}
	}
	return ""
}

// CredentialsFrom finds the keys in the order the contract gives: the environment, then
// the standard AWS file (its default profile, or AWS_PROFILE). Never the store.
func CredentialsFrom(env func(string) string) (Credentials, bool) {
	if access, secret := env("AWS_ACCESS_KEY_ID"), env("AWS_SECRET_ACCESS_KEY"); access != "" && secret != "" {
		return Credentials{AccessKey: access, SecretKey: secret, SessionToken: env("AWS_SESSION_TOKEN")}, true
	}
	home := env("HOME")
	if home == "" {
		home, _ = os.UserHomeDir()
	}
	file := first(env("AWS_SHARED_CREDENTIALS_FILE"), filepath.Join(home, ".aws", "credentials"))
	text, err := os.ReadFile(file)
	if err != nil {
		return Credentials{}, false
	}
	wanted := first(env("AWS_PROFILE"), "default")
	profile := ""
	var c Credentials
	for _, raw := range strings.FieldsFunc(string(text), func(r rune) bool { return r == '\n' || r == '\r' }) {
		line := strings.TrimSpace(raw)
		if strings.HasPrefix(line, "[") {
			profile = strings.Trim(line, "[]")
			continue
		}
		name, value, ok := strings.Cut(line, "=")
		if profile != wanted || !ok {
			continue
		}
		value = strings.TrimSpace(value)
		switch strings.TrimSpace(name) {
		case "aws_access_key_id":
			c.AccessKey = value
		case "aws_secret_access_key":
			c.SecretKey = value
		case "aws_session_token":
			c.SessionToken = value
		}
	}
	if c.AccessKey == "" || c.SecretKey == "" {
		return Credentials{}, false
	}
	return c, true
}

// Open opens s3://bucket/prefix with the endpoint, region, addressing and keys from env
// (StoreAddress.open for a bucket). env is os.Getenv, or a map's lookup in a test.
func Open(text string, env func(string) string) (*Store, error) {
	loc, ok := ParseLocation(text, env)
	if !ok {
		return nil, fmt.Errorf("%s is not a store: say file:///path or s3://bucket/prefix", text)
	}
	creds, ok := CredentialsFrom(env)
	if !ok {
		return nil, errors.New("no keys for the bucket: AWS_ACCESS_KEY_ID and AWS_SECRET_ACCESS_KEY, or ~/.aws/credentials")
	}
	return New(loc, creds, nil), nil
}

// Store is S3Store.
type Store struct {
	Location    Location
	credentials Credentials
	client      *http.Client
	api         *s3.Client
	// pageSize is the keys that a listing asks for in a page.
	pageSize int32
}

var _ store.Store = (*Store)(nil)

// MaxRecord is the largest object that is written, and the most of a reply that is read
// (#7195). It is over the largest record that a store declares (a kept request, 40 MiB), and
// over all that an earlier build could write, which had no limit: an object it could read
// (16 MiB) with a message (64 MiB) added. An object over it, which only another program can
// have written, is left as it is: it can be listed, replaced and deleted, and not read.
const MaxRecord = 128 << 20

const requestTimeout = 10 * time.Second

// readClient sends a request with no body. A bucket answers it before it sends any data,
// so the wait for its headers is short.
var readClient = func() *http.Client {
	transport := http.DefaultTransport.(*http.Transport).Clone()
	transport.ResponseHeaderTimeout = requestTimeout
	return &http.Client{Transport: transport}
}()

// writeClient sends a request with a body. After the upload, a bucket reads the rest of
// the body and checks its hash before it answers, and that time grows with the size. So no
// fixed timer bounds the wait for its headers: the request's deadline does, which grows
// with the size (recordTimeout, #8440).
var writeClient = &http.Client{Transport: http.DefaultTransport.(*http.Transport).Clone()}

// recordClient is the client for a request with a body of bodySize bytes.
func recordClient(bodySize int) *http.Client {
	if bodySize > 0 {
		return writeClient
	}
	return readClient
}

// New makes a store. A nil client uses the store's default timeouts.
func New(loc Location, creds Credentials, client *http.Client) *Store {
	hc := client
	if hc == nil {
		hc = readClient
	}
	api := blobstore.NewS3Client(blobstore.BucketConfig{
		Endpoint: loc.Endpoint.String(), Region: loc.Region, PathStyle: loc.PathStyle, HTTPClient: hc,
		Credentials: credentials.NewStaticCredentialsProvider(creds.AccessKey, creds.SecretKey, creds.SessionToken),
	})
	return &Store{Location: loc, credentials: creds, client: client, api: api, pageSize: 1000}
}

// call is the options of one request: no retry, as the store never had one (a caller
// decides), and, with no client given, the client for the body's size, whose deadline is
// set by the caller (recordTimeout).
func (s *Store) call(bodySize int) func(*s3.Options) {
	return func(o *s3.Options) {
		o.Retryer = aws.NopRetryer{}
		if s.client == nil {
			o.HTTPClient = recordClient(bodySize)
		}
	}
}

// deadline bounds one request when no client was given.
func (s *Store) deadline(ctx context.Context, method string, hasKey bool, bodySize int) (context.Context, context.CancelFunc) {
	if s.client != nil {
		return ctx, func() {}
	}
	return context.WithTimeout(ctx, recordTimeout(method, hasKey, bodySize))
}

// Allow one extra second per MiB of record data. A GET must allow for the largest
// record because the size is unknown when the request starts.
func recordTimeout(method string, hasKey bool, bodySize int) time.Duration {
	if method == http.MethodGet && hasKey {
		bodySize = MaxRecord
	}
	return requestTimeout + time.Duration(bodySize)*time.Second/(1<<20)
}

func (s *Store) objectKey(key string) string {
	if s.Location.Prefix == "" {
		return key
	}
	return s.Location.Prefix + "/" + key
}

func (s *Store) host() string { return s.Location.Endpoint.Hostname() }

// status is the HTTP status of an SDK error, or 0 when the bucket did not answer.
func status(err error) int {
	var re *smithyhttp.ResponseError
	if errors.As(err, &re) {
		return re.HTTPStatusCode()
	}
	return 0
}

// failed is the error of a request that did not succeed: the bucket's answer, or none.
func (s *Store) failed(err error, doing string) error {
	code := status(err)
	if code == 0 {
		return store.Unavailable("the bucket at %s could not be reached: %v", s.host(), err)
	}
	text := ""
	var api smithy.APIError
	if errors.As(err, &api) && api.ErrorCode() != "" && api.ErrorCode() != "UnknownError" {
		text = " " + api.ErrorCode()
	}
	return store.Unavailable("the bucket answered %d%s %s", code, text, doing)
}

func (s *Store) Get(ctx context.Context, key string) (*store.Object, error) {
	ctx, cancel := s.deadline(ctx, http.MethodGet, true, 0)
	defer cancel()
	out, err := s.api.GetObject(ctx, &s3.GetObjectInput{
		Bucket: aws.String(s.Location.Bucket), Key: aws.String(s.objectKey(key)),
	}, s.call(0))
	if err != nil {
		if status(err) == http.StatusNotFound {
			return nil, nil
		}
		return nil, s.failed(err, "reading "+key)
	}
	defer out.Body.Close()
	data, err := io.ReadAll(io.LimitReader(out.Body, MaxRecord+1))
	if err != nil {
		return nil, store.Unavailable("the bucket at %s could not be reached: %v", s.host(), err)
	}
	if len(data) > MaxRecord {
		return nil, store.Unavailable("the bucket answered more than %d bytes for %s", MaxRecord, key)
	}
	if aws.ToString(out.ETag) == "" {
		return nil, store.Unavailable("the bucket gave %s no ETag", key)
	}
	return &store.Object{Data: data, ETag: aws.ToString(out.ETag)}, nil
}

func (s *Store) Put(ctx context.Context, key string, data []byte, when store.Condition) (string, error) {
	if len(data) > MaxRecord {
		return "", &store.LimitError{Name: key, Size: int64(len(data)), Limit: MaxRecord}
	}
	if data == nil {
		data = []byte{}
	}
	in := &s3.PutObjectInput{
		Bucket: aws.String(s.Location.Bucket), Key: aws.String(s.objectKey(key)),
		Body: bytes.NewReader(data), ContentLength: aws.Int64(int64(len(data))),
		ContentType: aws.String("application/json"),
	}
	if when.IsAbsent() {
		in.IfNoneMatch = aws.String("*")
	} else if tag, ok := when.Matching(); ok {
		// Sent exactly as the bucket gave it, quotes and all (rule 9).
		in.IfMatch = aws.String(tag)
	}
	ctx, cancel := s.deadline(ctx, http.MethodPut, true, len(data))
	defer cancel()
	out, err := s.api.PutObject(ctx, in, s.call(len(data)))
	if err != nil {
		// Rule 8: a condition that did not hold, in whatever way the bucket says it.
		switch c := status(err); {
		case c == 412, c == 409, c == 404 && !when.IsAlways():
			return "", &store.ConflictError{Key: key}
		}
		return "", s.failed(err, "writing "+key)
	}
	if aws.ToString(out.ETag) == "" {
		return "", store.Unavailable("the bucket gave %s no ETag", key)
	}
	return aws.ToString(out.ETag), nil
}

func (s *Store) Delete(ctx context.Context, key string) error {
	ctx, cancel := s.deadline(ctx, http.MethodDelete, true, 0)
	defer cancel()
	_, err := s.api.DeleteObject(ctx, &s3.DeleteObjectInput{
		Bucket: aws.String(s.Location.Bucket), Key: aws.String(s.objectKey(key)),
	}, s.call(0))
	if err != nil && status(err) != http.StatusNotFound {
		return s.failed(err, "deleting "+key)
	}
	return nil
}

func (s *Store) List(ctx context.Context, prefix string) ([]store.Key, error) {
	found := []store.Key{}
	strip := 0
	if s.Location.Prefix != "" {
		strip = len(s.Location.Prefix) + 1
	}
	var token *string
	for {
		in := &s3.ListObjectsV2Input{
			Bucket: aws.String(s.Location.Bucket), Prefix: aws.String(s.objectKey(prefix)),
			ContinuationToken: token, MaxKeys: aws.Int32(s.pageSize),
		}
		page, err := func() (*s3.ListObjectsV2Output, error) {
			ctx, cancel := s.deadline(ctx, http.MethodGet, false, 0)
			defer cancel()
			return s.api.ListObjectsV2(ctx, in, s.call(0))
		}()
		if err != nil {
			return nil, s.failed(err, "listing "+prefix)
		}
		for _, o := range page.Contents {
			if k := aws.ToString(o.Key); len(k) >= strip {
				found = append(found, store.Key{Key: k[strip:], ETag: aws.ToString(o.ETag), Size: aws.ToInt64(o.Size)})
			}
		}
		if !aws.ToBool(page.IsTruncated) || aws.ToString(page.NextContinuationToken) == "" {
			break
		}
		token = page.NextContinuationToken
	}
	sort.Slice(found, func(i, j int) bool { return found[i].Key < found[j].Key })
	return found, nil
}
