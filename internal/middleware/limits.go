package middleware

import (
	"context"
	"errors"
	"github.com/google/uuid"
	"github.com/redis/go-redis/v9"
	"time"
)

var ErrLimit = errors.New("limit reached")
var sliding = redis.NewScript(`
local t=redis.call('TIME')
local ms=t[1]*1000+math.floor(t[2]/1000)
redis.call('ZREMRANGEBYSCORE',KEYS[1],'-inf',ms-60000)
if redis.call('ZCARD',KEYS[1])>=tonumber(ARGV[1]) then return 0 end
redis.call('ZADD',KEYS[1],ms,ARGV[2])
redis.call('PEXPIRE',KEYS[1],60000)
return 1`)

func Rate(ctx context.Context, r *redis.Client, subject string, limit int) error {
	ok, err := sliding.Run(ctx, r, []string{"rate:" + subject}, limit, uuid.NewString()).Int()
	if err == nil && ok == 0 {
		return ErrLimit
	}
	return err
}

// The database guards durable admissions. Redis also counts reservations that
// are still in flight and is rebuilt from the durable count on a cache miss.
var reserve = redis.NewScript(`
local current=tonumber(redis.call('GET',KEYS[1]) or ARGV[1])
if current+tonumber(ARGV[2])>tonumber(ARGV[3]) then return 0 end
redis.call('SET',KEYS[1],current+tonumber(ARGV[2]),'EXAT',ARGV[4])
return 1`)

func Reserve(ctx context.Context, r *redis.Client, key string, used, n, limit int, expires time.Time) error {
	ok, err := reserve.Run(ctx, r, []string{key}, used, n, limit, expires.Unix()).Int()
	if err == nil && ok == 0 {
		return ErrLimit
	}
	return err
}
