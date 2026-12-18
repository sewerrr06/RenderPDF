package middleware

import (
	"context"
	"github.com/google/uuid"
	"github.com/redis/go-redis/v9"
	"os"
	"sync"
	"sync/atomic"
	"testing"
	"time"
)

func TestConcurrentQuota(t *testing.T) {
	addr := os.Getenv("TEST_REDIS_URL")
	if addr == "" {
		t.Skip("set TEST_REDIS_URL")
	}
	opt, err := redis.ParseURL(addr)
	if err != nil {
		t.Fatal(err)
	}
	r := redis.NewClient(opt)
	defer r.Close()
	ctx := context.Background()
	key := uuid.NewString()
	defer r.Del(ctx, key, "rate:"+key)
	var passed atomic.Int32
	var group sync.WaitGroup
	for i := 0; i < 40; i++ {
		group.Go(func() {
			err := Reserve(ctx, r, key, 2, 2, 10, time.Now().Add(time.Hour))
			if err == nil {
				passed.Add(1)
			} else if err != ErrLimit {
				t.Error(err)
			}
		})
	}
	group.Wait()
	if passed.Load() != 4 {
		t.Fatalf("accepted %d batches", passed.Load())
	}
	if Rate(ctx, r, key, 1) != nil || Rate(ctx, r, key, 1) != ErrLimit {
		t.Fatal("sliding limit failed")
	}
}
