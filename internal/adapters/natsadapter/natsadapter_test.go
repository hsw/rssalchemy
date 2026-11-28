package natsadapter

import (
	"testing"
	"time"

	"github.com/egor3f/rssalchemy/internal/models"
	"github.com/nats-io/nats.go/jetstream"
	"github.com/stretchr/testify/assert"
)

func TestStreamConfig(t *testing.T) {
	cfg := streamConfig("tasks")
	assert.Equal(t, "tasks", cfg.Name)
	assert.Equal(t, []string{"tasks.>"}, cfg.Subjects)
	assert.Equal(t, jetstream.WorkQueuePolicy, cfg.Retention)
	assert.Equal(t, 2*time.Minute, cfg.MaxAge)
	assert.Equal(t, int64(1000), cfg.MaxMsgs)
	assert.Equal(t, jetstream.DiscardOld, cfg.Discard)
}

func TestConsumerConfig(t *testing.T) {
	cfg := consumerConfig()
	assert.Equal(t, "worker", cfg.Durable)
	assert.Equal(t, 2*time.Minute, cfg.AckWait)
	assert.Equal(t, 2, cfg.MaxDeliver)
	assert.Equal(t, 1, cfg.MaxAckPending)
}

func TestIsExpired(t *testing.T) {
	now := time.Date(2026, 11, 28, 12, 0, 0, 0, time.UTC)
	tests := []struct {
		name string
		ts   time.Time
		want bool
	}{
		{"fresh", now.Add(-10 * time.Second), false},
		{"exactly timeout", now.Add(-models.TaskTimeout), false},
		{"older than timeout", now.Add(-models.TaskTimeout - time.Second), true},
		{"much older", now.Add(-time.Hour), true},
		{"future timestamp", now.Add(time.Second), false},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			assert.Equal(t, tt.want, isExpired(tt.ts, now, models.TaskTimeout))
		})
	}
}
