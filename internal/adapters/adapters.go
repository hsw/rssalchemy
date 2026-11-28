package adapters

import (
	"context"
	"fmt"
	"time"
)

type WorkQueue interface {
	// Enqueue publishes the task and waits for its result.
	// If the worker reports a failure, the error is a *TaskError.
	Enqueue(ctx context.Context, key string, payload []byte) (result []byte, err error)
}

var ErrKeyNotFound = fmt.Errorf("key not found")

// TaskError is a failure reported by the worker for a task.
type TaskError struct {
	Message string
}

func (e *TaskError) Error() string {
	return "task failed: " + e.Message
}

type Cache interface {
	Get(key string) (result []byte, ts time.Time, err error)
	Set(key string, payload []byte) (err error)
}

type QueueConsumer interface {
	ConsumeQueue(
		ctx context.Context,
		taskFunc func(taskPayload []byte) (cacheKey string, result []byte, err error),
	) error
}
