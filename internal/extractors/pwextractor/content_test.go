package pwextractor

import (
	"strings"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
	"golang.org/x/net/html"
)

func parseBody(t *testing.T, src string) *html.Node {
	t.Helper()
	doc, err := html.Parse(strings.NewReader("<html><body>" + src + "</body></html>"))
	require.NoError(t, err)
	body, err := firstNode(doc, "body")
	require.NoError(t, err)
	require.NotNil(t, body)
	return body
}

func TestExtractContent_EscapesText(t *testing.T) {
	root := parseBody(t, `<p>&lt;script&gt;alert(1)&lt;/script&gt;</p>`)
	got := extractContent(root, parseURL("https://example.com/"))
	assert.NotContains(t, got, "<script>")
	assert.Contains(t, got, "&lt;script&gt;alert(1)&lt;/script&gt;")
}

func TestExtractContent_KeepsAllowedMarkup(t *testing.T) {
	root := parseBody(t, `<p><b>bold</b> &amp; text</p>`)
	got := extractContent(root, parseURL("https://example.com/"))
	assert.Equal(t, "<p><b>bold </b> &amp; text</p>", got)
}

func TestExtractContent_Images(t *testing.T) {
	base := parseURL("https://example.com/dir/")
	tests := []struct {
		name string
		src  string
		want string
	}{
		{name: "attribute breakout", src: `<img src='x:"onerror="alert(1)'>`, want: ""},
		{name: "javascript scheme", src: `<img src="javascript:alert(1)">`, want: ""},
		{name: "data scheme", src: `<img src="data:image/png;base64,AAAA">`, want: ""},
		{name: "https", src: `<img src="https://cdn.example.com/a.png?x=1&y=2">`,
			want: `<img src="https://cdn.example.com/a.png?x=1&amp;y=2"/>`},
		{name: "relative http", src: `<img src="a.png">`,
			want: `<img src="https://example.com/dir/a.png"/>`},
		{name: "quote in http src", src: `<img src='https://example.com/a".png'>`,
			want: `<img src="https://example.com/a%22.png"/>`},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			got := extractContent(parseBody(t, tt.src), base)
			assert.Equal(t, tt.want, got)
			assert.NotContains(t, got, "onerror=\"")
			assert.NotContains(t, got, "javascript:")
		})
	}
}

func TestIsHTTPURL(t *testing.T) {
	assert.True(t, isHTTPURL("http://example.com/x"))
	assert.True(t, isHTTPURL("HTTPS://example.com"))
	assert.False(t, isHTTPURL("javascript:alert(1)"))
	assert.False(t, isHTTPURL("/relative"))
	assert.False(t, isHTTPURL("http:///nohost"))
	assert.False(t, isHTTPURL(""))
}
