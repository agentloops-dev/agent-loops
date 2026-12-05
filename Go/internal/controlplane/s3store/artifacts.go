package s3store

import (
	"net/http"

	"github.com/aws/aws-sdk-go-v2/credentials"

	"github.com/agentloops-dev/agent-loops/Go/internal/blobstore"
)

// ArtifactBucket opens the artifact prefix with the same site and credentials as the records.
func (s *Store) ArtifactBucket(prefix string) *blobstore.Bucket {
	loc := s.Location
	httpClient := s.client
	if httpClient == nil {
		httpClient = &http.Client{Timeout: requestTimeout}
	}
	client := blobstore.NewS3Client(blobstore.BucketConfig{
		Endpoint: loc.Endpoint.String(), Region: loc.Region, PathStyle: loc.PathStyle, HTTPClient: httpClient,
		Credentials: credentials.NewStaticCredentialsProvider(s.credentials.AccessKey, s.credentials.SecretKey, s.credentials.SessionToken),
	})
	return blobstore.NewBucket(client, loc.Bucket, s.objectKey(prefix))
}
