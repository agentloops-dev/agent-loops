// Package s3fake is a bucket in the process for tests: gofakes3, the fake that the blob
// store's tests use too (#7668), path-style, with If-Match and If-None-Match kept, as S3 and
// MinIO keep them.
package s3fake

import (
	"net/http"

	"github.com/johannesboyne/gofakes3"
	"github.com/johannesboyne/gofakes3/backend/s3mem"
)

// New is an empty bucket named bucket.
func New(bucket string) http.Handler {
	backend := s3mem.New()
	if err := backend.CreateBucket(bucket); err != nil {
		panic(err)
	}
	return gofakes3.New(backend, gofakes3.WithoutVersioning()).Server()
}
