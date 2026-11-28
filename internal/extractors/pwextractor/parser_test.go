package pwextractor

import (
	"encoding/json"
	"fmt"
	"strings"
	"testing"
	"time"
	"unicode/utf8"

	"github.com/egor3f/rssalchemy/internal/models"
	"github.com/ericchiang/css"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
	"golang.org/x/net/html"
)

type fixedDateParser struct{}

func (fixedDateParser) ParseDate(string) (time.Time, error) {
	return time.Date(2025, 5, 7, 0, 0, 0, 0, time.UTC), nil
}

func testTask() models.Task {
	return models.Task{
		TaskType:            models.TaskTypeExtract,
		URL:                 "https://example.com/",
		SelectorPost:        ".post",
		SelectorTitle:       ".title",
		SelectorLink:        "a",
		SelectorDescription: ".desc",
		SelectorAuthor:      ".author",
		SelectorCreated:     ".date",
		SelectorContent:     ".content",
	}
}

func TestParse_LimitsPostsAndFields(t *testing.T) {
	longTitle := strings.Repeat("т", 2000) // 2 bytes per rune
	longDesc := strings.Repeat("d", 50_000)
	longContent := strings.Repeat("<b>c</b> ", 20_000)

	var b strings.Builder
	b.WriteString("<html><head><title>" + longTitle + "</title></head><body>")
	for i := range 1000 {
		title, desc, author, content := fmt.Sprintf("t%d", i), "d", "a", "c"
		if i < 3 { // long fields only in a few posts to keep the fixture small
			title, desc, author, content = longTitle, longDesc, longTitle, longContent
		}
		fmt.Fprintf(&b, `<div class="post"><span class="title">%s</span><a href="/p/%d">link</a>`+
			`<span class="desc">%s</span><span class="author">%s</span><span class="date">today</span>`+
			`<div class="content"><p>%s</p></div></div>`, title, i, desc, author, content)
	}
	b.WriteString("</body></html>")

	p := htmlParser{
		task:       testTask(),
		dateParser: fixedDateParser{},
		baseURL:    parseURL("https://example.com/"),
		maxPosts:   50,
	}
	res, err := p.parse(b.String())
	require.NoError(t, err)

	assert.Len(t, res.Items, 50)
	assert.LessOrEqual(t, len(res.Title), maxTitleLen)
	assert.True(t, utf8.ValidString(res.Title))
	for _, item := range res.Items {
		assert.LessOrEqual(t, len(item.Title), maxTitleLen)
		assert.True(t, utf8.ValidString(item.Title))
		assert.LessOrEqual(t, len(item.AuthorName), maxTitleLen)
		assert.LessOrEqual(t, len(item.Description), maxDescriptionLen)
		assert.LessOrEqual(t, len(item.Content), maxContentLen)
		assert.NotEmpty(t, item.Content)
	}
	assert.Len(t, res.Items[0].Title, maxTitleLen)
	assert.Len(t, res.Items[0].Description, maxDescriptionLen)
	assert.Greater(t, len(res.Items[0].Content), maxContentLen-16)
	assert.Equal(t, "https://example.com/p/0", res.Items[0].Link)
	assert.Equal(t, "https://example.com/p/49", res.Items[49].Link)
}

func TestParse_ScopeAndUnsupportedSelectors(t *testing.T) {
	page := `<html><body><div class="post" data-ts="today"><a class="author" href="/u"><span>bob</span></a>` +
		`<span class="title">t</span><a href="/p/1">l</a></div></body></html>`
	task := testTask()
	task.SelectorCreated = ":scope"
	task.CreatedExtractFrom = models.ExtractFrom_Attribute
	task.CreatedAttributeName = "data-ts"
	task.SelectorAuthor = "a:has(> span)"
	p := htmlParser{task: task, dateParser: fixedDateParser{}, baseURL: parseURL("https://example.com/"), maxPosts: 10}
	res, err := p.parse(page)
	require.NoError(t, err, ":scope selects the post itself")
	require.Len(t, res.Items, 1)
	assert.Empty(t, res.Items[0].AuthorName, "unsupported selector yields no value instead of a panic")

	task.SelectorPost = "div:has(span)"
	p.task = task
	_, err = p.parse(page)
	require.Error(t, err)
	assert.Contains(t, err.Error(), "unsupported selector")
}

func TestSelectNodes_RejectsEscapedUnsupported(t *testing.T) {
	doc, err := html.Parse(strings.NewReader("<div><span></span></div>"))
	require.NoError(t, err)
	for _, sel := range []string{`div:\has(span)`, `div:sc\ope`} {
		assert.NotPanics(t, func() {
			_, err := selectNodes(doc, sel)
			assert.Error(t, err, sel)
		})
	}
}

func TestSafeSelect_RecoversPanic(t *testing.T) {
	doc, err := html.Parse(strings.NewReader("<div><span></span></div>"))
	require.NoError(t, err)
	// the escape hides :has from a textual check, the engine still panics while matching
	sel, err := css.Parse(`div:\has(span)`)
	require.NoError(t, err)
	assert.NotPanics(t, func() {
		_, err := safeSelect(sel, doc)
		assert.Error(t, err)
	})
}

func TestTruncateText(t *testing.T) {
	assert.Equal(t, "abc", truncateText("abc", 10))
	assert.Equal(t, "ab", truncateText("abc", 2))
	// "т" is 2 bytes: cutting at 3 bytes must not split the second rune
	assert.Equal(t, "т", truncateText("тт", 3))
	assert.Equal(t, "", truncateText("т", 1))
}

func TestTruncateHTML(t *testing.T) {
	tests := []struct {
		name string
		in   string
		max  int
		want string
	}{
		{"fits", "<p>abc</p>", 100, "<p>abc</p>"},
		{"partial tag dropped", "<p>ab</p><b>c</b>", 11, "<p>ab</p>"},
		{"partial img dropped", `<p>abc</p><img src="https://x/y.png">`, 20, "<p>abc</p>"},
		{"open p closed", "<p>abcdefghij</p>", 12, "<p>abcde</p>"},
		{"partial entity dropped", "<p>abcd</p><p>a &amp; b</p>", 23, "<p>abcd</p><p>a </p>"},
		{"complete entity kept", "<p>abcd</p><p>a &amp; b</p>", 25, "<p>abcd</p><p>a &amp;</p>"},
		{"nested tags closed", "<p><b><i>abcdefghijklmnopqrstuvwxyz</i></b></p>", 30, "<p><b><i>abcdefghi</i></b></p>"},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			got := truncateHTML(tt.in, tt.max)
			assert.Equal(t, tt.want, got)
			assert.LessOrEqual(t, len(got), tt.max)
		})
	}
}

func TestFitResultSize(t *testing.T) {
	const limit = 3584 << 10
	assert.Equal(t, limit, maxResultSize)

	result := &models.TaskResult{Title: "feed", Icon: "https://example.com/icon.png"}
	for i := range 100 {
		result.Items = append(result.Items, models.FeedItem{
			Title:   fmt.Sprintf("post %d", i),
			Link:    fmt.Sprintf("https://example.com/p/%d", i),
			Content: strings.Repeat("x", 64<<10),
		})
	}
	full100 := result.Items
	full, err := json.Marshal(result)
	require.NoError(t, err)
	require.Greater(t, len(full), limit)

	require.NoError(t, fitResultSize(result, limit))
	got, err := json.Marshal(result)
	require.NoError(t, err)
	assert.LessOrEqual(t, len(got), limit)
	assert.Less(t, len(result.Items), 100)
	assert.Greater(t, len(result.Items), 0)
	for i, item := range result.Items {
		assert.Equal(t, fmt.Sprintf("post %d", i), item.Title)
	}

	// maximal: keeping the next original post would not fit
	extra := *result
	extra.Items = full100[:len(result.Items)+1]
	extraJSON, err := json.Marshal(&extra)
	require.NoError(t, err)
	assert.Greater(t, len(extraJSON), limit)
}

func TestFitResultSize_EmptyItems(t *testing.T) {
	result := &models.TaskResult{Title: "feed"}
	require.NoError(t, fitResultSize(result, 1000))
	assert.Empty(t, result.Items)
}

func TestFitResultSize_OversizedBase(t *testing.T) {
	// icon alone exceeds the limit: no number of posts fits
	result := &models.TaskResult{Icon: strings.Repeat("i", 1000), Items: []models.FeedItem{{Title: "a"}}}
	assert.Error(t, fitResultSize(result, 500))
}

func TestFitResultSize_ExactSize(t *testing.T) {
	result := &models.TaskResult{Title: "feed", Items: []models.FeedItem{{Title: "a"}, {Title: "b"}}}
	full, err := json.Marshal(result)
	require.NoError(t, err)

	require.NoError(t, fitResultSize(result, len(full)))
	assert.Len(t, result.Items, 2)

	require.NoError(t, fitResultSize(result, len(full)-1))
	assert.Len(t, result.Items, 1)
	got, err := json.Marshal(result)
	require.NoError(t, err)
	assert.LessOrEqual(t, len(got), len(full)-1)
}

func TestFitResultSize_SinglePostTooLarge(t *testing.T) {
	result := &models.TaskResult{Items: []models.FeedItem{{Content: strings.Repeat("x", 1000)}}}
	assert.Error(t, fitResultSize(result, 500))
}
