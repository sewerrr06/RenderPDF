package queue

import (
	"context"
	"crypto/aes"
	"crypto/cipher"
	"crypto/rand"
	"crypto/sha256"
	"encoding/base64"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"log/slog"
	"net/http"
	"strings"
	"sync"
	"time"

	"github.com/redis/go-redis/v9"
)

const (
	streamKey      = "renderpdf:{queue}:stream"
	groupName      = "render-workers"
	payloadTTL     = 24 * time.Hour
	defaultLease   = time.Minute
	attemptTimeout = 2 * time.Minute
)

// Task holds the rendering inputs. Redis stores its encrypted representation.
type Task struct {
	ID, Workspace, Engine, Content, Webhook string
	Data                                    json.RawMessage
}

type state struct {
	Task     *Task     `json:"task,omitempty"`
	Delivery *delivery `json:"delivery,omitempty"`
}

type delivery struct {
	Workspace string `json:"workspace"`
	Webhook   string `json:"webhook"`
	JobID     string `json:"job_id"`
	Status    string `json:"status"`
	URL       string `json:"url,omitempty"`
}

type Queue struct {
	client     *redis.Client
	cipher     cipher.AEAD
	secret     []byte
	owner      string
	httpClient *http.Client

	initErr error
	lease   time.Duration
}

// New uses separate secrets for callback signing and payload encryption. Producers and workers must use the same persistent secret.
func New(client *redis.Client, secret, signingSecret string) *Queue {
	q := &Queue{client: client, secret: []byte(signingSecret), httpClient: webhookClient(), lease: defaultLease}
	if client == nil || secret == "" || signingSecret == "" {
		q.initErr = errors.New("queue requires Redis and a non-empty secret")
		return q
	}
	key := sha256.Sum256([]byte("renderpdf queue encryption v1\x00" + secret))
	block, err := aes.NewCipher(key[:])
	if err != nil {
		q.initErr = err
		return q
	}
	q.cipher, q.initErr = cipher.NewGCM(block)
	return q
}

func stateKey(id string) string {
	hash := sha256.Sum256([]byte(id))
	return "renderpdf:{queue}:job:" + hex.EncodeToString(hash[:])
}

func (q *Queue) seal(id string, value state) (string, error) {
	plain, err := json.Marshal(value)
	if err != nil {
		return "", errors.New("queue inputs could not be encoded")
	}
	nonce := make([]byte, q.cipher.NonceSize())
	if _, err := rand.Read(nonce); err != nil {
		return "", err
	}
	ciphertext := q.cipher.Seal(nonce, nonce, plain, []byte(id))
	return base64.RawStdEncoding.EncodeToString(ciphertext), nil
}

func (q *Queue) open(id, encrypted string) (state, error) {
	var value state
	ciphertext, err := base64.RawStdEncoding.DecodeString(encrypted)
	if err != nil || len(ciphertext) < q.cipher.NonceSize()+q.cipher.Overhead() {
		return value, errors.New("invalid queue ciphertext")
	}
	size := q.cipher.NonceSize()
	plain, err := q.cipher.Open(nil, ciphertext[:size], ciphertext[size:], []byte(id))
	if err != nil {
		return value, errors.New("queue ciphertext authentication failed")
	}
	if err := json.Unmarshal(plain, &value); err != nil {
		return value, errors.New("invalid queue state")
	}
	if (value.Task == nil) == (value.Delivery == nil) {
		return value, errors.New("inconsistent queue state")
	}
	return value, nil
}

// The operation is atomic from readers' perspective. Retrying a batch after an
// ambiguous Redis/network error does not enqueue an existing job ID again.
var enqueueScript = redis.NewScript(`
local typ = redis.call('TYPE', KEYS[1]).ok
if typ ~= 'none' and typ ~= 'stream' then
	return redis.error_reply('invalid queue stream type')
end
for i = 2, #KEYS do
	if redis.call('EXISTS', KEYS[i]) == 0 then
		local j = 2 * (i - 2) + 2
		local entry = redis.call('XADD', KEYS[1], '*', 'job', ARGV[j])
		redis.call('SET', KEYS[i], entry .. '|' .. ARGV[j + 1], 'EX', ARGV[1])
	end
end
return 1
`)

// Enqueue submits up to 100 tasks as one Redis operation. A job ID identifies
// one immutable task for the retention period; resubmissions are idempotent.
func (q *Queue) Enqueue(ctx context.Context, tasks []Task) error {
	if q.initErr != nil {
		return q.initErr
	}
	if len(tasks) == 0 {
		return nil
	}
	if len(tasks) > 100 {
		return errors.New("batch exceeds 100 tasks")
	}
	keys := make([]string, 1, len(tasks)+1)
	keys[0] = streamKey
	args := make([]any, 1, 2*len(tasks)+1)
	args[0] = int64(payloadTTL.Seconds())
	seen := make(map[string]struct{}, len(tasks))
	for i := range tasks {
		task := &tasks[i]
		if task.ID == "" {
			return errors.New("queue task requires job ID")
		}
		if _, exists := seen[task.ID]; exists {
			return errors.New("duplicate job ID in batch")
		}
		seen[task.ID] = struct{}{}
		if err := ValidateWebhook(task.Webhook); err != nil {
			return err
		}
		encrypted, err := q.seal(task.ID, state{Task: task})
		if err != nil {
			return err
		}
		keys = append(keys, stateKey(task.ID))
		args = append(args, task.ID, encrypted)
	}
	return enqueueScript.Run(ctx, q.client, keys, args...).Err()
}

// The owner check is atomic with each state change. Only the consumer that
// currently owns the entry in the pending list may renew it or complete it.
const ownerCheck = `
local pending = redis.call('XPENDING', KEYS[1], ARGV[1], ARGV[2], ARGV[2], 1)
if #pending == 0 or pending[1][2] ~= ARGV[3] then
	return 0
end
`

var renewScript = redis.NewScript(ownerCheck + `
redis.call('XCLAIM', KEYS[1], ARGV[1], ARGV[3], 0, ARGV[2], 'JUSTID')
return 1
`)

var deliveryScript = redis.NewScript(ownerCheck + `
local current = redis.call('GET', KEYS[2])
local prefix = ARGV[2] .. '|'
if not current or string.sub(current, 1, #prefix) ~= prefix then
	return 0
end
redis.call('SET', KEYS[2], prefix .. ARGV[4], 'EX', ARGV[5])
return 1
`)

var finishScript = redis.NewScript(ownerCheck + `
local prefix = ARGV[2] .. '|'
if #KEYS == 2 then
	local current = redis.call('GET', KEYS[2])
	if current and string.sub(current, 1, #prefix) == prefix then
		redis.call('SET', KEYS[2], prefix .. 'done', 'EX', ARGV[4])
	end
end
redis.call('XACK', KEYS[1], ARGV[1], ARGV[2])
redis.call('XDEL', KEYS[1], ARGV[2])
return 1
`)

var removeConsumerScript = redis.NewScript(`
local pending = redis.call('XPENDING', KEYS[1], ARGV[1], '-', '+', 1, ARGV[2])
if #pending == 0 then
	return redis.call('XGROUP', 'DELCONSUMER', KEYS[1], ARGV[1], ARGV[2])
end
return 0
`)

type processor = func(context.Context, Task) (status string, url string, err error)

// Run consumes new and abandoned jobs until ctx is canceled. Active attempts
// finish with their own deadline. process must persist its terminal outcome
// before returning nil, and tolerate retries following a worker interruption.
func (q *Queue) Run(ctx context.Context, concurrency int, process func(context.Context, Task) (status string, url string, err error)) error {
	if q.initErr != nil {
		return q.initErr
	}
	if concurrency <= 0 || process == nil {
		return errors.New("queue requires positive concurrency and a processor")
	}
	if err := q.ensureGroup(ctx); err != nil {
		return fmt.Errorf("initialize queue consumer group: %w", err)
	}

	consumers := make([]string, concurrency)
	for i := range consumers {
		random := make([]byte, 16)
		if _, err := rand.Read(random); err != nil {
			return err
		}
		consumers[i] = hex.EncodeToString(random)
	}

	var workers sync.WaitGroup
	for _, consumer := range consumers {
		workers.Add(1)
		go func(consumer string) {
			defer workers.Done()
			q.consume(ctx, consumer, process)
		}(consumer)
	}
	workers.Wait()
	return nil
}

func (q *Queue) ensureGroup(ctx context.Context) error {
	err := q.client.XGroupCreateMkStream(ctx, streamKey, groupName, "0").Err()
	if err != nil && !strings.HasPrefix(err.Error(), "BUSYGROUP") {
		return err
	}
	return nil
}

func (q *Queue) consume(ctx context.Context, consumer string, process processor) {
	defer func() {
		cleanup, cancel := context.WithTimeout(context.WithoutCancel(ctx), 3*time.Second)
		defer cancel()
		// DELCONSUMER destroys pending entries; remove only empty consumers.
		_ = removeConsumerScript.Run(cleanup, q.client, []string{streamKey}, groupName, consumer).Err()
	}()
	cursor := "0-0"
	for ctx.Err() == nil {
		claimed, next, err := q.client.XAutoClaim(ctx, &redis.XAutoClaimArgs{
			Stream: streamKey, Group: groupName, Consumer: consumer,
			MinIdle: q.lease, Start: cursor, Count: 1,
		}).Result()
		if err != nil && !errors.Is(err, redis.Nil) {
			if !q.waitForRedis(ctx, err) {
				return
			}
			continue
		}
		if next != "" {
			cursor = next
		}
		for _, msg := range claimed {
			q.attempt(ctx, consumer, msg, process)
		}
		if len(claimed) > 0 || ctx.Err() != nil {
			continue
		}

		items, err := q.client.XReadGroup(ctx, &redis.XReadGroupArgs{
			Group: groupName, Consumer: consumer, Streams: []string{streamKey, ">"},
			Count: 1, Block: time.Second,
		}).Result()
		if errors.Is(err, redis.Nil) {
			continue
		}
		if err != nil {
			if !q.waitForRedis(ctx, err) {
				return
			}
			continue
		}
		for _, item := range items {
			for _, msg := range item.Messages {
				q.attempt(ctx, consumer, msg, process)
			}
		}
	}
}

func (q *Queue) waitForRedis(ctx context.Context, receiveErr error) bool {
	if ctx.Err() != nil {
		return false
	}
	// Recover the consumer group if Redis lost its state or the stream was deleted.
	if strings.HasPrefix(receiveErr.Error(), "NOGROUP") && q.ensureGroup(ctx) == nil {
		return true
	}
	slog.Warn("render queue receive failed; retrying")
	timer := time.NewTimer(time.Second)
	defer timer.Stop()
	select {
	case <-ctx.Done():
		return false
	case <-timer.C:
		return true
	}
}

func (q *Queue) attempt(parent context.Context, consumer string, msg redis.XMessage, process processor) {
	if parent.Err() != nil {
		// A message read concurrently with shutdown stays pending for recovery.
		return
	}
	ctx, cancel := context.WithTimeout(context.WithoutCancel(parent), attemptTimeout)
	defer cancel()
	owned, err := renewScript.Run(ctx, q.client, []string{streamKey}, groupName, msg.ID, consumer).Int()
	if err != nil || owned != 1 {
		return
	}

	// Keep the pending entry owned during processing, including webhook delivery.
	heartbeatDone := make(chan struct{})
	go func() {
		defer close(heartbeatDone)
		timer := time.NewTicker(q.lease / 4)
		defer timer.Stop()
		for {
			select {
			case <-ctx.Done():
				return
			case <-timer.C:
				owned, err := renewScript.Run(ctx, q.client, []string{streamKey}, groupName, msg.ID, consumer).Int()
				if err != nil || owned != 1 {
					cancel()
					return
				}
			}
		}
	}()

	if err := q.handle(ctx, consumer, msg, process); err != nil {
		// User-controlled render errors and webhook URLs may contain sensitive data.
		slog.Warn("render queue attempt failed; will retry")
	}
	cancel()
	<-heartbeatDone
}

func (q *Queue) handle(ctx context.Context, consumer string, msg redis.XMessage, process processor) error {
	id, ok := msg.Values["job"].(string)
	if !ok || id == "" {
		return q.finish(ctx, consumer, msg.ID, "")
	}
	key := stateKey(id)
	stored, err := q.client.Get(ctx, key).Result()
	if errors.Is(err, redis.Nil) {
		// The payload expired. Remove only the abandoned stream entry.
		slog.Warn("render queue payload expired")
		return q.finish(ctx, consumer, msg.ID, "")
	}
	if err != nil {
		return err
	}
	entry, encrypted, ok := strings.Cut(stored, "|")
	if !ok || entry != msg.ID {
		// This entry belongs to an expired, superseded submission.
		return q.finish(ctx, consumer, msg.ID, "")
	}
	if encrypted == "done" {
		return q.finish(ctx, consumer, msg.ID, key)
	}
	value, err := q.open(id, encrypted)
	if err != nil {
		return err
	}
	if value.Task != nil {
		if value.Task.ID != id {
			return errors.New("inconsistent task identifier")
		}
		status, url, err := callProcessor(ctx, process, *value.Task)
		if err != nil {
			return err
		}
		if status != "completed" && status != "failed" {
			return errors.New("processor did not return a terminal status")
		}
		if value.Task.Webhook == "" {
			return q.finish(ctx, consumer, msg.ID, key)
		}
		value = state{Delivery: &delivery{
			Workspace: value.Task.Workspace, Webhook: value.Task.Webhook, JobID: id, Status: status, URL: url,
		}}
		encrypted, err := q.seal(id, value)
		if err != nil {
			return err
		}
		saved, err := deliveryScript.Run(ctx, q.client, []string{streamKey, key},
			groupName, msg.ID, consumer, encrypted, int64(payloadTTL.Seconds())).Int()
		if err != nil {
			return err
		}
		if saved != 1 {
			return errors.New("queue ownership or payload expired")
		}
	}
	if err := q.sendWebhook(ctx, *value.Delivery); err != nil {
		// Retain the encrypted delivery only. A retry never runs the renderer again.
		return err
	}
	return q.finish(ctx, consumer, msg.ID, key)
}

func callProcessor(ctx context.Context, process processor, task Task) (status, url string, err error) {
	defer func() {
		if recover() != nil {
			err = errors.New("queue processor panicked")
		}
	}()
	return process(ctx, task)
}

func (q *Queue) finish(ctx context.Context, consumer, entry, key string) error {
	keys := []string{streamKey}
	if key != "" {
		keys = append(keys, key)
	}
	finished, err := finishScript.Run(ctx, q.client, keys,
		groupName, entry, consumer, int64(payloadTTL.Seconds())).Int()
	if err != nil {
		return err
	}
	if finished != 1 {
		return errors.New("queue ownership expired")
	}
	return nil
}
