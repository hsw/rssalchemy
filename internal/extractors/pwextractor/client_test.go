package pwextractor

import (
	"context"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

func TestFlareClient_ResponseSizeLimit(t *testing.T) {
	const limit = 1024
	okBody := `{"status":"ok","solution":{"url":"https://example.com/","response":"<html></html>"}}`
	bigBody := `{"status":"ok","solution":{"response":"` + strings.Repeat("a", 4*limit) + `"}}`

	tests := []struct {
		name    string
		body    string
		wantErr string
	}{
		{name: "within limit", body: okBody},
		{name: "over limit", body: bigBody, wantErr: "exceeds"},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
				_, _ = w.Write([]byte(tt.body))
			}))
			defer srv.Close()

			c, err := newFlareClient(srv.URL, 1000, limit)
			require.NoError(t, err)
			resp, err := c.do(context.Background(), flareRequest{Cmd: "request.get"})
			if tt.wantErr != "" {
				require.Error(t, err)
				assert.Contains(t, err.Error(), tt.wantErr)
				return
			}
			require.NoError(t, err)
			require.NotNil(t, resp.Solution)
			assert.Equal(t, "<html></html>", resp.Solution.Response)
		})
	}
}

func TestFlareClient_ExactSizeBoundary(t *testing.T) {
	body := `{"status":"ok","solution":{"response":"x"}}`
	for _, tt := range []struct {
		name  string
		limit int64
		ok    bool
	}{
		{"exactly at limit", int64(len(body)), true},
		{"one byte over limit", int64(len(body)) - 1, false},
	} {
		t.Run(tt.name, func(t *testing.T) {
			srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
				_, _ = w.Write([]byte(body))
			}))
			defer srv.Close()
			c, err := newFlareClient(srv.URL, 1000, tt.limit)
			require.NoError(t, err)
			_, err = c.do(context.Background(), flareRequest{Cmd: "request.get"})
			if tt.ok {
				assert.NoError(t, err)
			} else {
				require.Error(t, err)
				assert.Contains(t, err.Error(), "exceeds")
			}
		})
	}
}

func TestFlareClient_StatusNotOK(t *testing.T) {
	for _, tt := range []struct{ body, want string }{
		{`{"status":"error","message":"Challenge not solved"}`, "Challenge not solved"},
		{`{"status":"warning"}`, "status warning"},
	} {
		srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			_, _ = w.Write([]byte(tt.body))
		}))
		c, err := newFlareClient(srv.URL, 1000, 1024)
		require.NoError(t, err)
		_, err = c.do(context.Background(), flareRequest{Cmd: "request.get"})
		require.Error(t, err)
		assert.Contains(t, err.Error(), tt.want)
		srv.Close()
	}
}
