package models

import (
	"reflect"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

// TestTaskCacheKeyCoversAllFields changes every Task field in turn: each change must change the key.
func TestTaskCacheKeyCoversAllFields(t *testing.T) {
	base := Task{
		TaskType:     TaskTypeExtract,
		URL:          "https://example.com/page",
		SelectorPost: ".p",
	}
	typ := reflect.TypeOf(base)
	for i := range typ.NumField() {
		field := typ.Field(i)
		t.Run(field.Name, func(t *testing.T) {
			changed := base
			v := reflect.ValueOf(&changed).Elem().Field(i)
			switch v.Kind() {
			case reflect.String:
				v.SetString(v.String() + "x")
			case reflect.Int:
				v.SetInt(v.Int() + 1)
			default:
				require.Failf(t, "unsupported field kind", "%s: %s, extend CacheKey and this test", field.Name, v.Kind())
			}
			assert.NotEqual(t, base.CacheKey(), changed.CacheKey())
		})
	}
}

func TestTaskCacheKey(t *testing.T) {
	tests := []struct {
		name string
		a, b Task
	}{
		{
			name: "field boundary shift",
			a: Task{
				TaskType:     TaskTypeExtract,
				URL:          "https://example.com/pag",
				SelectorPost: "e.p",
			},
			b: Task{
				TaskType:     TaskTypeExtract,
				URL:          "https://example.com/page",
				SelectorPost: ".p",
			},
		},
		{
			name: "empty field shift",
			a:    Task{TaskType: TaskTypeExtract, SelectorTitle: "a"},
			b:    Task{TaskType: TaskTypeExtract, SelectorLink: "a"},
		},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			assert.NotEqual(t, tt.a.CacheKey(), tt.b.CacheKey())
		})
	}
}

func TestTaskCacheKeyStable(t *testing.T) {
	a := Task{TaskType: TaskTypeExtract, URL: "https://example.com", SelectorPost: "div"}
	b := a
	assert.Equal(t, a.CacheKey(), b.CacheKey())
	assert.Regexp(t, `^extract_[0-9a-f]{64}$`, a.CacheKey())
}
