package queue

import (
	"context"
	"encoding/json"
	"errors"
	"io"
	"net/http"
	"os"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	"github.com/redis/go-redis/v9"
)

func TestQueueEncryption(t *testing.T) {
	client := redis.NewClient(&redis.Options{})
	defer client.Close()
	q := New(client, "secret", "test-secret")
	task := &Task{ID: "abc", Content: "template", Data: json.RawMessage(`{"ssn":"sensitive"}`)}
	encrypted, err := q.seal(task.ID, state{Task: task})
	if err != nil {
		t.Fatal(err)
	}
	again, err := q.seal(task.ID, state{Task: task})
	if err != nil {
		t.Fatal(err)
	}
	if encrypted == again || strings.Contains(encrypted, "sensitive") {
		t.Fatal("queue ciphertext is not randomized or contains plaintext")
	}
	got, err := q.open(task.ID, encrypted)
	if err != nil || got.Task.Content != task.Content || string(got.Task.Data) != string(task.Data) {
		t.Fatalf("decrypt state: %v", err)
	}
	if _, err := q.open("different-id", encrypted); err == nil {
		t.Fatal("ciphertext moved between job IDs")
	}
	wrongSecret := New(client, "wrong-secret", "test-secret")
	if _, err := wrongSecret.open(task.ID, encrypted); err == nil {
		t.Fatal("ciphertext accepted under incorrect secret")
	}
}

func TestQueueConfiguration(t *testing.T) {
	client := redis.NewClient(&redis.Options{})
	defer client.Close()
	if err := New(client, "", "test-secret").Enqueue(context.Background(), nil); err == nil {
		t.Fatal("empty secret accepted")
	}
	q := New(client, "secret", "test-secret")
	if err := q.Enqueue(context.Background(), []Task{{ID: "ok"}, {ID: "bad", Webhook: "http://127.0.0.1"}}); err == nil {
		t.Fatal("invalid task in batch accepted")
	}
	if err := q.Enqueue(context.Background(), []Task{{ID: "same"}, {ID: "same"}}); err == nil {
		t.Fatal("duplicate task ID accepted")
	}
}

// Set RENDERPDF_TEST_REDIS to a URL for an isolated, empty Redis 7 database.
func TestRedisQueue(t *testing.T) {
	raw := os.Getenv("RENDERPDF_TEST_REDIS")
	if raw == "" {
		t.Skip("requires isolated Redis 7 via RENDERPDF_TEST_REDIS")
	}
	opts, err := redis.ParseURL(raw)
	if err != nil {
		t.Fatal(err)
	}
	client := redis.NewClient(opts)
	defer client.Close()
	ctx := context.Background()
	if n, err := client.DBSize(ctx).Result(); err != nil || n != 0 {
		t.Fatalf("test Redis database must be empty: %d, %v", n, err)
	}
	defer client.Del(ctx, streamKey, stateKey("a"), stateKey("b"), stateKey("c"), stateKey("expired"))
	q := New(client, "test-secret", "test-secret")
	q.lease = 400 * time.Millisecond

	tasks := []Task{
		{ID: "a", Content: "template", Data: json.RawMessage(`{"name":"sensitive"}`), Webhook: "https://example.com/hook"},
		{ID: "b", Content: "another template"},
	}
	if err := q.Enqueue(ctx, []Task{tasks[0], {ID: "invalid", Webhook: "http://localhost"}}); err == nil {
		t.Fatal("invalid batch was accepted")
	}
	if n := client.Exists(ctx, streamKey, stateKey("a")).Val(); n != 0 {
		t.Fatal("invalid batch caused a partial write")
	}
	for i := 0; i < 2; i++ {
		if err := q.Enqueue(ctx, tasks); err != nil {
			t.Fatal(err)
		}
	}
	if n := client.XLen(ctx, streamKey).Val(); n != 2 {
		t.Fatalf("batch replay duplicated jobs: %d", n)
	}
	if err := q.Enqueue(ctx, []Task{{ID: "expired"}}); err != nil {
		t.Fatal(err)
	}
	// Model a payload that expired while waiting in the stream.
	if err := client.Del(ctx, stateKey("expired")).Err(); err != nil {
		t.Fatal(err)
	}
	stored := client.Get(ctx, stateKey("a")).Val()
	ttl := client.TTL(ctx, stateKey("a")).Val()
	if stored == "" || strings.Contains(stored, "sensitive") || ttl <= 0 || ttl > payloadTTL {
		t.Fatal("payload must be encrypted and expire")
	}

	// Leave one message pending by simulating an abandoned consumer.
	if err := client.XGroupCreate(ctx, streamKey, groupName, "0").Err(); err != nil {
		t.Fatal(err)
	}
	if _, err := client.XReadGroup(ctx, &redis.XReadGroupArgs{
		Group: groupName, Consumer: "abandoned", Streams: []string{streamKey, ">"}, Count: 1,
	}).Result(); err != nil {
		t.Fatal(err)
	}

	var aAttempts, bAttempts, webhookAttempts atomic.Int32
	q.httpClient.Transport = roundTripFunc(func(req *http.Request) (*http.Response, error) {
		code := 503
		if webhookAttempts.Add(1) >= 2 {
			code = 200
		}
		return &http.Response{StatusCode: code, Header: http.Header{}, Body: io.NopCloser(strings.NewReader(""))}, nil
	})
	workerCtx, stop := context.WithCancel(ctx)
	defer stop()
	done := make(chan error, 1)
	go func() {
		done <- q.Run(workerCtx, 2, func(ctx context.Context, task Task) (string, string, error) {
			switch task.ID {
			case "a":
				if aAttempts.Add(1) == 1 {
					return "", "", errors.New("transient renderer error")
				}
			case "expired":
				t.Error("expired task reached the processor")
			case "b":
				bAttempts.Add(1)
				time.Sleep(2 * q.lease) // Longer than a lease; heartbeat must prevent reclaims.
			}
			return "completed", "https://files.example.org/pdf", nil
		})
	}()

	deadline := time.Now().Add(12 * time.Second)
	for time.Now().Before(deadline) {
		if client.XLen(ctx, streamKey).Val() == 0 {
			break
		}
		time.Sleep(30 * time.Millisecond)
	}
	stop()
	if err := <-done; err != nil {
		t.Fatal(err)
	}
	if pending, err := client.XPending(ctx, streamKey, groupName).Result(); err != nil || pending.Count != 0 {
		t.Fatalf("pending entries remained: %v %v", pending, err)
	}
	if n := client.XLen(ctx, streamKey).Val(); n != 0 {
		t.Fatalf("stream entries remained: %d", n)
	}
	if aAttempts.Load() != 2 || bAttempts.Load() != 1 || webhookAttempts.Load() != 2 {
		t.Fatalf("unexpected retry counts a=%d b=%d webhook=%d", aAttempts.Load(), bAttempts.Load(), webhookAttempts.Load())
	}
	for _, task := range tasks {
		if got := client.Get(ctx, stateKey(task.ID)).Val(); !strings.HasSuffix(got, "|done") {
			t.Fatal("terminal job retained sensitive payload or did not mark completion")
		}
	}

	// An active processor receives a detached context and completes during shutdown.
	if err := q.Enqueue(ctx, []Task{{ID: "c"}}); err != nil {
		t.Fatal(err)
	}
	started := make(chan struct{})
	release := make(chan struct{})
	workerCtx, stop = context.WithCancel(ctx)
	defer stop()
	go func() {
		done <- q.Run(workerCtx, 1, func(ctx context.Context, task Task) (string, string, error) {
			close(started)
			<-release
			return "completed", "", ctx.Err()
		})
	}()
	select {
	case <-started:
	case <-time.After(3 * time.Second):
		stop()
		t.Fatal("graceful-shutdown task not started")
	}
	stop()
	close(release)
	if err := <-done; err != nil {
		t.Fatal(err)
	}
	if got := client.Get(ctx, stateKey("c")).Val(); !strings.HasSuffix(got, "|done") {
		t.Fatal("shutdown interrupted active task")
	}
}
