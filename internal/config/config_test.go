package config

import (
	"fmt"
	"os"
	"reflect"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

// clearEnv unsets every variable Config reads, so tests do not depend on the host env.
func clearEnv(t *testing.T) {
	t.Helper()
	typ := reflect.TypeOf(Config{})
	for i := range typ.NumField() {
		if name := typ.Field(i).Tag.Get("env"); name != "" {
			t.Setenv(name, "") // restores the original value after the test
			require.NoError(t, os.Unsetenv(name))
		}
	}
}

func TestReadDefaults(t *testing.T) {
	clearEnv(t)
	cfg, err := Read()
	require.NoError(t, err)
	assert.EqualValues(t, 33554432, cfg.MaxPageSize)
	assert.Equal(t, 200, cfg.MaxPosts)
	assert.Equal(t, "nats://localhost:4222", cfg.NatsUrl)
	assert.Equal(t, "", cfg.RedisPassword)
}

func TestConfigStringMasksSecrets(t *testing.T) {
	clearEnv(t)
	t.Setenv("PROXY", "http://u:secret1@h:3128")
	t.Setenv("NATS_URL", "nats://u:secret2@nats:4222")
	t.Setenv("REDIS_PASSWORD", "secret3")
	t.Setenv("REDIS_URL", "redis://u:secret4@redis:6379")
	t.Setenv("FLARESOLVERR_URL", "http://u:secret5@flaresolverr:8191")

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
		for _, secret := range []string{"secret1", "secret2", "secret3", "secret4", "secret5"} {
			assert.NotContains(t, out, secret, name)
		}
		assert.Contains(t, out, "nats:4222", name)
		assert.Contains(t, out, "h:3128", name)
		assert.Contains(t, out, "redis://xxxxx@redis:6379", name)
		assert.Contains(t, out, "http://xxxxx@flaresolverr:8191", name)
		assert.Contains(t, out, "RedisPassword:***", name)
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
	out := Config{}.String()
	assert.Contains(t, out, "RedisPassword: Debug:", "empty password stays empty")
	assert.NotContains(t, out, "***")
}
