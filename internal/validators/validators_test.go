package validators

import (
	"testing"

	"github.com/go-playground/validator/v10"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

func TestValidateSelector(t *testing.T) {
	v := validator.New()
	require.NoError(t, v.RegisterValidation("selector", ValidateSelector))
	tests := []struct {
		sel string
		ok  bool
	}{
		{"div.post", true},
		{"a[href^=\"/user/\"]", true},
		{"div:nth-of-type(1) > div", true},
		{":scope", true},
		{"  :SCOPE ", true},
		{"a:has(> span.post-author)", false},
		{"div:HAS(span)", false},
		{":scope > a", false},
		{"div:scope", false},
		{`div:\has(span)`, false},
		{`div:ha\s(span)`, false},
		{`div:sc\ope`, false},
		{"div[", false},
	}
	for _, tt := range tests {
		t.Run(tt.sel, func(t *testing.T) {
			err := v.Var(tt.sel, "selector")
			if tt.ok {
				assert.NoError(t, err)
			} else {
				assert.Error(t, err)
			}
		})
	}
}

func TestIsHTTPURL(t *testing.T) {
	tests := []struct {
		url string
		ok  bool
	}{
		{"https://example.com", true},
		{"http://example.com/path?q=1", true},
		{"HTTPS://Example.com", true},
		{"http://1.1.1.1:8080/", true},
		{"http://[2001:db8::1]/", true},
		{"file:///etc/passwd", false},
		{"javascript:alert(1)", false},
		{"data:text/html,x", false},
		{"https://", false},
		{"https:///path", false},
		{"http://:8080/", false},
		{"/relative", false},
		{"example.com", false},
		{"", false},
		{"http://[::1", false},
	}
	for _, tt := range tests {
		t.Run(tt.url, func(t *testing.T) {
			assert.Equal(t, tt.ok, IsHTTPURL(tt.url))
		})
	}
}

func TestIsScopeSelector(t *testing.T) {
	for sel, want := range map[string]bool{
		":scope":     true,
		"  :SCOPE ":  true,
		`:\scope`:    true,
		":scope > a": false,
		"div":        false,
		"":           false,
	} {
		assert.Equal(t, want, IsScopeSelector(sel), sel)
	}
}
