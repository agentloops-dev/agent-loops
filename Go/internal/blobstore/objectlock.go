package blobstore

import (
	"context"
	"errors"
	"fmt"
	"net/http"
	"time"

	"github.com/aws/aws-sdk-go-v2/aws"
	"github.com/aws/aws-sdk-go-v2/service/s3"
	"github.com/aws/aws-sdk-go-v2/service/s3/types"
)

type objectLockAPI interface {
	GetObjectLockConfiguration(context.Context, *s3.GetObjectLockConfigurationInput, ...func(*s3.Options)) (*s3.GetObjectLockConfigurationOutput, error)
	PutObjectRetention(context.Context, *s3.PutObjectRetentionInput, ...func(*s3.Options)) (*s3.PutObjectRetentionOutput, error)
	PutObjectLegalHold(context.Context, *s3.PutObjectLegalHoldInput, ...func(*s3.Options)) (*s3.PutObjectLegalHoldOutput, error)
}

func (b *Bucket) ObjectLockEnabled(ctx context.Context) (bool, error) {
	api, ok := b.api.(objectLockAPI)
	if !ok {
		return false, nil
	}
	out, err := api.GetObjectLockConfiguration(ctx, &s3.GetObjectLockConfigurationInput{Bucket: aws.String(b.bucket)})
	if status(err) == http.StatusNotFound || status(err) == http.StatusNotImplemented {
		return false, nil
	}
	if err != nil {
		return false, err
	}
	return out.ObjectLockConfiguration != nil && out.ObjectLockConfiguration.ObjectLockEnabled == types.ObjectLockEnabledEnabled, nil
}

// Protect extends retention and sets a legal hold on the current object version.
func (b *Bucket) Protect(ctx context.Context, d Digest, until *time.Time, compliance bool, hold *bool) error {
	if until == nil && hold == nil {
		return nil
	}
	if err := d.Validate(); err != nil {
		return err
	}
	bucket, key := aws.String(b.bucket), aws.String(b.key(d))
	head, err := b.api.HeadObject(ctx, &s3.HeadObjectInput{Bucket: bucket, Key: key})
	if err != nil {
		return notFound(err)
	}
	if head.VersionId == nil {
		return fmt.Errorf("blobstore: object %s has no S3 version ID", d)
	}
	api, ok := b.api.(objectLockAPI)
	if !ok {
		return errors.New("blobstore: the bucket client does not support Object Lock")
	}
	mode := types.ObjectLockRetentionModeGovernance
	if compliance || head.ObjectLockMode == types.ObjectLockModeCompliance {
		mode = types.ObjectLockRetentionModeCompliance
	}
	if until != nil {
		date := *until
		if current := aws.ToTime(head.ObjectLockRetainUntilDate); current.After(date) {
			date = current
		}
		if date.After(aws.ToTime(head.ObjectLockRetainUntilDate)) || string(mode) != string(head.ObjectLockMode) {
			input := &s3.PutObjectRetentionInput{
				Bucket: bucket, Key: key, VersionId: head.VersionId,
				Retention: &types.ObjectLockRetention{Mode: mode, RetainUntilDate: &date},
			}
			_, err = api.PutObjectRetention(ctx, input)
			if mode == types.ObjectLockRetentionModeCompliance &&
				head.ObjectLockMode == types.ObjectLockModeGovernance &&
				(status(err) == http.StatusForbidden || status(err) == http.StatusBadRequest) {
				// Some providers require bypass to change the mode. The
				// date above keeps the longer of the two retention periods.
				input.BypassGovernanceRetention = aws.Bool(true)
				_, err = api.PutObjectRetention(ctx, input)
			}
			if err != nil {
				return err
			}
		}
	}
	if hold != nil {
		want := types.ObjectLockLegalHoldStatusOff
		if *hold {
			want = types.ObjectLockLegalHoldStatusOn
		}
		if head.ObjectLockLegalHoldStatus != want {
			_, err = api.PutObjectLegalHold(ctx, &s3.PutObjectLegalHoldInput{
				Bucket: bucket, Key: key, VersionId: head.VersionId,
				LegalHold: &types.ObjectLockLegalHold{Status: want},
			})
		}
	}
	return err
}
