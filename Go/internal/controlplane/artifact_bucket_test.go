package controlplane

import (
	"errors"
	"net/url"
	"os"
	"testing"
	"time"

	"github.com/aws/aws-sdk-go-v2/aws"
	"github.com/aws/aws-sdk-go-v2/credentials"
	"github.com/aws/aws-sdk-go-v2/service/s3"
	"github.com/aws/aws-sdk-go-v2/service/s3/types"
	"github.com/aws/smithy-go"

	"github.com/agentloops-dev/agent-loops/Go/internal/artifacts"
	"github.com/agentloops-dev/agent-loops/Go/internal/blobstore"
	"github.com/agentloops-dev/agent-loops/Go/internal/controlplane/s3store"
	"github.com/agentloops-dev/agent-loops/Go/internal/controlplane/store"
)

// Set AGENTS_TEST_OBJECT_LOCK_ENDPOINT to a disposable MinIO server. This test
// leaves compliance-locked versions in it until the server's scratch data is removed.
func TestArtifactBucketObjectLock(t *testing.T) {
	endpoint := os.Getenv("AGENTS_TEST_OBJECT_LOCK_ENDPOINT")
	if endpoint == "" {
		t.Skip("set AGENTS_TEST_OBJECT_LOCK_ENDPOINT to a disposable MinIO server")
	}
	location, err := url.Parse(endpoint)
	if err != nil {
		t.Fatal(err)
	}
	ctx := t.Context()
	creds := s3store.Credentials{AccessKey: "scratch-access", SecretKey: "scratch-test-key"}
	client := blobstore.NewS3Client(blobstore.BucketConfig{
		Endpoint: endpoint, Region: "us-east-1", PathStyle: true,
		Credentials: credentials.NewStaticCredentialsProvider(creds.AccessKey, creds.SecretKey, ""),
	})
	bucket := "artifact-lock-" + time.Now().UTC().Format("20060102-150405.000000000")
	if _, err := client.CreateBucket(ctx, &s3.CreateBucketInput{Bucket: &bucket, ObjectLockEnabledForBucket: aws.Bool(true)}); err != nil {
		t.Fatal(err)
	}
	records := s3store.New(s3store.NewLocation(location, bucket, "test-root", "us-east-1", true), creds, nil)
	tenantStore := func() *artifacts.Store {
		return artifactStore(store.NewPrefixed(records, "tenant"))
	}
	p := artifacts.Put{Topic: "project", ID: "held-first", Kind: "document", Author: "person:alex",
		Layers: []artifacts.Layer{{MediaType: "text/plain", Title: "notes.txt", Data: []byte("shared")}}}
	digest := blobstore.Of(p.Layers[0].Data)
	blobs := records.ArtifactBucket("tenant/" + artifacts.Prefix)
	head := func() *s3.HeadObjectOutput {
		t.Helper()
		out, err := client.HeadObject(ctx, &s3.HeadObjectInput{
			Bucket: &bucket, Key: aws.String("test-root/tenant/" + artifacts.Prefix + digest.Path()),
		})
		if err != nil {
			t.Fatal(err)
		}
		return out
	}
	publish := func() {
		t.Helper()
		if _, _, _, err := tenantStore().Put(ctx, p); err != nil {
			t.Fatal(err)
		}
	}
	edit := func(topic, id, revision, mode string, until *time.Time, hold bool) artifacts.PolicyView {
		t.Helper()
		view, _, err := tenantStore().SetPolicy(ctx, artifacts.PolicyUpdate{
			Topic: topic, ID: id, Number: 1, Revision: revision, Mode: mode,
			Lock: artifacts.VersionLock{RetainUntil: until, Hold: hold},
		})
		if err != nil {
			t.Fatal(err)
		}
		return view
	}
	refusesBlobDelete := func() {
		t.Helper()
		var apiErr smithy.APIError
		if err := blobs.Delete(ctx, digest); !errors.As(err, &apiErr) || (apiErr.ErrorCode() != "AccessDenied" && apiErr.ErrorCode() != "InvalidRequest") {
			t.Fatalf("delete protected version: %v", err)
		}
		head()
	}
	publish()
	p.ID = "held-second"
	publish()
	first := edit("project", "held-first", "", "", nil, true)
	second := edit("project", p.ID, "", "", nil, true)
	refusesBlobDelete()
	first = edit("project", "held-first", first.Revision, "", nil, false)
	if got := head().ObjectLockLegalHoldStatus; got != types.ObjectLockLegalHoldStatusOn {
		t.Fatalf("another reference is still held: %s", got)
	}
	edit("project", p.ID, second.Revision, "", nil, false)
	if got := head().ObjectLockLegalHoldStatus; got == types.ObjectLockLegalHoldStatusOn {
		t.Fatal("last hold was not lifted")
	}

	governanceDate := time.Now().UTC().Add(8 * time.Hour).Truncate(time.Second)
	first = edit("project", "held-first", first.Revision, "retention", &governanceDate, false)
	if got := head(); got.ObjectLockMode != types.ObjectLockModeGovernance || !governanceDate.Equal(aws.ToTime(got.ObjectLockRetainUntilDate)) {
		t.Fatalf("governance retention: %s %v", got.ObjectLockMode, got.ObjectLockRetainUntilDate)
	}
	_, _, err = tenantStore().SetPolicy(ctx, artifacts.PolicyUpdate{
		Topic: "retained", Mode: "compliance", Policy: artifacts.Policy{RetainDays: 1},
	})
	if err != nil {
		t.Fatal(err)
	}
	p.Topic, p.ID = "retained", "compliant"
	publish()
	saved, err := tenantStore().Policy(ctx, p.Topic, p.ID, 1)
	if err != nil || saved.Lock.RetainUntil == nil || saved.Lock.Mode != "compliance" ||
		saved.Enforcement != artifacts.BucketEnforcement {
		t.Fatalf("compliance policy: %+v, %v", saved, err)
	}
	if got := head().ObjectLockMode; got != types.ObjectLockModeCompliance {
		t.Fatalf("compliance not applied: %s", got)
	}
	locked := head()
	shorter := saved.Lock.RetainUntil.Add(-time.Hour)
	_, err = client.PutObjectRetention(ctx, &s3.PutObjectRetentionInput{
		Bucket: &bucket, Key: aws.String("test-root/tenant/" + artifacts.Prefix + digest.Path()),
		VersionId: locked.VersionId, BypassGovernanceRetention: aws.Bool(true),
		Retention: &types.ObjectLockRetention{Mode: types.ObjectLockRetentionModeCompliance, RetainUntilDate: &shorter},
	})
	if err == nil {
		t.Fatal("the bucket let its admin shorten compliance retention")
	}
	later := saved.Lock.RetainUntil.Add(24 * time.Hour)
	edit("project", "held-first", first.Revision, "", &later, false)
	if got := head(); got.ObjectLockMode != types.ObjectLockModeCompliance || !later.Equal(aws.ToTime(got.ObjectLockRetainUntilDate)) {
		t.Fatalf("shared blob did not keep stricter retention: %s %v", got.ObjectLockMode, got.ObjectLockRetainUntilDate)
	}
	refusesBlobDelete()
	p.Tombstone, p.Layers = true, nil
	if _, _, _, err := tenantStore().Put(ctx, p); !errors.Is(err, artifacts.ErrPolicy) {
		t.Fatalf("tombstone of retained artifact: %v", err)
	}
	plainBucket := bucket + "-plain"
	if _, err := client.CreateBucket(ctx, &s3.CreateBucketInput{Bucket: &plainBucket}); err != nil {
		t.Fatal(err)
	}
	plain := artifactStore(s3store.New(s3store.NewLocation(location, plainBucket, "", "us-east-1", true), creds, nil))
	if _, _, err := plain.SetPolicy(ctx, artifacts.PolicyUpdate{
		Topic: p.Topic, Mode: "compliance", Policy: artifacts.Policy{RetainDays: 1},
	}); !errors.Is(err, artifacts.ErrPolicy) {
		t.Fatalf("compliance on a plain bucket: %v", err)
	}
}
