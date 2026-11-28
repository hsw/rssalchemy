package natsadapter

import (
	"context"
	"encoding/json"
	"errors"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/egor3f/rssalchemy/internal/adapters"
	"github.com/egor3f/rssalchemy/internal/models"
	"github.com/nats-io/nats.go/jetstream"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

const testStream = "TASKS"

// fakeKV records puts; Watch returns a watcher fed by the test.
type fakeKV struct {
	jetstream.KeyValue
	mu      sync.Mutex
	puts    map[string][]byte
	watched []string
	updates map[string]chan jetstream.KeyValueEntry
}

// ch is the update channel of the watcher on key.
func (kv *fakeKV) ch(key string) chan jetstream.KeyValueEntry {
	kv.mu.Lock()
	defer kv.mu.Unlock()
	if kv.updates[key] == nil {
		kv.updates[key] = make(chan jetstream.KeyValueEntry, 16)
	}
	return kv.updates[key]
}

// fakeBuckets are the result and the short-lived bucket of an adapter.
type fakeBuckets struct{ cache, short *fakeKV }

func newFakeBuckets() fakeBuckets {
	return fakeBuckets{cache: newFakeKV(), short: newFakeKV()}
}

func newFakeKV() *fakeKV {
	return &fakeKV{puts: map[string][]byte{}, updates: map[string]chan jetstream.KeyValueEntry{}}
}

func (kv *fakeKV) Put(_ context.Context, key string, value []byte) (uint64, error) {
	kv.mu.Lock()
	defer kv.mu.Unlock()
	kv.puts[key] = value
	return 1, nil
}

func (kv *fakeKV) Watch(_ context.Context, key string, _ ...jetstream.WatchOpt) (jetstream.KeyWatcher, error) {
	kv.watched = append(kv.watched, key)
	return fakeWatcher{kv.ch(key)}, nil
}

type fakeWatcher struct{ ch chan jetstream.KeyValueEntry }

func (w fakeWatcher) Updates() <-chan jetstream.KeyValueEntry { return w.ch }
func (w fakeWatcher) Stop() error                             { return nil }

type fakeEntry struct {
	jetstream.KeyValueEntry
	key   string
	value []byte
	op    jetstream.KeyValueOp
}

func (e fakeEntry) Key() string                     { return e.key }
func (e fakeEntry) Value() []byte                   { return e.value }
func (e fakeEntry) Operation() jetstream.KeyValueOp { return e.op }

// fakeJS simulates the worker: on publish it sends the reply into the watcher.
type fakeJS struct {
	jetstream.JetStream
	published []string
	onPublish func(subject string)
}

func (js *fakeJS) Publish(_ context.Context, subject string, _ []byte, _ ...jetstream.PublishOpt) (*jetstream.PubAck, error) {
	js.published = append(js.published, subject)
	if js.onPublish != nil {
		js.onPublish(subject)
	}
	return &jetstream.PubAck{}, nil
}

type fakeMsg struct {
	jetstream.Msg
	subject    string
	data       []byte
	ts         time.Time
	terms      int
	acks       int
	inProgress int
}

func (m *fakeMsg) Metadata() (*jetstream.MsgMetadata, error) {
	return &jetstream.MsgMetadata{Timestamp: m.ts}, nil
}
func (m *fakeMsg) Subject() string                   { return m.subject }
func (m *fakeMsg) Data() []byte                      { return m.data }
func (m *fakeMsg) Term() error                       { m.terms++; return nil }
func (m *fakeMsg) InProgress() error                 { m.inProgress++; return nil }
func (m *fakeMsg) DoubleAck(_ context.Context) error { m.acks++; return nil }

func newTestAdapter(b fakeBuckets, js *fakeJS) *NatsAdapter {
	return &NatsAdapter{kv: b.cache, shortKV: b.short, jets: js, streamName: testStream, running: map[string]struct{}{}}
}

func TestStreamAndConsumerConfigInvariants(t *testing.T) {
	assert.Greater(t, streamConfig("tasks").MaxAge, models.TaskTimeout, "tasks must not be evicted before they expire")
	cfg := consumerConfig()
	assert.Zero(t, cfg.MaxAckPending, "default MaxAckPending lets worker replicas run in parallel")
	assert.Greater(t, cfg.AckWait, models.TaskTimeout)
	assert.Equal(t, 1, cfg.MaxDeliver, "a redelivered task would be expired already")
	assert.Greater(t, cacheStreamConfig().MaxAge, 24*time.Hour, "cache must outlive the max feed cache lifetime")
	assert.Greater(t, shortStreamConfig().MaxAge, models.TaskTimeout, "values must outlive the wait for them")
	for _, cfg := range []jetstream.StreamConfig{cacheStreamConfig(), shortStreamConfig()} {
		assert.Positive(t, cfg.MaxBytes, cfg.Name)
		assert.Equal(t, jetstream.DiscardOld, cfg.Discard, "a full bucket must evict old entries, not reject puts: %s", cfg.Name)
		assert.Equal(t, int64(1), cfg.MaxMsgsPerSubject, cfg.Name)
	}
}

type fakeDeleter struct {
	err     error
	buckets []string
}

func (d *fakeDeleter) DeleteKeyValue(_ context.Context, bucket string) error {
	d.buckets = append(d.buckets, bucket)
	return d.err
}

func TestRemoveLegacyCookieStore(t *testing.T) {
	t.Run("deletes only the cookie bucket", func(t *testing.T) {
		d := &fakeDeleter{}
		require.NoError(t, removeLegacyCookieStore(context.Background(), d))
		assert.Equal(t, []string{"cookie_manager_store"}, d.buckets)
	})
	t.Run("missing bucket is not an error", func(t *testing.T) {
		d := &fakeDeleter{err: errors.Join(jetstream.ErrBucketNotFound, jetstream.ErrStreamNotFound)}
		assert.NoError(t, removeLegacyCookieStore(context.Background(), d))
	})
	t.Run("other errors are returned", func(t *testing.T) {
		d := &fakeDeleter{err: errors.New("permission denied")}
		assert.ErrorContains(t, removeLegacyCookieStore(context.Background(), d), "permission denied")
	})
}

func TestResultBucket(t *testing.T) {
	b := newFakeBuckets()
	na := newTestAdapter(b, nil)
	shot := models.Task{TaskType: models.TaskTypePageScreenshot, URL: "https://example.com"}.CacheKey()
	feed := models.Task{TaskType: models.TaskTypeExtract, URL: "https://example.com"}.CacheKey()
	assert.Same(t, b.short, na.resultKV(shot), "screenshots are never read from cache")
	assert.Same(t, b.cache, na.resultKV(feed))
}

func TestHandleMsg(t *testing.T) {
	now := time.Date(2026, 11, 28, 12, 0, 0, 0, time.UTC)
	const key = "extract_abc"
	okFunc := func(_ []byte) (string, []byte, error) { return key, []byte(`{"Title":"t"}`), nil }

	t.Run("success stores result", func(t *testing.T) {
		b := newFakeBuckets()
		msg := &fakeMsg{subject: testStream + "." + key, ts: now.Add(-time.Second)}
		newTestAdapter(b, nil).handleMsg(context.Background(), msg, now, okFunc)
		assert.Equal(t, `{"Title":"t"}`, string(b.cache.puts[key]))
		assert.Empty(t, b.short.puts)
		assert.Equal(t, 1, msg.acks)
		assert.Equal(t, 1, msg.inProgress)
	})

	t.Run("expired task is dropped before taskFunc", func(t *testing.T) {
		b := newFakeBuckets()
		msg := &fakeMsg{subject: testStream + "." + key, ts: now.Add(-models.TaskTimeout - time.Second)}
		called := false
		newTestAdapter(b, nil).handleMsg(context.Background(), msg, now, func(p []byte) (string, []byte, error) {
			called = true
			return okFunc(p)
		})
		assert.False(t, called)
		assert.Equal(t, 1, msg.terms)
		assert.Equal(t, 0, msg.acks)
		assert.Empty(t, b.cache.puts)
		assert.Empty(t, b.short.puts)
	})

	t.Run("task at exactly timeout is processed", func(t *testing.T) {
		b := newFakeBuckets()
		msg := &fakeMsg{subject: testStream + "." + key, ts: now.Add(-models.TaskTimeout)}
		newTestAdapter(b, nil).handleMsg(context.Background(), msg, now, okFunc)
		assert.Equal(t, 0, msg.terms)
		assert.Contains(t, b.cache.puts, key)
	})

	t.Run("task error is reported", func(t *testing.T) {
		b := newFakeBuckets()
		msg := &fakeMsg{subject: testStream + "." + key, ts: now}
		newTestAdapter(b, nil).handleMsg(context.Background(), msg, now, func(_ []byte) (string, []byte, error) {
			return "", nil, errors.New("no posts on page")
		})
		assert.Equal(t, 1, msg.acks)
		assert.NotContains(t, b.cache.puts, key)
		assert.JSONEq(t, `{"error":"no posts on page"}`, string(b.short.puts[errKey(key)]))
	})

	t.Run("long error is truncated", func(t *testing.T) {
		b := newFakeBuckets()
		msg := &fakeMsg{subject: testStream + "." + key, ts: now}
		newTestAdapter(b, nil).handleMsg(context.Background(), msg, now, func(_ []byte) (string, []byte, error) {
			return "", nil, errors.New(strings.Repeat("e", 10*maxErrMessage))
		})
		var env errEnvelope
		require.NoError(t, json.Unmarshal(b.short.puts[errKey(key)], &env))
		assert.Len(t, env.Error, maxErrMessage)
	})

	t.Run("screenshot goes to short bucket", func(t *testing.T) {
		b := newFakeBuckets()
		shotKey := models.CacheKeyPrefix(models.TaskTypePageScreenshot) + "abc"
		msg := &fakeMsg{subject: testStream + "." + shotKey, ts: now}
		newTestAdapter(b, nil).handleMsg(context.Background(), msg, now, func(_ []byte) (string, []byte, error) {
			return shotKey, []byte("png"), nil
		})
		assert.Equal(t, "png", string(b.short.puts[shotKey]))
		assert.Empty(t, b.cache.puts)
	})

	t.Run("panic is recovered and reported", func(t *testing.T) {
		b := newFakeBuckets()
		msg := &fakeMsg{subject: testStream + "." + key, ts: now}
		newTestAdapter(b, nil).handleMsg(context.Background(), msg, now, func(_ []byte) (string, []byte, error) {
			panic("boom")
		})
		assert.Equal(t, 1, msg.terms)
		assert.JSONEq(t, `{"error":"internal error"}`, string(b.short.puts[errKey(key)]))
	})
}

func TestEnqueue(t *testing.T) {
	const key = "extract_abc"
	reply := func(kv *fakeKV, e fakeEntry) func(string) {
		return func(string) { kv.ch(e.key) <- e }
	}
	stale := func(b fakeBuckets) {
		// initial values delivered by a watcher before its nil marker are old ones
		b.cache.ch(key) <- fakeEntry{key: key, value: []byte("old"), op: jetstream.KeyValuePut}
		b.cache.ch(key) <- nil
		b.short.ch(errKey(key)) <- fakeEntry{key: errKey(key), value: []byte(`{"error":"old"}`), op: jetstream.KeyValuePut}
		b.short.ch(errKey(key)) <- nil
	}

	t.Run("result", func(t *testing.T) {
		b := newFakeBuckets()
		js := &fakeJS{}
		js.onPublish = reply(b.cache, fakeEntry{key: key, value: []byte("new"), op: jetstream.KeyValuePut})
		stale(b)
		res, err := newTestAdapter(b, js).Enqueue(context.Background(), key, []byte("task"))
		require.NoError(t, err)
		assert.Equal(t, "new", string(res))
		assert.Equal(t, []string{testStream + "." + key}, js.published)
		assert.Equal(t, []string{key}, b.cache.watched)
		assert.Equal(t, []string{errKey(key)}, b.short.watched)
	})

	t.Run("screenshot result from short bucket", func(t *testing.T) {
		shotKey := models.CacheKeyPrefix(models.TaskTypePageScreenshot) + "abc"
		b := newFakeBuckets()
		js := &fakeJS{}
		js.onPublish = reply(b.short, fakeEntry{key: shotKey, value: []byte("png"), op: jetstream.KeyValuePut})
		b.short.ch(shotKey) <- nil
		b.short.ch(errKey(shotKey)) <- nil
		res, err := newTestAdapter(b, js).Enqueue(context.Background(), shotKey, []byte("task"))
		require.NoError(t, err)
		assert.Equal(t, "png", string(res))
		assert.Equal(t, []string{shotKey, errKey(shotKey)}, b.short.watched)
		assert.Empty(t, b.cache.watched)
	})

	t.Run("publish waits for both watchers", func(t *testing.T) {
		b := newFakeBuckets()
		js := &fakeJS{}
		b.cache.ch(key) <- nil
		ctx, cancel := context.WithTimeout(context.Background(), 20*time.Millisecond)
		defer cancel()
		_, err := newTestAdapter(b, js).Enqueue(ctx, key, []byte("task"))
		assert.ErrorIs(t, err, context.DeadlineExceeded)
		assert.Empty(t, js.published, "old error could still arrive and be taken as new")
	})

	t.Run("worker error", func(t *testing.T) {
		b := newFakeBuckets()
		js := &fakeJS{}
		js.onPublish = reply(b.short, fakeEntry{key: errKey(key), value: []byte(`{"error":"blocked host"}`), op: jetstream.KeyValuePut})
		stale(b)
		_, err := newTestAdapter(b, js).Enqueue(context.Background(), key, []byte("task"))
		var taskErr *adapters.TaskError
		require.ErrorAs(t, err, &taskErr)
		assert.Equal(t, "blocked host", taskErr.Message)
	})

	t.Run("timeout", func(t *testing.T) {
		b := newFakeBuckets()
		b.cache.ch(key) <- nil
		b.short.ch(errKey(key)) <- nil
		ctx, cancel := context.WithTimeout(context.Background(), 10*time.Millisecond)
		defer cancel()
		_, err := newTestAdapter(b, &fakeJS{}).Enqueue(ctx, key, []byte("task"))
		assert.ErrorIs(t, err, context.DeadlineExceeded)
	})
}
