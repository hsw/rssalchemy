package main

import (
	"net/http"
	"net/http/httptest"
	"testing"

	"github.com/egor3f/rssalchemy/internal/config"
	"github.com/stretchr/testify/assert"
)

func TestNewIPExtractorRealIPHeader(t *testing.T) {
	for _, header := range []string{"X-Real-IP", "X-Client-IP"} {
		t.Run(header, func(t *testing.T) {
			extract := newIPExtractor(config.Config{RealIpHeader: header})
			tests := []struct {
				name   string
				remote string
				value  string
				want   string
			}{
				{"untrusted remote ignores header", "203.0.113.5:1234", "198.51.100.7", "203.0.113.5"},
				{"docker gateway is trusted", "172.18.0.1:1234", "198.51.100.7", "198.51.100.7"},
				{"loopback is trusted", "127.0.0.1:1234", "2001:db8::1", "2001:db8::1"},
				{"cloudflare range is trusted", "173.245.48.1:1234", "198.51.100.7", "198.51.100.7"},
				{"garbage in header rejected", "172.18.0.1:1234", "<script>", "172.18.0.1"},
				{"no header falls back to remote", "172.18.0.1:1234", "", "172.18.0.1"},
			}
			for _, tt := range tests {
				t.Run(tt.name, func(t *testing.T) {
					req := httptest.NewRequest(http.MethodGet, "/", nil)
					req.RemoteAddr = tt.remote
					if tt.value != "" {
						req.Header.Set(header, tt.value)
					}
					assert.Equal(t, tt.want, extract(req))
				})
			}
		})
	}
}

func TestNewIPExtractorCustomHeaderIgnoresXRealIP(t *testing.T) {
	extract := newIPExtractor(config.Config{RealIpHeader: "X-Client-IP"})
	req := httptest.NewRequest(http.MethodGet, "/", nil)
	req.RemoteAddr = "172.18.0.1:1234"
	req.Header.Set("X-Real-IP", "198.51.100.7")
	assert.Equal(t, "172.18.0.1", extract(req))
}

func TestNewIPExtractorTrustedRangesFromConfig(t *testing.T) {
	extract := newIPExtractor(config.Config{RealIpHeader: "X-Real-IP", TrustedIpRanges: []string{"203.0.113.0/24"}})
	req := httptest.NewRequest(http.MethodGet, "/", nil)
	req.RemoteAddr = "203.0.113.5:1234"
	req.Header.Set("X-Real-IP", "198.51.100.7")
	assert.Equal(t, "198.51.100.7", extract(req))
}

func TestNewIPExtractorXFF(t *testing.T) {
	extract := newIPExtractor(config.Config{})
	req := httptest.NewRequest(http.MethodGet, "/", nil)
	req.RemoteAddr = "203.0.113.5:1234"
	req.Header.Set("X-Forwarded-For", "198.51.100.7")
	assert.Equal(t, "203.0.113.5", extract(req))

	req.RemoteAddr = "172.18.0.1:1234"
	assert.Equal(t, "198.51.100.7", extract(req))
}
