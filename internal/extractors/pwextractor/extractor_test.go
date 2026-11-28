package pwextractor

import (
	"encoding/base64"
	"encoding/json"
	"fmt"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync/atomic"
	"testing"

	"github.com/egor3f/rssalchemy/internal/limiter/dummy"
	"github.com/egor3f/rssalchemy/internal/models"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

// fakeFlare serves a fixed FlareSolverr solution and counts requests.
func fakeFlare(t *testing.T, solution flareSolution) (*httptest.Server, *atomic.Int32) {
	t.Helper()
	var calls atomic.Int32
	body, err := json.Marshal(flareResponse{Status: "ok", Solution: &solution})
	require.NoError(t, err)
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		calls.Add(1)
		_, _ = w.Write(body)
	}))
	t.Cleanup(srv.Close)
	return srv, &calls
}

func newTestExtractor(t *testing.T, flareURL string, cfg Config) *PwExtractor {
	t.Helper()
	cfg.FlareSolverrURL = flareURL
	cfg.DateParser = fixedDateParser{}
	cfg.Limiter = &dummy.Limiter{}
	e, err := New(cfg)
	require.NoError(t, err)
	return e
}

// task URLs are IP literals: no DNS lookups in tests
const publicTaskURL = "https://1.1.1.1/"

func postsPage(n int, content string) string {
	var b strings.Builder
	b.WriteString("<html><body>")
	for i := range n {
		fmt.Fprintf(&b, `<div class="post"><span class="title">t%d</span><a href="/p/%d">l</a>`+
			`<span class="date">d</span><div class="content"><p>%s</p></div></div>`, i, i, content)
	}
	b.WriteString("</body></html>")
	return b.String()
}

func TestNew_Defaults(t *testing.T) {
	e := newTestExtractor(t, "http://flaresolverr:8191/", Config{})
	assert.Equal(t, defaultMaxPosts, e.maxPosts)
	assert.EqualValues(t, defaultMaxPageSize, e.client.maxBodySize)
	assert.Equal(t, defaultMaxTimeoutMs, e.maxTimeoutMs)
	assert.Equal(t, "http://flaresolverr:8191", e.client.baseURL)

	e = newTestExtractor(t, "http://flaresolverr:8191", Config{MaxPosts: 7, MaxPageSize: 1234})
	assert.Equal(t, 7, e.maxPosts)
	assert.EqualValues(t, 1234, e.client.maxBodySize)
}

func TestExtract_LimitsPosts(t *testing.T) {
	srv, calls := fakeFlare(t, flareSolution{Url: publicTaskURL, Response: postsPage(20, "c")})
	e := newTestExtractor(t, srv.URL, Config{MaxPosts: 5})

	task := testTask()
	task.URL = publicTaskURL
	res, err := e.Extract(task)
	require.NoError(t, err)
	assert.EqualValues(t, 1, calls.Load())
	require.Len(t, res.Items, 5)
	assert.Equal(t, "https://1.1.1.1/p/0", res.Items[0].Link)
}

func TestExtract_FitsResultSize(t *testing.T) {
	// 80 posts with 64 KB of content each exceed maxResultSize
	page := postsPage(80, strings.Repeat("x", maxContentLen))
	srv, _ := fakeFlare(t, flareSolution{Url: publicTaskURL, Response: page})
	e := newTestExtractor(t, srv.URL, Config{MaxPageSize: 64 << 20})

	task := testTask()
	task.URL = publicTaskURL
	res, err := e.Extract(task)
	require.NoError(t, err)
	data, err := json.Marshal(res)
	require.NoError(t, err)
	assert.LessOrEqual(t, len(data), maxResultSize)
	assert.Less(t, len(res.Items), 80)
	assert.Greater(t, len(res.Items), 0)
}

func TestFetchSolution_BlocksDeniedAddresses(t *testing.T) {
	t.Run("task url with single-label host fails before flaresolverr", func(t *testing.T) {
		srv, calls := fakeFlare(t, flareSolution{Url: publicTaskURL})
		e := newTestExtractor(t, srv.URL, Config{})
		task := testTask()
		task.URL = "http://redis/"
		_, err := e.Extract(task)
		require.Error(t, err)
		assert.EqualValues(t, 0, calls.Load())
	})

	t.Run("denied task url fails before flaresolverr", func(t *testing.T) {
		srv, calls := fakeFlare(t, flareSolution{Url: publicTaskURL})
		e := newTestExtractor(t, srv.URL, Config{})
		task := testTask()
		task.URL = "http://100.64.0.1/"
		_, err := e.Extract(task)
		require.Error(t, err)
		assert.Contains(t, err.Error(), "blocked host")
		assert.EqualValues(t, 0, calls.Load())
	})

	for _, redirect := range []string{"http://127.0.0.1/", "http://[64:ff9b::7f00:1]/", "http://[::ffff:10.0.0.1]/"} {
		t.Run("redirect to "+redirect, func(t *testing.T) {
			srv, calls := fakeFlare(t, flareSolution{Url: redirect, Response: postsPage(1, "c")})
			e := newTestExtractor(t, srv.URL, Config{})
			task := testTask()
			task.URL = publicTaskURL
			_, err := e.Extract(task)
			require.Error(t, err)
			assert.Contains(t, err.Error(), "blocked host")
			assert.EqualValues(t, 1, calls.Load())
		})
	}
}

func TestScreenshot(t *testing.T) {
	t.Run("ok", func(t *testing.T) {
		srv, _ := fakeFlare(t, flareSolution{Url: publicTaskURL, Screenshot: base64.StdEncoding.EncodeToString([]byte("png"))})
		e := newTestExtractor(t, srv.URL, Config{})
		res, err := e.Screenshot(models.Task{TaskType: models.TaskTypePageScreenshot, URL: publicTaskURL})
		require.NoError(t, err)
		assert.Equal(t, []byte("png"), res.Image)
	})

	t.Run("too large", func(t *testing.T) {
		big := base64.StdEncoding.EncodeToString(make([]byte, maxResultSize))
		srv, _ := fakeFlare(t, flareSolution{Url: publicTaskURL, Screenshot: big})
		e := newTestExtractor(t, srv.URL, Config{MaxPageSize: 64 << 20})
		_, err := e.Screenshot(models.Task{TaskType: models.TaskTypePageScreenshot, URL: publicTaskURL})
		require.Error(t, err)
		assert.Contains(t, err.Error(), "exceeds")
	})
}
