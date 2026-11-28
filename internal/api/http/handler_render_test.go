package http

import (
	"context"
	"encoding/json"
	"errors"
	"net/http"
	"net/http/httptest"
	"testing"
	"time"

	"github.com/egor3f/rssalchemy/internal/adapters"
	"github.com/egor3f/rssalchemy/internal/models"
	"github.com/labstack/echo/v4"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
	"golang.org/x/time/rate"
)

func feedResult(t *testing.T, title string) []byte {
	t.Helper()
	b, err := json.Marshal(models.TaskResult{
		Title: title,
		Items: []models.FeedItem{{
			Title:   "post",
			Link:    "https://example.com/p/1",
			Created: time.Date(2025, 5, 7, 0, 0, 0, 0, time.UTC),
		}},
	})
	require.NoError(t, err)
	return b
}

func TestHandleRender(t *testing.T) {
	const specs = `{"url":"https://example.com","selector_post":"div","selector_title":"a","selector_link":"a","selector_created":"time","selector_enclosure":"img","cache_lifetime":"10m"}`
	param := encodeSpecsParam(t, "0", []byte(specs))
	notFound := stubCache{err: adapters.ErrKeyNotFound}

	tests := []struct {
		name      string
		param     string
		cache     stubCache
		queue     *stubQueue
		rateLimit rate.Limit
		burst     int
		wantCode  int
		wantCalls int
		wantBody  string
	}{
		{
			name: "fresh cache hit skips queue", param: param,
			cache: stubCache{value: feedResult(t, "cached"), ts: time.Now()}, queue: &stubQueue{},
			rateLimit: 0, burst: 0, wantCode: 200, wantCalls: 0, wantBody: "cached",
		},
		{
			name: "stale cache enqueues", param: param,
			cache:     stubCache{value: feedResult(t, "cached"), ts: time.Now().Add(-time.Hour)},
			queue:     &stubQueue{reply: feedResult(t, "fresh")},
			rateLimit: rate.Inf, burst: 1, wantCode: 200, wantCalls: 1, wantBody: "fresh",
		},
		{
			name: "cache miss enqueues", param: param, cache: notFound,
			queue:     &stubQueue{reply: feedResult(t, "fresh")},
			rateLimit: rate.Inf, burst: 1, wantCode: 200, wantCalls: 1, wantBody: "fresh",
		},
		{
			name: "rate limited", param: param, cache: notFound, queue: &stubQueue{},
			rateLimit: 0, burst: 0, wantCode: http.StatusTooManyRequests, wantCalls: 0,
		},
		{
			name: "worker error is 502", param: param, cache: notFound,
			queue:     &stubQueue{err: &adapters.TaskError{Message: "no posts on page"}},
			rateLimit: rate.Inf, burst: 1, wantCode: http.StatusBadGateway, wantCalls: 1, wantBody: "no posts on page",
		},
		{
			name: "timeout is 504", param: param, cache: notFound,
			queue:     &stubQueue{err: context.DeadlineExceeded},
			rateLimit: rate.Inf, burst: 1, wantCode: http.StatusGatewayTimeout, wantCalls: 1,
		},
		{
			name: "other enqueue error is 500", param: param, cache: notFound,
			queue:     &stubQueue{err: errors.New("nats down")},
			rateLimit: rate.Inf, burst: 1, wantCode: http.StatusInternalServerError, wantCalls: 1,
		},
		{
			name: "cache error is 500", param: param, cache: stubCache{err: errors.New("kv down")},
			queue: &stubQueue{}, rateLimit: rate.Inf, burst: 1, wantCode: http.StatusInternalServerError, wantCalls: 0,
		},
		{
			name:  "invalid extract from",
			param: encodeSpecsParam(t, "0", []byte(`{"url":"https://example.com","selector_post":"div","selector_title":"a","selector_link":"a","selector_created":"time","created_extract_from":5,"selector_enclosure":"img","cache_lifetime":"10m"}`)),
			cache: notFound, queue: &stubQueue{}, rateLimit: rate.Inf, burst: 1, wantCode: http.StatusBadRequest, wantCalls: 0,
		},
		{
			name:  "invalid cache lifetime",
			param: encodeSpecsParam(t, "0", []byte(`{"url":"https://example.com","selector_post":"div","selector_title":"a","selector_link":"a","selector_created":"time","selector_enclosure":"img","cache_lifetime":"soon"}`)),
			cache: notFound, queue: &stubQueue{}, rateLimit: rate.Inf, burst: 1, wantCode: http.StatusBadRequest, wantCalls: 0,
		},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			h := New(tt.queue, tt.cache, tt.rateLimit, tt.burst, false)
			e := echo.New()
			h.SetupRoutes(e.Group("/api/v1"))
			req := httptest.NewRequest(http.MethodGet, "/api/v1/render/"+tt.param, nil)
			rec := httptest.NewRecorder()
			e.ServeHTTP(rec, req)
			assert.Equal(t, tt.wantCode, rec.Code, rec.Body.String())
			assert.Equal(t, tt.wantCalls, tt.queue.calls)
			if tt.wantBody != "" {
				assert.Contains(t, rec.Body.String(), tt.wantBody)
			}
		})
	}
}
