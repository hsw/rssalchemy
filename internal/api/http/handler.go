package http

import (
	"bytes"
	"compress/flate"
	"context"
	"encoding/base64"
	"encoding/json"
	"errors"
	"fmt"
	"github.com/egor3f/rssalchemy/internal/adapters"
	"github.com/egor3f/rssalchemy/internal/api/http/pb"
	"github.com/egor3f/rssalchemy/internal/models"
	"github.com/egor3f/rssalchemy/internal/validators"
	"github.com/go-playground/validator/v10"
	"github.com/gorilla/feeds"
	"github.com/jellydator/ttlcache/v3"
	"github.com/labstack/echo/v4"
	"github.com/labstack/gommon/log"
	"golang.org/x/time/rate"
	"google.golang.org/protobuf/proto"
	"html"
	"io"
	"net/netip"
	"net/url"
	"strconv"
	"strings"
	"time"
)

const (
	minLifetime = time.Duration(0)
	maxLifetime = 24 * time.Hour

	maxSpecsParamLen = 16 * 1024 // encoded specs param, bytes
	maxSpecsSize     = 64 * 1024 // decompressed specs, bytes

	rateLimitTTL      = 10 * time.Minute
	rateLimitCapacity = 10000
)

// errInvalidTaskURL rejects a URL submitted for extraction or screenshot
// that is not an absolute http(s) URL with a non-empty host.
var errInvalidTaskURL = errors.New("url must be an absolute http(s) url with a host")

type Handler struct {
	validate       *validator.Validate
	workQueue      adapters.WorkQueue
	cache          adapters.Cache
	rateLimit      rate.Limit
	rateLimitBurst int
	limits         *ttlcache.Cache[string, *rate.Limiter]
	debug          bool
}

func New(wq adapters.WorkQueue, cache adapters.Cache, rateLimit rate.Limit, rateLimitBurst int, debug bool) *Handler {
	if wq == nil || cache == nil {
		panic("you fckd up with di again")
	}
	h := Handler{
		workQueue:      wq,
		cache:          cache,
		rateLimit:      rateLimit,
		rateLimitBurst: rateLimitBurst,
		limits: ttlcache.New[string, *rate.Limiter](
			ttlcache.WithTTL[string, *rate.Limiter](rateLimitTTL),
			ttlcache.WithCapacity[string, *rate.Limiter](rateLimitCapacity),
		),
		debug: debug,
	}
	h.validate = validator.New(validator.WithRequiredStructEnabled())
	if err := h.validate.RegisterValidation("selector", validators.ValidateSelector); err != nil {
		log.Panicf("register validation: %v", err)
	}
	return &h
}

func (h *Handler) SetupRoutes(g *echo.Group) {
	g.GET("/render/:specs", h.handleRender)
	g.GET("/screenshot", h.handlePageScreenshot)
}

func (h *Handler) handleRender(c echo.Context) error {
	specsParam := c.Param("specs")
	specs, err := h.decodeSpecs(specsParam)
	if err != nil {
		return echo.NewHTTPError(400, fmt.Errorf("decode specs: %w", err))
	}
	if !validators.IsHTTPURL(specs.Url) {
		return echo.NewHTTPError(400, errInvalidTaskURL)
	}

	extractFrom, ok := map[pb.ExtractFrom]models.ExtractFrom{
		pb.ExtractFrom_InnerText: models.ExtractFrom_InnerText,
		pb.ExtractFrom_Attribute: models.ExtractFrom_Attribute,
	}[specs.CreatedExtractFrom]
	if !ok {
		return echo.NewHTTPError(400, "invalid extract from")
	}

	task := models.Task{
		TaskType:             models.TaskTypeExtract,
		URL:                  specs.Url,
		SelectorPost:         specs.SelectorPost,
		SelectorTitle:        specs.SelectorTitle,
		SelectorLink:         specs.SelectorLink,
		SelectorDescription:  specs.SelectorDescription,
		SelectorAuthor:       specs.SelectorAuthor,
		SelectorCreated:      specs.SelectorCreated,
		CreatedExtractFrom:   extractFrom,
		CreatedAttributeName: specs.CreatedAttributeName,
		SelectorContent:      specs.SelectorContent,
		SelectorEnclosure:    specs.SelectorEnclosure,
	}

	cacheLifetime, err := time.ParseDuration(specs.CacheLifetime)
	if err != nil {
		return echo.NewHTTPError(400, "invalid cache lifetime")
	}
	if cacheLifetime < minLifetime {
		cacheLifetime = minLifetime
	}
	if cacheLifetime > maxLifetime {
		cacheLifetime = maxLifetime
	}
	if h.debug {
		cacheLifetime = 0
	}

	// client disconnect cancels the wait
	timeoutCtx, cancel := context.WithTimeout(c.Request().Context(), models.TaskTimeout)
	defer cancel()

	encodedTask, err := json.Marshal(task)
	if err != nil {
		return echo.NewHTTPError(500, fmt.Errorf("task marshal error: %v", err))
	}
	log.Debugf("Encoded task: %s", encodedTask)

	taskResultBytes, cachedTS, err := h.cache.Get(task.CacheKey())
	if err != nil && !errors.Is(err, adapters.ErrKeyNotFound) {
		return echo.NewHTTPError(500, fmt.Errorf("cache failed: %v", err))
	}
	if errors.Is(err, adapters.ErrKeyNotFound) || time.Since(cachedTS) > cacheLifetime {
		if !h.checkRateLimit(c) {
			return echo.ErrTooManyRequests
		}
		taskResultBytes, err = h.workQueue.Enqueue(timeoutCtx, task.CacheKey(), encodedTask)
		if err != nil {
			return enqueueError(err)
		}
	}

	var result models.TaskResult
	if err := json.Unmarshal(taskResultBytes, &result); err != nil {
		return echo.NewHTTPError(500, fmt.Errorf("cached value unmarshal failed: %v", err))
	}

	atom, err := makeFeed(task, result)
	if err != nil {
		log.Errorf("make feed failed: %v", err)
		return echo.NewHTTPError(500)
	}

	c.Response().Header().Set("Content-Type", "text/xml")
	return c.String(200, atom)
}

func (h *Handler) handlePageScreenshot(c echo.Context) error {
	pageUrl := c.QueryParam("url")
	if !validators.IsHTTPURL(pageUrl) {
		return echo.NewHTTPError(400, errInvalidTaskURL)
	}

	task := models.Task{
		TaskType: models.TaskTypePageScreenshot,
		URL:      pageUrl,
	}

	timeoutCtx, cancel := context.WithTimeout(c.Request().Context(), models.TaskTimeout)
	defer cancel()

	encodedTask, err := json.Marshal(task)
	if err != nil {
		return echo.NewHTTPError(500, fmt.Errorf("task marshal error: %v", err))
	}

	if !h.checkRateLimit(c) {
		return echo.ErrTooManyRequests
	}

	taskResultBytes, err := h.workQueue.Enqueue(timeoutCtx, task.CacheKey(), encodedTask)
	if err != nil {
		return enqueueError(err)
	}

	var result models.ScreenshotTaskResult
	if err := json.Unmarshal(taskResultBytes, &result); err != nil {
		return echo.NewHTTPError(500, fmt.Errorf("task result unmarshal failed: %v", err))
	}
	return c.Blob(200, "image/png", result.Image)
}

// enqueueError maps a work queue error to an HTTP error: a failure reported
// by the worker is 502, no result in time is 504.
func enqueueError(err error) error {
	var taskErr *adapters.TaskError
	switch {
	case errors.As(err, &taskErr):
		return echo.NewHTTPError(502, taskErr.Error())
	case errors.Is(err, context.DeadlineExceeded):
		return echo.NewHTTPError(504, "task timed out")
	default:
		return echo.NewHTTPError(500, fmt.Errorf("task enqueue failed: %v", err))
	}
}

func (h *Handler) checkRateLimit(c echo.Context) bool {
	key := rateLimitKey(c.RealIP())
	item, _ := h.limits.GetOrSetFunc(key, func() *rate.Limiter {
		return rate.NewLimiter(h.rateLimit, h.rateLimitBurst)
	})
	limiter := item.Value()
	log.Debugf("Rate limiter for key=%s tokens=%f", key, limiter.Tokens())
	return limiter.Allow()
}

// rateLimitKey returns the IPv4 address itself or the /64 prefix for IPv6.
// Unparseable input is returned as is.
func rateLimitKey(ip string) string {
	addr, err := netip.ParseAddr(ip)
	if err != nil {
		return ip
	}
	addr = addr.Unmap()
	if addr.Is4() {
		return addr.String()
	}
	return netip.PrefixFrom(addr.WithZone(""), 64).Masked().String()
}

func (h *Handler) decodeSpecs(specsParam string) (*pb.Specs, error) {
	if len(specsParam) > maxSpecsParamLen {
		return nil, fmt.Errorf("specs param too long: %d > %d", len(specsParam), maxSpecsParamLen)
	}

	var err error
	version := 0
	paramSplit := strings.Split(specsParam, ":")
	if len(paramSplit) == 2 {
		version, err = strconv.Atoi(paramSplit[0])
		if err != nil {
			return nil, fmt.Errorf("invalid version: %s", paramSplit[0])
		}
		specsParam = paramSplit[1]
	}

	decodedSpecsParam, err := base64.StdEncoding.WithPadding(base64.NoPadding).DecodeString(specsParam)
	if err != nil {
		return nil, fmt.Errorf("failed to decode specs: %w", err)
	}
	rc := flate.NewReader(bytes.NewReader(decodedSpecsParam))
	defer rc.Close()
	decodedSpecsParam, err = io.ReadAll(io.LimitReader(rc, maxSpecsSize+1))
	if err != nil {
		return nil, fmt.Errorf("failed to unzip specs: %w", err)
	}
	if len(decodedSpecsParam) > maxSpecsSize {
		return nil, fmt.Errorf("decompressed specs too large: > %d", maxSpecsSize)
	}

	specs := &pb.Specs{}
	switch version {
	case 0:
		if err := json.Unmarshal(decodedSpecsParam, specs); err != nil {
			return nil, fmt.Errorf("failed to unmarshal json specs: %w", err)
		}
	case 1:
		if err := proto.Unmarshal(decodedSpecsParam, specs); err != nil {
			return nil, fmt.Errorf("failed to unmarshal proto specs: %w", err)
		}
	default:
		return nil, fmt.Errorf("unknown version: %d", version)
	}

	if err := h.validate.Struct(specs); err != nil {
		return nil, fmt.Errorf("specs are invalid: %w", err)
	}
	return specs, nil
}

func makeFeed(task models.Task, result models.TaskResult) (string, error) {
	feedTS := time.Now()
	if len(result.Items) > 0 {
		feedTS = result.Items[0].Created
	}
	feed := feeds.Feed{
		Title:   html.EscapeString(result.Title),
		Link:    &feeds.Link{Href: safeHTTPURL(task.URL)},
		Updated: feedTS,
	}
	var authorLinks []string
	for _, item := range result.Items {
		itemUrl, err := url.Parse(item.Link)
		if err != nil {
			log.Errorf("Invalid item link, item=%+v", item)
			continue
		}
		id := fmt.Sprintf(
			"tag:%s,%s:%s",
			itemUrl.Host,
			anyTimeFormat("2006-01-02", item.Created, item.Updated),
			itemUrl.Path,
		)
		if len(itemUrl.RawQuery) > 0 {
			id += "?" + itemUrl.RawQuery
		}
		content := item.Content
		// description is plain text from the selector: escape it before any markup is added
		description := html.EscapeString(item.Description)
		var enclosure *feeds.Enclosure
		if enclosureURL := safeHTTPURL(absURL(item.Enclosure, task.URL)); enclosureURL != "" {
			enclosure = &feeds.Enclosure{Url: enclosureURL}
			escapedURL := html.EscapeString(enclosureURL)
			imageHTML := fmt.Sprintf(`<img src="%s" alt="" />`, escapedURL)
			if content != "" {
				content = imageHTML + content
			} else if description != "" {
				description = imageHTML + description
			}
		}
		feed.Items = append(feed.Items, &feeds.Item{
			Id:          id,
			Title:       html.EscapeString(item.Title),
			Link:        &feeds.Link{Href: safeHTTPURL(item.Link)},
			Author:      &feeds.Author{Name: item.AuthorName},
			Description: description,
			Created:     item.Created,
			Updated:     item.Updated,
			Enclosure:   enclosure,
			Content:     content,
		})
		authorLinks = append(authorLinks, safeHTTPURL(item.AuthorLink))
	}
	if len(feed.Items) == 0 {
		return "", fmt.Errorf("empty feed")
	}
	atomFeed := (&feeds.Atom{Feed: &feed}).AtomFeed()
	atomFeed.Icon = safeHTTPURL(result.Icon)
	// feeds.Author has no uri, set it on the atom entries; authorLinks[i] belongs to feed.Items[i]
	for i, entry := range atomFeed.Entries {
		if entry.Author != nil {
			entry.Author.Uri = authorLinks[i]
		}
	}
	atom, err := feeds.ToXML(atomFeed)
	if err != nil {
		return "", fmt.Errorf("feed to xml: %w", err)
	}
	return atom, nil
}

// safeHTTPURL returns raw if it is an absolute http(s) URL with a host, otherwise "".
func safeHTTPURL(raw string) string {
	if !validators.IsHTTPURL(raw) {
		return ""
	}
	return raw
}

// returns the first non-zero time formatted as a string or ""
func anyTimeFormat(format string, times ...time.Time) string {
	for _, t := range times {
		if !t.IsZero() {
			return t.Format(format)
		}
	}
	return ""
}

func absURL(rawURL string, baseURL string) string {
	if rawURL == "" {
		return ""
	}
	parsed, err := url.Parse(rawURL)
	if err != nil || parsed.IsAbs() {
		return rawURL
	}
	base, err := url.Parse(baseURL)
	if err != nil {
		return rawURL
	}
	return base.ResolveReference(parsed).String()
}
