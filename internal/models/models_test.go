package models

import (
	"testing"

	"github.com/stretchr/testify/assert"
)

func TestTaskCacheKey(t *testing.T) {
	base := Task{
		TaskType:     TaskTypeExtract,
		URL:          "https://example.com/page",
		SelectorPost: ".p",
	}

	tests := []struct {
		name string
		a, b Task
	}{
		{
			name: "created extract from differs",
			a:    base,
			b: func() Task {
				t := base
				t.CreatedExtractFrom = ExtractFrom_Attribute
				return t
			}(),
		},
		{
			name: "created attribute name differs",
			a:    base,
			b: func() Task {
				t := base
				t.CreatedAttributeName = "datetime"
				return t
			}(),
		},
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
			name: "header boundary shift",
			a: func() Task {
				t := base
				t.Headers = map[string]string{"a": "b c:d"}
				return t
			}(),
			b: func() Task {
				t := base
				t.Headers = map[string]string{"a": "b", "c": "d"}
				return t
			}(),
		},
		{
			name: "task type differs",
			a:    base,
			b: func() Task {
				t := base
				t.TaskType = TaskTypePageScreenshot
				return t
			}(),
		},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			assert.NotEqual(t, tt.a.CacheKey(), tt.b.CacheKey())
		})
	}
}

func TestTaskCacheKeyStable(t *testing.T) {
	a := Task{
		TaskType: TaskTypeExtract,
		URL:      "https://example.com",
		Headers:  map[string]string{"X-A": "1", "X-B": "2", "X-C": "3"},
	}
	b := a
	b.Headers = map[string]string{"X-C": "3", "X-B": "2", "X-A": "1"}
	assert.Equal(t, a.CacheKey(), b.CacheKey())
}
