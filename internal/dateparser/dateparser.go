package dateparser

import (
	"fmt"
	godateparser "github.com/markusmobius/go-dateparser"
	"strings"
	"time"
	"unicode/utf8"
)

const (
	maxDateInputChars = 256
	maxDateInputWords = 32
)

type DateParser struct {
	CurrentTimeFunc func() time.Time
}

func (d *DateParser) ParseDate(str string) (time.Time, error) {
	str = truncateDateInput(str)

	if len(str) == 0 {
		return time.Time{}, fmt.Errorf("date string is empty")
	}

	cfg := &godateparser.Configuration{
		CurrentTime: d.CurrentTimeFunc(),
	}

	dt, err := godateparser.Parse(cfg, str)
	if err == nil {
		return dt.Time, nil
	}

	// drop leading words one by one, down to the last word alone
	parts := strings.Split(str, " ")
	for parts = parts[1:]; len(parts) > 0; parts = parts[1:] {
		dt, err = godateparser.Parse(cfg, strings.Join(parts, " "))
		if err == nil {
			return dt.Time, nil
		}
	}

	return time.Time{}, err
}

// truncateDateInput bounds the work of the date parser: it keeps at most
// maxDateInputChars characters and maxDateInputWords words from the start of str
// and normalizes whitespace between words.
func truncateDateInput(str string) string {
	if utf8.RuneCountInString(str) > maxDateInputChars {
		runes := []rune(str)
		str = string(runes[:maxDateInputChars])
	}
	words := strings.Fields(str)
	if len(words) > maxDateInputWords {
		words = words[:maxDateInputWords]
	}
	return strings.Join(words, " ")
}
