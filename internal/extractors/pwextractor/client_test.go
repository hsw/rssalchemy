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

func TestNewFlareClient_DefaultMaxBodySize(t *testing.T) {
	c, err := newFlareClient("http://flaresolverr:8191/", 1000, 0)
	require.NoError(t, err)
	assert.EqualValues(t, defaultMaxPageSize, c.maxBodySize)
	assert.Equal(t, "http://flaresolverr:8191", c.baseURL)
}
