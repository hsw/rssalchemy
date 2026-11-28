package natsadapter

import (
	"context"
	"errors"
	"fmt"
	"github.com/egor3f/rssalchemy/internal/adapters"
	"github.com/egor3f/rssalchemy/internal/models"
	"github.com/labstack/gommon/log"
	"github.com/nats-io/nats.go"
	"github.com/nats-io/nats.go/jetstream"
	"sync"
	"time"
)

type NatsAdapter struct {
	jets       jetstream.JetStream
	jstream    jetstream.Stream
	kv         jetstream.KeyValue
	streamName string

	runningMu sync.Mutex
	running   map[string]struct{}
}

const (
	streamMaxAge        = 2 * time.Minute
	streamMaxMsgs       = 1000
	consumerAckWait     = 2 * time.Minute
	consumerMaxDeliver  = 2
	consumerMaxAckPend  = 1
	consumerDurableName = "worker"
)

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

// consumerConfig processes tasks one at a time and redelivers a task at most once.
func consumerConfig() jetstream.ConsumerConfig {
	return jetstream.ConsumerConfig{
		Durable:       consumerDurableName,
		AckWait:       consumerAckWait,
		MaxDeliver:    consumerMaxDeliver,
		MaxAckPending: consumerMaxAckPend,
	}
}

// isExpired reports whether a task published at ts is older than timeout,
// so its result is no longer awaited by anyone.
func isExpired(ts, now time.Time, timeout time.Duration) bool {
	return now.Sub(ts) > timeout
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

	na.jstream, err = na.jets.CreateOrUpdateStream(context.TODO(), streamConfig(streamName))
	if err != nil {
		return nil, fmt.Errorf("create js stream: %w", err)
	}

	na.kv, err = na.jets.CreateKeyValue(context.TODO(), jetstream.KeyValueConfig{
		Bucket: "render_cache",
	})
	if err != nil {
		return nil, fmt.Errorf("create nats kv: %w", err)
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

	watcher, err := na.kv.Watch(ctx, key)
	if err != nil {
		return nil, fmt.Errorf("nats watch failed: %w", err)
	}
	defer watcher.Stop()

	var taskEnqueued bool
	for {
		select {
		case upd := <-watcher.Updates():
			if upd != nil {
				if !taskEnqueued {
					// old value from cache, skipping
					continue
				}
				log.Infof("got value for task: %s, payload=%.100s", key, upd.Value())
				return upd.Value(), nil
			}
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
		case <-ctx.Done():
			log.Warnf("task cancelled by context: %s", key)
			return nil, ctx.Err()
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
	consCtx, err := cons.Consume(func(msg jetstream.Msg) {
		metadata, err := msg.Metadata()
		if err != nil {
			log.Errorf("msg metadata: %v", err)
			return
		}
		seq := metadata.Sequence.Stream
		if isExpired(metadata.Timestamp, time.Now(), models.TaskTimeout) {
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
			}
		}()
		cacheKey, resultPayload, taskErr := taskFunc(msg.Data())

		if err := msg.DoubleAck(ctx); err != nil {
			log.Errorf("double ack seq=%d: %v", seq, err)
		}

		if taskErr != nil {
			log.Errorf("taskFunc seq=%d error: %v", seq, taskErr)
			return
		}

		log.Infof("task finished seq=%d cachekey=%s payload=%.100s", seq, cacheKey, resultPayload)
		if _, err := na.kv.Put(ctx, cacheKey, resultPayload); err != nil {
			log.Errorf("put seq=%d to cache: %v", seq, err)
			return
		}
	})
	if err != nil {
		return fmt.Errorf("consume context: %w", err)
	}
	log.Infof("ready to consume tasks")
	<-ctx.Done()
	log.Infof("stopping consumer")
	consCtx.Stop()
	return nil
}
