package service

import (
	"context"
	"fmt"
	"io"
	"net/http"
	"net/url"
	"strings"
	"time"

	"github.com/aws/aws-sdk-go-v2/aws"
	"github.com/aws/aws-sdk-go-v2/service/s3"
	"github.com/google/uuid"
)

func directUploadKey(id uuid.UUID) string {
	return "direct-uploads/" + id.String()
}

func (s *S3Service) signDirectUpload(ctx context.Context, id uuid.UUID, size int64, expires time.Duration) (string, http.Header, error) {
	result, err := s.uploadPresigner.PresignPutObject(ctx, &s3.PutObjectInput{
		Bucket: aws.String(s.cfg.Bucket), Key: aws.String(directUploadKey(id)),
		ContentLength: aws.Int64(size), ContentType: aws.String("application/octet-stream"),
	}, s3.WithPresignExpires(expires))
	if err != nil {
		return "", nil, err
	}
	// The browser sets these headers from the URL and the File body.
	result.SignedHeader.Del("Host")
	result.SignedHeader.Del("Content-Length")
	return result.URL, result.SignedHeader, nil
}

func (s *S3Service) checkDirectUpload(ctx context.Context, id uuid.UUID, size int64) (string, error) {
	object, err := s.s3Client.HeadObject(ctx, &s3.HeadObjectInput{
		Bucket: aws.String(s.cfg.Bucket), Key: aws.String(directUploadKey(id)),
	})
	if err != nil {
		return "", err
	}
	if aws.ToInt64(object.ContentLength) != size || aws.ToString(object.ETag) == "" {
		return "", errDirectUploadMismatch
	}
	return *object.ETag, nil
}

func (s *S3Service) copyDirectUpload(ctx context.Context, id uuid.UUID, etag, key string) error {
	source := url.URL{Path: "/" + s.cfg.Bucket + "/" + directUploadKey(id)}
	_, err := s.s3Client.CopyObject(ctx, &s3.CopyObjectInput{
		Bucket: aws.String(s.cfg.Bucket), Key: aws.String(key),
		CopySource: aws.String(strings.TrimPrefix(source.EscapedPath(), "/")), CopySourceIfMatch: aws.String(etag),
	})
	return err
}

func (s *S3Service) openDirectUpload(ctx context.Context, key string, size int64) (io.ReadCloser, error) {
	object, err := s.s3Client.GetObject(ctx, &s3.GetObjectInput{
		Bucket: aws.String(s.cfg.Bucket), Key: aws.String(key),
	})
	if err != nil {
		return nil, err
	}
	if aws.ToInt64(object.ContentLength) != size {
		object.Body.Close()
		return nil, fmt.Errorf("copied object size differs from upload size")
	}
	return object.Body, nil
}

func (s *S3Service) deleteDirectUploadObject(ctx context.Context, key string) error {
	_, err := s.s3Client.DeleteObject(ctx, &s3.DeleteObjectInput{
		Bucket: aws.String(s.cfg.Bucket), Key: aws.String(key),
	})
	return err
}
