package http

import (
	"bytes"
	"compress/flate"
	"context"
	"encoding/base64"
	"encoding/json"
	"encoding/xml"
	"fmt"
	"net/http"
	"net/http/httptest"
	"net/url"
	"strings"
	"testing"
	"time"

	"github.com/egor3f/rssalchemy/internal/api/http/pb"
	"github.com/egor3f/rssalchemy/internal/models"
	"github.com/labstack/echo/v4"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

// stubQueue records enqueued tasks and returns reply, err.
type stubQueue struct {
	calls int
	task  []byte
	reply []byte
	err   error
}

func (q *stubQueue) Enqueue(_ context.Context, _ string, task []byte) ([]byte, error) {
	q.calls++
	q.task = task
	return q.reply, q.err
}

// stubCache returns value, ts, err for every key and ignores Set.
type stubCache struct {
	value []byte
	ts    time.Time
	err   error
}

func (c stubCache) Get(_ string) ([]byte, time.Time, error) { return c.value, c.ts, c.err }
func (c stubCache) Set(_ string, _ []byte) error            { return nil }

func newTestHandler() *Handler {
	return New(&stubQueue{}, stubCache{}, 1, 1, false)
}

func encodeSpecsParam(t *testing.T, version string, data []byte) string {
	t.Helper()
	var buf bytes.Buffer
	w, err := flate.NewWriter(&buf, flate.BestCompression)
	require.NoError(t, err)
	_, err = w.Write(data)
	require.NoError(t, err)
	require.NoError(t, w.Close())
	return version + ":" + base64.StdEncoding.WithPadding(base64.NoPadding).EncodeToString(buf.Bytes())
}

func TestDecodeSpecs_DeflateBomb(t *testing.T) {
	param := encodeSpecsParam(t, "1", make([]byte, 1<<20))
	require.Less(t, len(param), maxSpecsParamLen, "bomb must pass the param length check")

	_, err := newTestHandler().decodeSpecs(param)
	require.Error(t, err)
	assert.Contains(t, err.Error(), "too large")
}

func TestDecodeSpecs_ParamTooLong(t *testing.T) {
	param := "1:" + strings.Repeat("A", maxSpecsParamLen)
	_, err := newTestHandler().decodeSpecs(param)
	require.Error(t, err)
	assert.Contains(t, err.Error(), "too long")
}

func TestDecodeSpecs_Reference(t *testing.T) {
	// reddit.com r/selfhosted preset from presets/README.md; guards the URL format
	const v1 = "1:dcyxCsIwEADQQUFwEHRw6FidhPTUsdAfcHQtFUJzaY8mJlyujZ8vuLu+4W3Po0hMNUDOuWI0hqTqgweGhM6OIQkaOGw0C/UOi6NukwvS2Nk5FUMS5eg9deUfvxSGlsoiGtVrNkrwIyoyLoT5vtftyGhfTQlzQoayq9dCHh878sPpl5DXAz5Xt6v/Ag"
	specs, err := newTestHandler().decodeSpecs(v1)
	require.NoError(t, err)
	assert.Equal(t, "https://www.reddit.com/r/selfhosted/", specs.GetUrl())
	assert.Equal(t, "article", specs.GetSelectorPost())
	assert.Equal(t, "a[slot=full-post-link]", specs.GetSelectorTitle())
	assert.Equal(t, "a[slot=full-post-link]", specs.GetSelectorLink())
	assert.Equal(t, "div.feed-card-text-preview", specs.GetSelectorDescription())
	assert.Equal(t, `a[href^="/user/"]`, specs.GetSelectorAuthor())
	assert.Equal(t, "time", specs.GetSelectorCreated())
	assert.Equal(t, pb.ExtractFrom_InnerText, specs.GetCreatedExtractFrom())
	assert.Equal(t, "", specs.GetCreatedAttributeName())
	assert.Equal(t, "", specs.GetSelectorContent())
	assert.Equal(t, "img#post-image", specs.GetSelectorEnclosure())
	assert.Equal(t, "10m", specs.GetCacheLifetime())

	// legacy json version (youtube preset)
	const v0 = "0:XY/RasMwDEV/pWgvG1QJ26N/pij2TWNqW8FWCqHs30daGN4epXMlHT1oq4kcLWZrc+O462bbhMFrHmcgjG2bmq9xtail0ZkaErxpvazajByFeB92C1yjXzgaMleUgIrahy1aAjl6u8cA5VfZ8RTLjRxJz/nZ7EIBvybkqCey2aK1s/GLlILERTJO0kd9hRjC4ZJhEsTkOIRTW6U8Z18KB+Qpqb+5YgvrzLaveP/6+LNMi6HYPxsUn7Rt9Xg45uuwG3ut4JjlCuakEhDoTF78gkuKMyzmI/yZ6fsH"
	specs, err = newTestHandler().decodeSpecs(v0)
	require.NoError(t, err)
	assert.Equal(t, "https://youtube.com/feed/subscriptions", specs.GetUrl())
	assert.Equal(t, "div.ytd-rich-item-renderer", specs.GetSelectorPost())
	assert.Equal(t, "#video-title", specs.GetSelectorTitle())
	assert.Equal(t, "a#video-title-link", specs.GetSelectorLink())
	assert.Equal(t, "", specs.GetSelectorDescription())
	assert.Equal(t, "div.ytd-channel-name a", specs.GetSelectorAuthor())
	assert.Equal(t, "#metadata-line span.ytd-video-meta-block:nth-of-type(2)", specs.GetSelectorCreated())
	assert.Equal(t, pb.ExtractFrom_InnerText, specs.GetCreatedExtractFrom())
	assert.Equal(t, "", specs.GetCreatedAttributeName())
	assert.Equal(t, "", specs.GetSelectorContent())
	assert.Equal(t, "img.yt-core-image--loaded", specs.GetSelectorEnclosure())
	assert.Equal(t, "1m", specs.GetCacheLifetime())
}

// validSpecsJSON returns v0 specs JSON padded with whitespace to exactly size bytes.
func validSpecsJSON(t *testing.T, size int) []byte {
	t.Helper()
	specs := []byte(`{"url":"https://example.com","selector_post":"div","selector_title":"a","selector_link":"a","selector_created":"time","selector_enclosure":"img","cache_lifetime":"1m"}`)
	require.LessOrEqual(t, len(specs), size)
	return append(specs, bytes.Repeat([]byte(" "), size-len(specs))...)
}

func TestDecodeSpecs_SizeBoundaries(t *testing.T) {
	h := newTestHandler()

	_, err := h.decodeSpecs(encodeSpecsParam(t, "0", validSpecsJSON(t, maxSpecsSize)))
	require.NoError(t, err, "exactly maxSpecsSize decompressed bytes is allowed")

	_, err = h.decodeSpecs(encodeSpecsParam(t, "0", validSpecsJSON(t, maxSpecsSize+1)))
	require.Error(t, err)
	assert.Contains(t, err.Error(), "too large")

	// param length: exactly at the limit passes the length check (and fails later), one more byte does not
	_, err = h.decodeSpecs("1:" + strings.Repeat("A", maxSpecsParamLen-2))
	require.Error(t, err)
	assert.NotContains(t, err.Error(), "too long")

	_, err = h.decodeSpecs("1:" + strings.Repeat("A", maxSpecsParamLen-1))
	require.Error(t, err)
	assert.Contains(t, err.Error(), "too long")
}

func TestDecodeSpecs_RejectsUnsupportedSelectors(t *testing.T) {
	for _, sel := range []string{"a:has(> span)", ":scope > a"} {
		t.Run(sel, func(t *testing.T) {
			specs := fmt.Sprintf(`{"url":"https://example.com","selector_post":"div","selector_title":"a","selector_link":"a","selector_author":%q,"selector_created":"time","selector_enclosure":"img","cache_lifetime":"1m"}`, sel)
			_, err := newTestHandler().decodeSpecs(encodeSpecsParam(t, "0", []byte(specs)))
			assert.Error(t, err)
		})
	}
}

func TestMakeFeed_DropsUnsafeURLs(t *testing.T) {
	task := models.Task{URL: "https://example.com/"}
	result := models.TaskResult{
		Title: "t",
		Icon:  "javascript:alert(2)",
		Items: []models.FeedItem{{
			Title:      "post",
			Link:       "javascript:alert(1)",
			AuthorName: "a",
			AuthorLink: "javascript:alert(3)",
			Enclosure:  "javascript:alert(4)",
			Content:    "<p>c</p>",
			Created:    time.Date(2025, 5, 7, 0, 0, 0, 0, time.UTC),
		}},
	}
	atom, err := makeFeed(task, result)
	require.NoError(t, err)
	assert.NotContains(t, strings.ToLower(atom), "javascript:")
	assert.NotContains(t, atom, "<icon>")
}

func TestMakeFeed_KeepsSafeURLs(t *testing.T) {
	task := models.Task{URL: "https://example.com/"}
	result := models.TaskResult{
		Title: "t",
		Icon:  "https://example.com/favicon.ico",
		Items: []models.FeedItem{{
			Title:      "post",
			Link:       "https://example.com/p/1",
			AuthorName: "a",
			AuthorLink: "https://example.com/u/a",
			Created:    time.Date(2025, 5, 7, 0, 0, 0, 0, time.UTC),
		}},
	}
	atom, err := makeFeed(task, result)
	require.NoError(t, err)
	assert.Contains(t, atom, `href="https://example.com/p/1"`)
	assert.Contains(t, atom, "<uri>https://example.com/u/a</uri>")
	assert.Contains(t, atom, "<icon>https://example.com/favicon.ico</icon>")
}

func TestMakeFeed_EscapesDescriptionKeepsEnclosureImg(t *testing.T) {
	task := models.Task{URL: "https://example.com/"}
	result := models.TaskResult{
		Title: "t",
		Items: []models.FeedItem{{
			Title:       "post",
			Link:        "https://example.com/p/1",
			Description: "<b>x</b>",
			Enclosure:   "/img/a.png",
			Created:     time.Date(2025, 5, 7, 0, 0, 0, 0, time.UTC),
		}},
	}
	atom, err := makeFeed(task, result)
	require.NoError(t, err)

	var parsed struct {
		Entries []struct {
			Summary string `xml:"summary"`
		} `xml:"entry"`
	}
	require.NoError(t, xml.Unmarshal([]byte(atom), &parsed))
	require.Len(t, parsed.Entries, 1)
	// summary is html: after xml decoding the reader sees a real img tag and escaped description
	assert.Equal(t, `<img src="https://example.com/img/a.png" alt="" />&lt;b&gt;x&lt;/b&gt;`, parsed.Entries[0].Summary)
}

func TestMakeFeed_AuthorLinkAlignedWithItem(t *testing.T) {
	task := models.Task{URL: "https://example.com/"}
	created := time.Date(2025, 5, 7, 0, 0, 0, 0, time.UTC)
	result := models.TaskResult{
		Title: "t",
		Items: []models.FeedItem{
			// unparseable link: the item is skipped, its author link must not shift to the next entry
			{Title: "bad", Link: "http://[::1", AuthorName: "a0", AuthorLink: "https://example.com/u/a0", Created: created},
			{Title: "good", Link: "https://example.com/p/1", AuthorName: "a1", AuthorLink: "https://example.com/u/a1", Created: created},
		},
	}
	atom, err := makeFeed(task, result)
	require.NoError(t, err)
	var parsed struct {
		Entries []struct {
			Title  string `xml:"title"`
			Author struct {
				Uri string `xml:"uri"`
			} `xml:"author"`
		} `xml:"entry"`
	}
	require.NoError(t, xml.Unmarshal([]byte(atom), &parsed))
	require.Len(t, parsed.Entries, 1)
	assert.Equal(t, "good", parsed.Entries[0].Title)
	assert.Equal(t, "https://example.com/u/a1", parsed.Entries[0].Author.Uri)
}

func TestSafeHTTPURL(t *testing.T) {
	assert.Equal(t, "https://example.com/a", safeHTTPURL("https://example.com/a"))
	assert.Equal(t, "HTTP://example.com", safeHTTPURL("HTTP://example.com"))
	assert.Equal(t, "", safeHTTPURL("javascript:alert(1)"))
	assert.Equal(t, "", safeHTTPURL("data:text/html,x"))
	assert.Equal(t, "", safeHTTPURL("/relative"))
	assert.Equal(t, "", safeHTTPURL(""))
	assert.Equal(t, "", safeHTTPURL("http://:80/"))
}

func TestRateLimitKey(t *testing.T) {
	tests := []struct {
		name string
		ip   string
		want string
	}{
		{"ipv4", "192.0.2.10", "192.0.2.10"},
		{"ipv4-mapped ipv6", "::ffff:192.0.2.10", "192.0.2.10"},
		{"ipv6 /64", "2001:db8::1", "2001:db8::/64"},
		{"unparseable", "not-an-ip", "not-an-ip"},
		{"empty", "", ""},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			assert.Equal(t, tt.want, rateLimitKey(tt.ip))
		})
	}
	assert.Equal(t, rateLimitKey("2001:db8::1"), rateLimitKey("2001:db8::2"))
	assert.NotEqual(t, rateLimitKey("2001:db8:0:1::1"), rateLimitKey("2001:db8:0:2::1"))
}

func TestCheckRateLimit_BoundedStorage(t *testing.T) {
	h := newTestHandler()
	e := echo.New()
	for i := 0; i < 20000; i++ {
		req := httptest.NewRequest(http.MethodGet, "/", nil)
		req.RemoteAddr = fmt.Sprintf("10.%d.%d.%d:1234", (i>>16)&0xff, (i>>8)&0xff, i&0xff)
		c := e.NewContext(req, httptest.NewRecorder())
		h.checkRateLimit(c)
	}
	assert.LessOrEqual(t, h.limits.Len(), rateLimitCapacity)
}

func TestCheckRateLimit_PerIPv6Prefix(t *testing.T) {
	h := newTestHandler() // rate 1, burst 1
	e := echo.New()
	call := func(remote string) bool {
		req := httptest.NewRequest(http.MethodGet, "/", nil)
		req.RemoteAddr = remote
		return h.checkRateLimit(e.NewContext(req, httptest.NewRecorder()))
	}
	assert.True(t, call("[2001:db8::1]:1234"))
	assert.False(t, call("[2001:db8::2]:1234"), "same /64 shares the limiter")
	assert.True(t, call("[2001:db8:0:1::1]:1234"), "other /64 has its own limiter")
}

func TestHandlePageScreenshot_RejectsBadURL(t *testing.T) {
	for _, u := range []string{"file:///etc/passwd", "gopher://example.com:70/1", "https://", "https:///etc/passwd", ""} {
		t.Run(u, func(t *testing.T) {
			wq := &stubQueue{}
			h := New(wq, stubCache{}, 1, 1, false)
			e := echo.New()
			h.SetupRoutes(e.Group("/api/v1"))
			req := httptest.NewRequest(http.MethodGet, "/api/v1/screenshot?url="+url.QueryEscape(u), nil)
			rec := httptest.NewRecorder()
			e.ServeHTTP(rec, req)
			assert.Equal(t, http.StatusBadRequest, rec.Code)
			assert.Equal(t, 0, wq.calls)
		})
	}
}

func TestHandlePageScreenshot_AcceptsHTTPS(t *testing.T) {
	reply, err := json.Marshal(models.ScreenshotTaskResult{Image: []byte("png")})
	require.NoError(t, err)
	wq := &stubQueue{reply: reply}
	h := New(wq, stubCache{}, 1, 1, false)
	e := echo.New()
	h.SetupRoutes(e.Group("/api/v1"))
	req := httptest.NewRequest(http.MethodGet, "/api/v1/screenshot?url="+url.QueryEscape("https://example.com"), nil)
	rec := httptest.NewRecorder()
	e.ServeHTTP(rec, req)
	assert.Equal(t, http.StatusOK, rec.Code)
	assert.Equal(t, "png", rec.Body.String())
	require.Equal(t, 1, wq.calls)
	var task models.Task
	require.NoError(t, json.Unmarshal(wq.task, &task))
	assert.Equal(t, models.TaskType(models.TaskTypePageScreenshot), task.TaskType)
	assert.Equal(t, "https://example.com", task.URL)
}

func TestHandleRender_RejectsNonHTTPURL(t *testing.T) {
	specs := `{"url":"file:///etc/passwd","selector_post":"div","selector_title":"a","selector_link":"a","selector_created":"time","selector_enclosure":"img","cache_lifetime":"1m"}`
	param := encodeSpecsParam(t, "0", []byte(specs))
	_, err := newTestHandler().decodeSpecs(param)
	require.NoError(t, err, "go-playground url validator accepts file://, handler must reject it")

	wq := &stubQueue{}
	h := New(wq, stubCache{}, 1, 1, false)
	e := echo.New()
	h.SetupRoutes(e.Group("/api/v1"))
	req := httptest.NewRequest(http.MethodGet, "/api/v1/render/"+param, nil)
	rec := httptest.NewRecorder()
	e.ServeHTTP(rec, req)
	assert.Equal(t, http.StatusBadRequest, rec.Code)
	assert.Equal(t, 0, wq.calls)
}
