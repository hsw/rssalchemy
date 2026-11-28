package http

import (
	"bytes"
	"compress/flate"
	"context"
	"encoding/base64"
	"encoding/xml"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"

	"github.com/egor3f/rssalchemy/internal/api/http/pb"
	"github.com/egor3f/rssalchemy/internal/models"
	"github.com/labstack/echo/v4"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

type fakeWorkQueue struct{}

func (fakeWorkQueue) Enqueue(_ context.Context, _ string, _ []byte) ([]byte, error) {
	return nil, nil
}

type fakeCache struct{}

func (fakeCache) Get(_ string) ([]byte, time.Time, error) { return nil, time.Time{}, nil }
func (fakeCache) Set(_ string, _ []byte) error            { return nil }

func newTestHandler() *Handler {
	return New(fakeWorkQueue{}, fakeCache{}, 1, 1, false)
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
	assert.Equal(t, "1m", specs.GetCacheLifetime())
}

func TestExtractHeadersDropsCookie(t *testing.T) {
	req := httptest.NewRequest(http.MethodGet, "/", nil)
	req.Header.Set("Cookie", "session=secret")
	req.Header.Set("Accept-Language", "ru-RU,ru;q=0.9")
	c := echo.New().NewContext(req, httptest.NewRecorder())

	assert.Equal(t, map[string]string{"Accept-Language": "ru-RU,ru;q=0.9"}, extractHeaders(c))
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

func TestSafeHTTPURL(t *testing.T) {
	assert.Equal(t, "https://example.com/a", safeHTTPURL("https://example.com/a"))
	assert.Equal(t, "HTTP://example.com", safeHTTPURL("HTTP://example.com"))
	assert.Equal(t, "", safeHTTPURL("javascript:alert(1)"))
	assert.Equal(t, "", safeHTTPURL("data:text/html,x"))
	assert.Equal(t, "", safeHTTPURL("/relative"))
	assert.Equal(t, "", safeHTTPURL(""))
}
