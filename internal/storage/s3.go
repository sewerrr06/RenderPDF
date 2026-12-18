package storage

import (
	"bytes"
	"context"
	"errors"
	"net/url"
	"time"

	"github.com/minio/minio-go/v7"
	"github.com/minio/minio-go/v7/pkg/credentials"
	"github.com/minio/minio-go/v7/pkg/lifecycle"
	"renderpdf/internal/config"
)

const TTL = 24 * time.Hour

type Store struct {
	client, signer *minio.Client
	bucket         string
}

func New(c config.Config) (*Store, error) {
	client := func(endpoint string) (*minio.Client, error) {
		u, err := url.Parse(endpoint)
		if err != nil || u.Host == "" || u.User != nil || (u.Scheme != "http" && u.Scheme != "https") || u.Path != "" && u.Path != "/" {
			return nil, errors.New("invalid S3 endpoint")
		}
		return minio.New(u.Host, &minio.Options{Creds: credentials.NewStaticV4(c.AccessKey, c.SecretKey, ""), Region: c.Region, Secure: u.Scheme == "https", BucketLookup: minio.BucketLookupPath})
	}
	internal, err := client(c.Endpoint)
	if err != nil {
		return nil, err
	}
	public, err := client(c.PublicEndpoint)
	if err != nil {
		return nil, err
	}
	return &Store{internal, public, c.Bucket}, nil
}

// Bootstrap only runs on the dedicated local bucket. Externally managed buckets keep their policies.
func (s *Store) Bootstrap(ctx context.Context) error {
	ok, err := s.client.BucketExists(ctx, s.bucket)
	if err != nil {
		return err
	}
	if !ok {
		if err = s.client.MakeBucket(ctx, s.bucket, minio.MakeBucketOptions{}); err != nil {
			return err
		}
	}
	return s.client.SetBucketLifecycle(ctx, s.bucket, &lifecycle.Configuration{Rules: []lifecycle.Rule{{ID: "expire-rendered-pdfs", Status: "Enabled", RuleFilter: lifecycle.Filter{Prefix: "pdf/"}, Expiration: lifecycle.Expiration{Days: 1}}}})
}

func (s *Store) Ready(ctx context.Context) bool {
	ok, err := s.client.BucketExists(ctx, s.bucket)
	return ok && err == nil
}

func (s *Store) Put(ctx context.Context, key string, pdf []byte) error {
	_, err := s.client.PutObject(ctx, s.bucket, key, bytes.NewReader(pdf), int64(len(pdf)), minio.PutObjectOptions{ContentType: "application/pdf", CacheControl: "private, no-store"})
	return err
}

func (s *Store) Link(ctx context.Context, key string, finished time.Time) (string, error) {
	ttl := time.Until(finished.Add(TTL)).Truncate(time.Second)
	if ttl < time.Second {
		return "", errors.New("document expired")
	}
	u, err := s.signer.PresignedGetObject(ctx, s.bucket, key, min(ttl, TTL), nil)
	if err != nil {
		return "", err
	}
	return u.String(), nil
}
