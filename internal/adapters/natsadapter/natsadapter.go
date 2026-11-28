package natsadapter

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"github.com/egor3f/rssalchemy/internal/adapters"
	"github.com/egor3f/rssalchemy/internal/models"
	"github.com/labstack/gommon/log"
	"github.com/nats-io/nats.go"
	"github.com/nats-io/nats.go/jetstream"
	"strings"
	"sync"
	"time"
)

type NatsAdapter struct {
	jets    jetstream.JetStream
	jstream jetstream.Stream
	// kv holds feed results (cacheBucket)
	kv jetstream.KeyValue
	// shortKV holds screenshots and task errors (shortBucket)
	shortKV    jetstream.KeyValue
	streamName string

	runningMu sync.Mutex
	running   map[string]struct{}
}

const (
	streamMaxAge    = 2 * time.Minute
	streamMaxMsgs   = 1000
	consumerAckWait = 2 * time.Minute
	// A redelivered task would arrive after AckWait, when it is already older
	// than TaskTimeout and would be dropped anyway, so it is delivered once.
	consumerMaxDeliver  = 1
	consumerDurableName = "worker"
	fetchMaxWait        = 5 * time.Second
	fetchRetryDelay     = time.Second

	cacheBucket = "render_cache"
	// cacheTTL must exceed the max cache lifetime of a feed (24h)
	cacheTTL      = 25 * time.Hour
	cacheMaxBytes = 2 << 30

	// shortBucket holds values read only by the waiting webserver: screenshots
	// (never served from cache) and task errors. They are useless after TaskTimeout.
	shortBucket   = "render_short"
	shortTTL      = 5 * time.Minute
	shortMaxBytes = 256 << 20

	kvDuplicateWindow = 2 * time.Minute

	// errKeyPrefix marks KV entries with a task failure reported by the worker
	errKeyPrefix  = "error_"
	maxErrMessage = 1024

	// legacyCookieBucket is the KV bucket of the removed NATS cookie manager.
	// It holds plaintext cookies without TTL and is deleted on startup.
	legacyCookieBucket = "cookie_manager_store"
)

// errEnvelope is stored under errKey(key) when a task fails.
type errEnvelope struct {
	Error string `json:"error"`
}

func errKey(key string) string {
	return errKeyPrefix + key
}

// streamConfig bounds the task queue: old tasks expire, and a flood of tasks
// evicts the oldest ones instead of growing the stream without limit.
func streamConfig(streamName string) jetstream.StreamConfig {
	return jetstream.StreamConfig{
		Name:        streamName,
		Subjects:    []string{fmt.Sprintf("%s.>", streamName)},
		Retention:   jetstream.WorkQueuePolicy,
		AllowDirect: true,
		MaxAge:      streamMaxAge,
		MaxMsgs:     streamMaxMsgs,
		Discard:     jetstream.DiscardOld,
	}
}

// consumerConfig is shared by all workers. MaxAckPending is left at the default,
// so several worker replicas process tasks in parallel; each worker pulls one
// task at a time (see ConsumeQueue).
func consumerConfig() jetstream.ConsumerConfig {
	return jetstream.ConsumerConfig{
		Durable:    consumerDurableName,
		AckWait:    consumerAckWait,
		MaxDeliver: consumerMaxDeliver,
	}
}

// kvStreamConfig is the backing stream of a KV bucket, as nats.go creates it,
// but with DiscardOld: nats.go forces DiscardNew, so a full bucket would reject
// every put (results and errors alike) until entries expire. With DiscardOld
// the oldest entries are evicted instead.
func kvStreamConfig(bucket string, ttl time.Duration, maxBytes int64) jetstream.StreamConfig {
	return jetstream.StreamConfig{
		Name:              "KV_" + bucket,
		Subjects:          []string{fmt.Sprintf("$KV.%s.>", bucket)},
		MaxMsgsPerSubject: 1,
		MaxBytes:          maxBytes,
		MaxAge:            ttl,
		MaxMsgSize:        -1,
		MaxMsgs:           -1,
		MaxConsumers:      -1,
		Replicas:          1,
		AllowRollup:       true,
		DenyDelete:        true,
		AllowDirect:       true,
		Duplicates:        min(kvDuplicateWindow, ttl),
		Discard:           jetstream.DiscardOld,
	}
}

func cacheStreamConfig() jetstream.StreamConfig {
	return kvStreamConfig(cacheBucket, cacheTTL, cacheMaxBytes)
}

func shortStreamConfig() jetstream.StreamConfig {
	return kvStreamConfig(shortBucket, shortTTL, shortMaxBytes)
}

// openKV creates or upgrades in place the bucket's backing stream and opens it.
func openKV(ctx context.Context, jets jetstream.JetStream, bucket string, cfg jetstream.StreamConfig) (jetstream.KeyValue, error) {
	if _, err := jets.CreateOrUpdateStream(ctx, cfg); err != nil {
		return nil, fmt.Errorf("create kv stream %s: %w", cfg.Name, err)
	}
	kv, err := jets.KeyValue(ctx, bucket)
	if err != nil {
		return nil, fmt.Errorf("open kv %s: %w", bucket, err)
	}
	return kv, nil
}

// kvDeleter is the part of jetstream.JetStream used by removeLegacyCookieStore.
type kvDeleter interface {
	DeleteKeyValue(ctx context.Context, bucket string) error
}

// removeLegacyCookieStore deletes the bucket left by the removed cookie
// manager, so stored cookies do not outlive the upgrade. Only this exact
// bucket is touched; a missing bucket is not an error.
func removeLegacyCookieStore(ctx context.Context, jets kvDeleter) error {
	err := jets.DeleteKeyValue(ctx, legacyCookieBucket)
	if errors.Is(err, jetstream.ErrBucketNotFound) {
		return nil
	}
	if err != nil {
		return fmt.Errorf("delete legacy kv %s: %w", legacyCookieBucket, err)
	}
	log.Infof("deleted legacy cookie store kv bucket %s", legacyCookieBucket)
	return nil
}

// isShortKey reports whether the result for key goes to the short-lived bucket.
func isShortKey(key string) bool {
	return strings.HasPrefix(key, models.CacheKeyPrefix(models.TaskTypePageScreenshot))
}

// resultKV is the bucket the result for key is stored in.
func (na *NatsAdapter) resultKV(key string) jetstream.KeyValue {
	if isShortKey(key) {
		return na.shortKV
	}
	return na.kv
}

func New(natsc *nats.Conn, streamName string) (*NatsAdapter, error) {
	na := NatsAdapter{}
	var err error

	if len(streamName) == 0 {
		return nil, fmt.Errorf("stream name is empty")
	}
	na.streamName = streamName

	na.jets, err = jetstream.New(natsc)
	if err != nil {
		return nil, fmt.Errorf("create jetstream: %w", err)
	}

	if err := removeLegacyCookieStore(context.TODO(), na.jets); err != nil {
		return nil, err
	}

	na.jstream, err = na.jets.CreateOrUpdateStream(context.TODO(), streamConfig(streamName))
	if err != nil {
		return nil, fmt.Errorf("create js stream: %w", err)
	}

	na.kv, err = openKV(context.TODO(), na.jets, cacheBucket, cacheStreamConfig())
	if err != nil {
		return nil, err
	}
	na.shortKV, err = openKV(context.TODO(), na.jets, shortBucket, shortStreamConfig())
	if err != nil {
		return nil, err
	}

	na.running = make(map[string]struct{})

	return &na, nil
}

func (na *NatsAdapter) Enqueue(ctx context.Context, key string, payload []byte) ([]byte, error) {
	// prevent resubmitting already running task
	na.runningMu.Lock()
	_, alreadyRunning := na.running[key]
	na.running[key] = struct{}{}
	na.runningMu.Unlock()
	defer func() {
		na.runningMu.Lock()
		delete(na.running, key)
		na.runningMu.Unlock()
	}()

	resultWatcher, err := na.resultKV(key).Watch(ctx, key)
	if err != nil {
		return nil, fmt.Errorf("nats watch failed: %w", err)
	}
	defer resultWatcher.Stop()
	errWatcher, err := na.shortKV.Watch(ctx, errKey(key))
	if err != nil {
		return nil, fmt.Errorf("nats watch failed: %w", err)
	}
	defer errWatcher.Stop()

	// each watcher first delivers the current (old) value, then nil
	var resultReady, errReady, taskEnqueued bool
	for {
		var upd jetstream.KeyValueEntry
		var isErr bool
		select {
		case upd = <-resultWatcher.Updates():
			if upd == nil {
				resultReady = true
			}
		case upd = <-errWatcher.Updates():
			isErr = true
			if upd == nil {
				errReady = true
			}
		case <-ctx.Done():
			log.Warnf("task cancelled by context: %s", key)
			return nil, ctx.Err()
		}
		if upd != nil {
			if !taskEnqueued || upd.Operation() != jetstream.KeyValuePut {
				// old value from cache, skipping
				continue
			}
			if isErr {
				var env errEnvelope
				if err := json.Unmarshal(upd.Value(), &env); err != nil {
					env.Error = "unknown error"
				}
				log.Infof("got error for task: %s: %s", key, env.Error)
				return nil, &adapters.TaskError{Message: env.Error}
			}
			log.Infof("got value for task: %s, payload=%.100s", key, upd.Value())
			return upd.Value(), nil
		}
		if !taskEnqueued && resultReady && errReady {
			taskEnqueued = true
			if alreadyRunning {
				log.Infof("already running: %s", key)
				continue
			}
			log.Infof("sending task to queue: %s", key)
			_, err = na.jets.Publish(
				ctx,
				fmt.Sprintf("%s.%s", na.streamName, key),
				payload,
			)
			if err != nil {
				return nil, fmt.Errorf("nats publish error: %v", err)
			}
		}
	}
}

func (na *NatsAdapter) Get(key string) (result []byte, ts time.Time, err error) {
	entry, err := na.kv.Get(context.TODO(), key)
	if err != nil {
		if errors.Is(err, jetstream.ErrKeyNotFound) {
			return nil, time.Time{}, adapters.ErrKeyNotFound
		}
		return nil, time.Time{}, fmt.Errorf("nats: %w", err)
	}
	return entry.Value(), entry.Created(), nil
}

func (na *NatsAdapter) Set(key string, payload []byte) error {
	_, err := na.kv.Put(context.TODO(), key, payload)
	if err != nil {
		return fmt.Errorf("nats: %w", err)
	}
	return nil
}

func (na *NatsAdapter) ConsumeQueue(
	ctx context.Context,
	taskFunc func(taskPayload []byte) (cacheKey string, result []byte, err error),
) error {
	cons, err := na.jstream.CreateOrUpdateConsumer(ctx, consumerConfig())
	if err != nil {
		return fmt.Errorf("create js consumer: %w", err)
	}
	log.Infof("ready to consume tasks")
	// fetch one task at a time: a prefetched task would wait for the current one
	// (and could expire) while another worker replica is idle
	for ctx.Err() == nil {
		msg, err := cons.Next(jetstream.FetchMaxWait(fetchMaxWait))
		if err != nil {
			if errors.Is(err, nats.ErrTimeout) || errors.Is(err, jetstream.ErrNoMessages) {
				continue
			}
			log.Errorf("fetch task: %v", err)
			select {
			case <-ctx.Done():
			case <-time.After(fetchRetryDelay):
			}
			continue
		}
		na.handleMsg(ctx, msg, time.Now(), taskFunc)
	}
	log.Infof("stopping consumer")
	return nil
}

// handleMsg processes one task message. Any failure is reported to the waiting
// webserver through an error entry in KV, so it does not wait for the timeout.
func (na *NatsAdapter) handleMsg(
	ctx context.Context,
	msg jetstream.Msg,
	now time.Time,
	taskFunc func(taskPayload []byte) (cacheKey string, result []byte, err error),
) {
	metadata, err := msg.Metadata()
	if err != nil {
		log.Errorf("msg metadata: %v", err)
		return
	}
	seq := metadata.Sequence.Stream
	key := strings.TrimPrefix(msg.Subject(), na.streamName+".")
	if now.Sub(metadata.Timestamp) > models.TaskTimeout {
		// nobody waits for the result anymore
		log.Warnf("task seq=%d expired (published %s), dropping", seq, metadata.Timestamp)
		if err := msg.Term(); err != nil {
			log.Errorf("term expired seq=%d: %v", seq, err)
		}
		return
	}
	if err := msg.InProgress(); err != nil {
		log.Errorf("task seq=%d inProgress: %v", seq, err)
	}
	log.Infof("got task seq=%d payload=%.100s", seq, msg.Data())

	defer func() {
		if err := recover(); err != nil {
			log.Errorf("recovered panic from consumer: %v", err)
			if err := msg.Term(); err != nil {
				log.Errorf("term in recover: %v", err)
			}
			na.putError(ctx, seq, key, "internal error")
		}
	}()
	cacheKey, resultPayload, taskErr := taskFunc(msg.Data())

	if err := msg.DoubleAck(ctx); err != nil {
		log.Errorf("double ack seq=%d: %v", seq, err)
	}

	if taskErr != nil {
		log.Errorf("taskFunc seq=%d error: %v", seq, taskErr)
		na.putError(ctx, seq, key, taskErr.Error())
		return
	}

	log.Infof("task finished seq=%d cachekey=%s payload=%.100s", seq, cacheKey, resultPayload)
	if _, err := na.resultKV(cacheKey).Put(ctx, cacheKey, resultPayload); err != nil {
		log.Errorf("put seq=%d to cache: %v", seq, err)
		na.putError(ctx, seq, key, "store result failed")
		return
	}
}

func (na *NatsAdapter) putError(ctx context.Context, seq uint64, key string, message string) {
	if key == "" {
		return
	}
	if len(message) > maxErrMessage {
		message = message[:maxErrMessage]
	}
	payload, err := json.Marshal(errEnvelope{Error: message})
	if err != nil {
		log.Errorf("marshal error seq=%d: %v", seq, err)
		return
	}
	if _, err := na.shortKV.Put(ctx, errKey(key), payload); err != nil {
		log.Errorf("put error seq=%d: %v", seq, err)
	}
}
