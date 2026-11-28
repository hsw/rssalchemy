package models

import (
	"crypto/sha256"
	"encoding/binary"
	"fmt"
	"sort"
	"strconv"
	"time"
)

// TaskTimeout is how long the webserver waits for a task result.
// The worker drops queued tasks older than this: nobody waits for them anymore.
const TaskTimeout = 1 * time.Minute

type TaskType string

const (
	TaskTypeExtract        = "extract"
	TaskTypePageScreenshot = "page_screenshot"
)

type ExtractFrom int

const (
	ExtractFrom_InnerText ExtractFrom = 0
	ExtractFrom_Attribute ExtractFrom = 1
)

type Task struct {
	// While adding new fields, dont forget to alter caching func
	TaskType             TaskType
	URL                  string
	SelectorPost         string
	SelectorTitle        string
	SelectorLink         string
	SelectorDescription  string
	SelectorAuthor       string
	SelectorCreated      string
	CreatedExtractFrom   ExtractFrom
	CreatedAttributeName string
	SelectorContent      string
	SelectorEnclosure    string
	Headers              map[string]string
}

// CacheKey returns a key identifying the task result. Every field is written
// with a length prefix so that different field splits never collide.
func (t Task) CacheKey() string {
	h := sha256.New()
	writeField := func(s string) {
		var lenBuf [8]byte
		binary.BigEndian.PutUint64(lenBuf[:], uint64(len(s)))
		h.Write(lenBuf[:])
		h.Write([]byte(s))
	}
	writeField(t.URL)
	writeField(t.SelectorPost)
	writeField(t.SelectorTitle)
	writeField(t.SelectorLink)
	writeField(t.SelectorDescription)
	writeField(t.SelectorAuthor)
	writeField(t.SelectorCreated)
	writeField(strconv.Itoa(int(t.CreatedExtractFrom)))
	writeField(t.CreatedAttributeName)
	writeField(t.SelectorContent)
	writeField(t.SelectorEnclosure)
	headerNames := make([]string, 0, len(t.Headers))
	for k := range t.Headers {
		headerNames = append(headerNames, k)
	}
	sort.Strings(headerNames)
	writeField(strconv.Itoa(len(headerNames)))
	for _, k := range headerNames {
		writeField(k)
		writeField(t.Headers[k])
	}
	return fmt.Sprintf("%s_%x", t.TaskType, h.Sum(nil))
}

type FeedItem struct {
	Title       string
	Created     time.Time
	Updated     time.Time
	AuthorName  string
	Link        string
	Description string
	Content     string
	Enclosure   string
	AuthorLink  string
}

type TaskResult struct {
	Title string
	Items []FeedItem
	Icon  string
}

type ScreenshotTaskResult struct {
	Image []byte // png
}
