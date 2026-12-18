package storage

import (
	"context"
	"net/url"
	"os"
	"strconv"
	"testing"
	"time"

	"renderpdf/internal/config"
)

func TestSigningNeverExtendsLifetime(t *testing.T) {
	store, err := New(config.Config{Endpoint: "http://minio:9000", PublicEndpoint: "https://download.example.org", Bucket: "unit-test", AccessKey: "unit", SecretKey: "test-only", Region: "us-east-1"})
	if err != nil {
		t.Fatal(err)
	}
	ctx := context.Background()
	link, err := store.Link(ctx, "pdf/workspace/job.pdf", time.Now().Add(-23*time.Hour))
	if err != nil {
		t.Fatal(err)
	}
	u, err := url.Parse(link)
	if err != nil {
		t.Fatal(err)
	}
	ttl, err := strconv.Atoi(u.Query().Get("X-Amz-Expires"))
	if err != nil || ttl > 3600 || ttl < 3595 || u.Host != "download.example.org" || u.Path != "/unit-test/pdf/workspace/job.pdf" {
		t.Fatal("unexpected signing settings")
	}
	if _, err = store.Link(ctx, "pdf/workspace/job.pdf", time.Now().Add(-TTL)); err == nil {
		t.Fatal("expired link renewed")
	}
}

// TestLocalLifecycle verifies the real rule on the dedicated Compose bucket.
// It does not modify policies or issue real cloud requests.
func TestLocalLifecycle(t *testing.T) {
	secret := os.Getenv("RENDERPDF_TEST_MINIO_SECRET")
	if secret == "" {
		t.Skip("requires local MinIO")
	}
	endpoint := "http://127.0.0.1:19000"
	store, err := New(config.Config{Endpoint: endpoint, PublicEndpoint: endpoint, Bucket: "renderpdf", AccessKey: "renderpdf", SecretKey: secret, Region: "us-east-1"})
	if err != nil {
		t.Fatal(err)
	}
	ctx, cancel := context.WithTimeout(context.Background(), 4*time.Second)
	defer cancel()
	rules, err := store.client.GetBucketLifecycle(ctx, store.bucket)
	if err != nil {
		t.Fatal(err)
	}
	for _, r := range rules.Rules {
		if r.Status == "Enabled" && r.Expiration.Days == 1 && (r.RuleFilter.Prefix == "pdf/" || r.Prefix == "pdf/") {
			return
		}
	}
	t.Fatal("one-day lifecycle on pdf/ was not enabled")
}
