package dateparser

import (
	"strings"
	"testing"
	"time"
	"unicode/utf8"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

func TestTruncateDateInput(t *testing.T) {
	huge := strings.Repeat("word ", 200_000) + strings.Repeat("я", 1<<20)
	got := truncateDateInput(huge)
	assert.LessOrEqual(t, utf8.RuneCountInString(got), maxDateInputChars)
	assert.LessOrEqual(t, len(strings.Fields(got)), maxDateInputWords)

	noSpaces := strings.Repeat("я", 1<<20)
	got = truncateDateInput(noSpaces)
	assert.Equal(t, maxDateInputChars, utf8.RuneCountInString(got))

	assert.Equal(t, "2 hours ago", truncateDateInput("  2   hours\tago \n"))
}

func TestParseDate(t *testing.T) {
	now := time.Date(2025, 1, 10, 10, 0, 0, 0, time.UTC)
	d := &DateParser{CurrentTimeFunc: func() time.Time { return now }}
	filler := strings.Repeat("lorem ", 20)

	tests := []struct {
		name string
		in   string
		want time.Time
	}{
		{name: "relative", in: "2 hours ago", want: now.Add(-2 * time.Hour)},
		{name: "relative after text", in: filler + "2 hours ago", want: now.Add(-2 * time.Hour)},
		{name: "absolute", in: "2025-05-07", want: time.Date(2025, 5, 7, 0, 0, 0, 0, time.UTC)},
		{name: "absolute after text", in: filler + "2025-05-07", want: time.Date(2025, 5, 7, 0, 0, 0, 0, time.UTC)},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			got, err := d.ParseDate(tt.in)
			require.NoError(t, err)
			assert.True(t, tt.want.Equal(got), "want %v, got %v", tt.want, got)
		})
	}
}

func TestParseDate_Errors(t *testing.T) {
	d := &DateParser{CurrentTimeFunc: time.Now}
	_, err := d.ParseDate("   ")
	assert.Error(t, err)
	_, err = d.ParseDate(strings.Repeat("x", 1<<20))
	assert.Error(t, err)
}
