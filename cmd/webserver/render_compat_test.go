package main

import (
	"bufio"
	"context"
	"encoding/json"
	"encoding/xml"
	"net/http"
	"net/http/httptest"
	"os"
	"strconv"
	"strings"
	"testing"
	"time"

	"github.com/egor3f/rssalchemy/internal/adapters"
	httpApi "github.com/egor3f/rssalchemy/internal/api/http"
	"github.com/egor3f/rssalchemy/internal/config"
	"github.com/egor3f/rssalchemy/internal/models"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
	"golang.org/x/time/rate"
)

type cannedQueue struct {
	result []byte
	tasks  [][]byte
}

func (q *cannedQueue) Enqueue(_ context.Context, _ string, task []byte) ([]byte, error) {
	q.tasks = append(q.tasks, task)
	return q.result, nil
}

type emptyCache struct{}

func (emptyCache) Get(_ string) ([]byte, time.Time, error) {
	return nil, time.Time{}, adapters.ErrKeyNotFound
}
func (emptyCache) Set(_ string, _ []byte) error { return nil }

// readPresets returns specs parts ("<v>:<base64>") of all presets listed in presets/README.md.
func readPresets(t *testing.T) []string {
	t.Helper()
	f, err := os.Open("../../presets/README.md")
	require.NoError(t, err)
	defer f.Close()
	var res []string
	sc := bufio.NewScanner(f)
	for sc.Scan() {
		if line := strings.TrimSpace(sc.Text()); strings.HasPrefix(line, "rssalchemy:") {
			res = append(res, strings.TrimPrefix(line, "rssalchemy:"))
		}
	}
	require.NoError(t, sc.Err())
	return res
}

// unsupportedPresets are presets whose selectors use :has(), which the server-side
// css engine cannot match (it panicked before); they are rejected with 400.
var unsupportedPresets = map[string]bool{
	"https://vombat.su/new/all": true,
}

// TestRenderExistingFeedURLs guards backward compatibility: already issued feed URLs
// (presets, including legacy v0 and specs containing '/' and '+') must still decode and render Atom.
func TestRenderExistingFeedURLs(t *testing.T) {
	result, err := json.Marshal(models.TaskResult{
		Title: "feed",
		Items: []models.FeedItem{{
			Title:   "post",
			Link:    "https://example.com/p/1",
			Created: time.Date(2025, 5, 7, 0, 0, 0, 0, time.UTC),
		}},
	})
	require.NoError(t, err)

	presets := readPresets(t)
	require.GreaterOrEqual(t, len(presets), 4)
	rejected := 0
	defer func() { assert.Equal(t, len(unsupportedPresets), rejected) }()
	for i, specs := range presets {
		t.Run(strconv.Itoa(i), func(t *testing.T) {
			queue := &cannedQueue{result: result}
			h := httpApi.New(queue, emptyCache{}, rate.Inf, 1, false)
			e := newEcho(config.Config{}, h.SetupRoutes)
			req := httptest.NewRequest(http.MethodGet, "/api/v1/render/"+specs, nil)
			rec := httptest.NewRecorder()
			e.ServeHTTP(rec, req)
			if rec.Code == http.StatusBadRequest {
				require.Contains(t, rec.Body.String(), "selector", "only unsupported selectors may be rejected")
				require.Empty(t, queue.tasks)
				rejected++
				return
			}
			require.Equal(t, http.StatusOK, rec.Code, rec.Body.String())
			require.Len(t, queue.tasks, 1)
			var task models.Task
			require.NoError(t, json.Unmarshal(queue.tasks[0], &task))
			assert.Equal(t, models.TaskType(models.TaskTypeExtract), task.TaskType)
			assert.True(t, strings.HasPrefix(task.URL, "https://"), task.URL)
			assert.False(t, unsupportedPresets[task.URL], "preset %s expected to be rejected", task.URL)
			assert.NotEmpty(t, task.SelectorPost)
			assert.NotEmpty(t, task.SelectorTitle)
			assert.NotEmpty(t, task.SelectorLink)
			assert.NotEmpty(t, task.SelectorCreated)
			var feed struct {
				XMLName xml.Name
				Title   string `xml:"title"`
			}
			require.NoError(t, xml.Unmarshal(rec.Body.Bytes(), &feed))
			assert.Equal(t, "feed", feed.XMLName.Local)
			assert.Equal(t, "feed", feed.Title)
		})
	}
}
