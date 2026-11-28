package main

import (
	"context"
	"encoding/json"
	"fmt"
	"github.com/egor3f/rssalchemy/internal/adapters/natsadapter"
	"github.com/egor3f/rssalchemy/internal/config"
	"github.com/egor3f/rssalchemy/internal/dateparser"
	"github.com/egor3f/rssalchemy/internal/extractors/pwextractor"
	"github.com/egor3f/rssalchemy/internal/limiter/redisleaky"
	"github.com/egor3f/rssalchemy/internal/models"
	"github.com/labstack/gommon/log"
	"github.com/nats-io/nats.go"
	"github.com/redis/go-redis/v9"
	"golang.org/x/time/rate"
	"os"
	"os/signal"
	"time"
)

func main() {
	cfg, err := config.Read()
	if err != nil {
		log.Panicf("reading config failed: %v", err)
	}

	log.SetHeader(`${time_rfc3339_nano} ${level}`)
	if cfg.Debug {
		log.SetLevel(log.DEBUG)
	}

	defer func() {
		log.Infof("worker gracefully stopped")
	}()

	baseCtx, stop := signal.NotifyContext(context.Background(), os.Interrupt)
	defer stop()

	natsc, err := nats.Connect(cfg.NatsUrl)
	if err != nil {
		log.Panicf("nats connect failed: %v", err)
	}
	defer func() {
		if err := natsc.Drain(); err != nil {
			log.Errorf("nats drain failed: %v", err)
		}
	}()

	qc, err := natsadapter.New(natsc, "RENDER_TASKS")
	if err != nil {
		log.Panicf("create nats adapter: %v", err)
	}

	redisClient := redis.NewClient(&redis.Options{
		Addr:     cfg.RedisUrl,
		Password: cfg.RedisPassword,
	})
	defer func() {
		if err := redisClient.Close(); err != nil {
			log.Errorf("close redis client: %v", err)
		}
	}()
	if err := redisClient.Ping(baseCtx).Err(); err != nil {
		log.Panicf("redis ping: %v", err)
	}

	perDomainLimiter := redisleaky.New(
		rate.Every(time.Duration(float64(time.Second)*cfg.PerDomainRateLimitEvery)),
		int64(cfg.PerDomainRateLimitCapacity),
		redisClient,
		"per_domain_limiter",
	)

	pwe, err := pwextractor.New(pwextractor.Config{
		Proxy:                  cfg.Proxy,
		FlareSolverrURL:        cfg.FlareSolverrURL,
		FlareSolverrMaxTimeout: cfg.FlareSolverrMaxTimeout,
		FlareSolverrWait:       cfg.FlareSolverrWait,
		MaxPageSize:            cfg.MaxPageSize,
		MaxPosts:               cfg.MaxPosts,
		DateParser: &dateparser.DateParser{
			CurrentTimeFunc: time.Now,
		},
		Limiter: perDomainLimiter,
	})
	if err != nil {
		log.Panicf("create pw extractor: %v", err)
	}
	defer func() {
		if err := pwe.Stop(); err != nil {
			log.Errorf("stop pw extractor: %v", err)
		}
	}()

	err = qc.ConsumeQueue(baseCtx, func(taskPayload []byte) (string, []byte, error) {
		return processTask(pwe, taskPayload)
	})
	if err != nil {
		log.Panicf("consume queue: %v", err)
	}
}

type taskProcessor interface {
	Extract(task models.Task) (*models.TaskResult, error)
	Screenshot(task models.Task) (*models.ScreenshotTaskResult, error)
}

// processTask runs a task from the queue and returns its cache key and JSON result.
func processTask(p taskProcessor, taskPayload []byte) (cacheKey string, resultPayload []byte, err error) {
	var task models.Task
	if err := json.Unmarshal(taskPayload, &task); err != nil {
		return "", nil, fmt.Errorf("unmarshal task: %w", err)
	}
	var result any
	switch task.TaskType {
	case models.TaskTypeExtract:
		result, err = p.Extract(task)
	case models.TaskTypePageScreenshot:
		result, err = p.Screenshot(task)
	default:
		return "", nil, fmt.Errorf("unknown task type: %q", task.TaskType)
	}
	if err != nil {
		return "", nil, fmt.Errorf("task processing: %w", err)
	}
	resultPayload, err = json.Marshal(result)
	if err != nil {
		return "", nil, fmt.Errorf("marshal result: %w", err)
	}
	return task.CacheKey(), resultPayload, nil
}
