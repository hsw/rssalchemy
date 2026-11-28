package config

import (
	"fmt"
	"github.com/go-playground/validator/v10"
	"github.com/ilyakaznacheev/cleanenv"
	"net/url"
	"reflect"
	"slices"
)

type Config struct {
	// Format: host:port
	WebserverAddress string `env:"WEBSERVER_ADDRESS" env-default:"0.0.0.0:5000" validate:"hostname_port"`
	NatsUrl          string `env:"NATS_URL" env-default:"nats://localhost:4222" validate:"url"`
	RedisUrl         string `env:"REDIS_URL" env-default:"localhost:6379" validate:"url"`
	RedisPassword    string `env:"REDIS_PASSWORD" env-default:""`
	Debug            bool   `env:"DEBUG"`
	// Format: scheme://user:pass@host:port (supported schemes: http, https, socks)
	Proxy           string `env:"PROXY" env-default:"" validate:"omitempty,proxy"`
	FlareSolverrURL string `env:"FLARESOLVERR_URL" env-default:"http://localhost:8191" validate:"url"`
	// Max time to wait for FlareSolverr to solve a request (milliseconds)
	FlareSolverrMaxTimeout int `env:"FLARESOLVERR_MAX_TIMEOUT_MS" env-default:"60000" validate:"number,gt=0"`
	// Optional wait time after challenge is solved (seconds)
	FlareSolverrWait int `env:"FLARESOLVERR_WAIT_SECONDS" env-default:"0" validate:"number,gte=0"`
	// TaskRateLimitEvery and TaskRateLimitBurst are parameters for Token Bucket algorithm
	// for task rate limiter (don't apply to cache).
	// A token is added to the bucket every TaskRateLimitEvery seconds.
	TaskRateLimitEvery float64 `env:"TASK_RATE_LIMIT_EVERY" env-default:"60" validate:"number,gt=0"`
	TaskRateLimitBurst int     `env:"TASK_RATE_LIMIT_BURST" env-default:"10" validate:"number,gte=0"`
	// PerDomainRateLimitEvery and PerDomainRateLimitCapacity are params for LeakyBucket alrogithm
	// for per-domain rate limiting of outgoing queries.
	// Request to domain limited to 1 per PerDomainRateLimitEvery seconds.
	PerDomainRateLimitEvery    float64 `env:"PER_DOMAIN_RATE_LIMIT_EVERY" env-default:"2" validate:"number,gt=0"`
	PerDomainRateLimitCapacity int     `env:"PER_DOMAIN_RATE_LIMIT_CAPACITY" env-default:"10" validate:"number,gt=0"`
	// IP ranges of reverse proxies for correct real ip detection (cidr format, sep. by comma)
	TrustedIpRanges []string `env:"TRUSTED_IP_RANGES" env-default:"" validate:"omitempty,dive,cidr"`
	RealIpHeader    string   `env:"REAL_IP_HEADER" env-default:"" validate:"omitempty"`
	// Max size of a page returned by FlareSolverr (bytes); the default must match pwextractor defaultMaxPageSize
	MaxPageSize int64 `env:"MAX_PAGE_SIZE" env-default:"33554432" validate:"number,gt=0"`
	// Max number of posts in a feed; the default must match pwextractor defaultMaxPosts
	MaxPosts int `env:"MAX_POSTS" env-default:"200" validate:"number,gt=0"`
}

func Read() (Config, error) {
	var cfg Config
	err := cleanenv.ReadEnv(&cfg)
	if err != nil {
		return Config{}, err
	}
	validate := validator.New()
	if err := validate.RegisterValidation("proxy", validateProxy); err != nil {
		panic(fmt.Errorf("register validation: %w", err))
	}
	err = validate.Struct(cfg)
	if err == nil {
		fmt.Printf("Config: %s\n", cfg)
	}
	return cfg, err
}

func validateProxy(fl validator.FieldLevel) bool {
	if fl.Field().Kind() != reflect.String {
		return false
	}
	validSchemes := []string{"http", "https", "socks"}
	pUrl, err := url.Parse(fl.Field().String())
	return err == nil && slices.Contains(validSchemes, pUrl.Scheme) && pUrl.Opaque == "" && pUrl.Path == ""
}

// String returns config representation with secrets masked.
// Value receiver, so it is used for both Config and *Config in fmt verbs.
func (c Config) String() string {
	type plain Config // no String method, prevents recursion
	masked := plain(c)
	masked.NatsUrl = maskURL(c.NatsUrl)
	masked.RedisUrl = maskURL(c.RedisUrl)
	masked.Proxy = maskURL(c.Proxy)
	masked.FlareSolverrURL = maskURL(c.FlareSolverrURL)
	if masked.RedisPassword != "" {
		masked.RedisPassword = "***"
	}
	return fmt.Sprintf("%+v", masked)
}

// maskURL replaces userinfo of URL with xxxxx. Unparseable value is masked entirely.
func maskURL(raw string) string {
	if raw == "" {
		return ""
	}
	u, err := url.Parse(raw)
	if err != nil {
		return "***"
	}
	if u.User == nil {
		return raw
	}
	u.User = url.User("xxxxx")
	return u.String()
}
