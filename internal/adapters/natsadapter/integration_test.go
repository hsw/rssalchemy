package natsadapter

import (
	"context"
	"errors"
	"fmt"
	"os"
	"testing"
	"time"

	"github.com/egor3f/rssalchemy/internal/adapters"
	"github.com/nats-io/nats.go"
	"github.com/nats-io/nats.go/jetstream"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

// TestIntegration runs against a real nats-server with JetStream, e.g.
// docker run --rm -p 127.0.0.1:14222:4222 nats:2.15.3 -js
// RSSALCHEMY_NATS_URL=nats://127.0.0.1:14222 go test ./internal/adapters/natsadapter -run Integration
func TestIntegration(t *testing.T) {
	natsURL := os.Getenv("RSSALCHEMY_NATS_URL")
	if natsURL == "" {
		t.Skip("set RSSALCHEMY_NATS_URL to run against a nats-server")
	}
	nc, err := nats.Connect(natsURL)
	require.NoError(t, err)
	defer nc.Close()

	bg := context.Background()
	// a bucket created by an older version (no TTL, DiscardNew) must be upgraded
	// in place, keeping its entries
	js, err := jetstream.New(nc)
	require.NoError(t, err)
	oldKV, err := js.CreateKeyValue(bg, jetstream.KeyValueConfig{Bucket: cacheBucket})
	if err != nil && !errors.Is(err, jetstream.ErrBucketExists) {
		require.NoError(t, err)
	}
	if oldKV != nil {
		_, err = oldKV.Put(bg, "itest_old", []byte("old"))
		require.NoError(t, err)
	}

	// the bucket of the removed cookie manager is deleted, other buckets are kept
	cookieKV, err := js.CreateKeyValue(bg, jetstream.KeyValueConfig{Bucket: legacyCookieBucket})
	require.NoError(t, err)
	_, err = cookieKV.Put(bg, "itest_cookie", []byte("secret=1"))
	require.NoError(t, err)
	const keepBucket = "itest_keep"
	_, err = js.CreateKeyValue(bg, jetstream.KeyValueConfig{Bucket: keepBucket})
	require.NoError(t, err)

	_, err = New(nc, "ITEST_TASKS")
	require.NoError(t, err)
	_, err = js.KeyValue(bg, legacyCookieBucket)
	assert.ErrorIs(t, err, jetstream.ErrBucketNotFound)
	_, err = js.KeyValue(bg, keepBucket)
	assert.NoError(t, err)
	require.NoError(t, js.DeleteKeyValue(bg, keepBucket))
	na, err := New(nc, "ITEST_TASKS") // restart: no changes
	require.NoError(t, err)
	for _, want := range []jetstream.StreamConfig{cacheStreamConfig(), shortStreamConfig()} {
		stream, err := js.Stream(bg, want.Name)
		require.NoError(t, err)
		got := stream.CachedInfo().Config
		assert.Equal(t, jetstream.DiscardOld, got.Discard, want.Name)
		assert.Equal(t, want.MaxAge, got.MaxAge, want.Name)
		assert.Equal(t, want.MaxBytes, got.MaxBytes, want.Name)
	}
	if oldKV != nil {
		entry, err := na.kv.Get(bg, "itest_old")
		require.NoError(t, err)
		assert.Equal(t, "old", string(entry.Value()))
	}

	// a full bucket evicts the oldest entries instead of rejecting puts
	const smallBucket = "itest_small"
	_ = js.DeleteStream(bg, "KV_"+smallBucket)
	small, err := openKV(bg, js, smallBucket, kvStreamConfig(smallBucket, time.Minute, 64<<10))
	require.NoError(t, err)
	for i := range 20 {
		_, err := small.Put(bg, fmt.Sprintf("k%d", i), make([]byte, 16<<10))
		require.NoError(t, err, "put %d", i)
	}
	_, err = small.Get(bg, "k0")
	assert.ErrorIs(t, err, jetstream.ErrKeyNotFound)
	_, err = small.Get(bg, "k19")
	assert.NoError(t, err)
	require.NoError(t, js.DeleteStream(bg, "KV_"+smallBucket))

	const shotKey = "page_screenshot_itest"
	ctx, cancel := context.WithCancel(bg)
	defer cancel()
	go func() {
		_ = na.ConsumeQueue(ctx, func(payload []byte) (string, []byte, error) {
			switch string(payload) {
			case "fail":
				return "", nil, errors.New("no posts on page")
			case "shot":
				return shotKey, []byte("png"), nil
			}
			return "itest_ok", []byte("result"), nil
		})
	}()

	wctx, wcancel := context.WithTimeout(context.Background(), 20*time.Second)
	defer wcancel()
	res, err := na.Enqueue(wctx, "itest_ok", []byte("ok"))
	require.NoError(t, err)
	assert.Equal(t, "result", string(res))

	res, err = na.Enqueue(wctx, shotKey, []byte("shot"))
	require.NoError(t, err)
	assert.Equal(t, "png", string(res))
	_, err = na.kv.Get(bg, shotKey)
	assert.ErrorIs(t, err, jetstream.ErrKeyNotFound, "screenshots stay out of the feed cache")

	start := time.Now()
	_, err = na.Enqueue(wctx, "itest_fail", []byte("fail"))
	var taskErr *adapters.TaskError
	require.ErrorAs(t, err, &taskErr)
	assert.Equal(t, "no posts on page", taskErr.Message)
	assert.Less(t, time.Since(start), 10*time.Second)
}
