package config

import (
	"fmt"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

func TestConfigStringMasksSecrets(t *testing.T) {
	t.Setenv("PROXY", "http://u:secret1@h:3128")
	t.Setenv("NATS_URL", "nats://u:secret2@nats:4222")
	t.Setenv("REDIS_PASSWORD", "secret3")

	cfg, err := Read()
	require.NoError(t, err)
	assert.Equal(t, "secret3", cfg.RedisPassword)
	assert.Equal(t, "nats://u:secret2@nats:4222", cfg.NatsUrl, "original config must stay intact")

	outputs := map[string]string{
		"String":  cfg.String(),
		"%+v":     fmt.Sprintf("%+v", cfg),
		"%v":      fmt.Sprintf("%v", cfg),
		"pointer": fmt.Sprintf("%+v", &cfg),
	}
	for name, out := range outputs {
		for _, secret := range []string{"secret1", "secret2", "secret3"} {
			assert.NotContains(t, out, secret, name)
		}
		assert.Contains(t, out, "nats:4222", name)
		assert.Contains(t, out, "h:3128", name)
	}
}

func TestMaskURL(t *testing.T) {
	tests := []struct {
		in, want string
	}{
		{"", ""},
		{"localhost:6379", "localhost:6379"},
		{"nats://nats:4222", "nats://nats:4222"},
		{"nats://u:p@nats:4222", "nats://xxxxx@nats:4222"},
		{"socks://user@h:1080", "socks://xxxxx@h:1080"},
		{"http://u:p@h:3128/%zz", "***"},
	}
	for _, tt := range tests {
		t.Run(tt.in, func(t *testing.T) {
			assert.Equal(t, tt.want, maskURL(tt.in))
		})
	}
}

func TestConfigStringEmptyRedisPassword(t *testing.T) {
	assert.Contains(t, Config{}.String(), "RedisPassword: ")
}
