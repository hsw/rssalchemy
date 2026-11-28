package validators

import (
	"github.com/ericchiang/css"
	"github.com/go-playground/validator/v10"
	"github.com/labstack/gommon/log"
	"net/url"
	"reflect"
	"strings"
)

func ValidateSelector(fl validator.FieldLevel) bool {
	if fl.Field().Kind() != reflect.String {
		return false
	}
	sel := fl.Field().String()
	// a bare :scope is matched by the extractor itself; css.Parse rejects
	// padded or uppercase forms like " :SCOPE "
	if IsScopeSelector(sel) {
		return true
	}
	if !IsSupportedSelector(sel) {
		log.Debugf("selector %s uses unsupported pseudo-class", sel)
		return false
	}
	_, err := css.Parse(sel)
	if err != nil {
		log.Debugf("selector %s invalid: %v", sel, err)
	}
	return err == nil
}

// IsSupportedSelector reports whether the selector can be matched server side.
// The css engine parses :has() and :scope but panics when matching them,
// so they are rejected; callers handle a bare ":scope" (the post element
// itself) with IsScopeSelector before this check. Backslash escapes are
// ignored by the check, so a selector like "div:\has(a)" is rejected too.
func IsSupportedSelector(sel string) bool {
	trimmed := normalizeSelector(sel)
	return !strings.Contains(trimmed, ":has(") && !strings.Contains(trimmed, ":scope")
}

// IsScopeSelector reports whether sel is a bare ":scope", the element the
// selector is applied to (e.g. the post itself).
func IsScopeSelector(sel string) bool {
	return normalizeSelector(sel) == ":scope"
}

// normalizeSelector lowercases and trims sel and drops backslashes: escapes
// like "\h" are resolved by the engine, so checks must ignore them.
func normalizeSelector(sel string) string {
	return strings.ToLower(strings.TrimSpace(strings.ReplaceAll(sel, `\`, "")))
}

// IsHTTPURL reports whether raw is an absolute http(s) URL with a non-empty host.
func IsHTTPURL(raw string) bool {
	u, err := url.Parse(raw)
	if err != nil || u.Hostname() == "" {
		return false
	}
	scheme := strings.ToLower(u.Scheme)
	return scheme == "http" || scheme == "https"
}
