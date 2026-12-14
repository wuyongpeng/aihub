// Package config 从 YAML 加载配置，并用环境变量覆盖部署相关字段。
package config

import (
	"fmt"
	"os"
	"strconv"
	"time"

	"gopkg.in/yaml.v3"
)

type Config struct {
	Server          Server        `yaml:"server"`
	Database        Database      `yaml:"database"`
	Redis           Redis         `yaml:"redis"`
	Security        Security      `yaml:"security"`
	Proxy           Proxy         `yaml:"proxy"`
	Usage           Usage         `yaml:"usage"`
	Breaker         Breaker       `yaml:"breaker"`
	RateLimit       RateLimit     `yaml:"ratelimit"`
	CatalogCacheTTL time.Duration `yaml:"catalog_cache_ttl"`
	Log             Log           `yaml:"log"`
	Observability   Observability `yaml:"observability"`
	Email           Email         `yaml:"-"`
}

// Email 是验证码登录和腾讯云邮件推送的配置。密钥只从环境变量读取。
type Email struct {
	SESSecretID          string
	SESSecretKey         string
	SESRegion            string
	SESFromEmail         string
	SESFromName          string
	SESTemplateID        int
	CodeExpireMinutes    int
	CodeRateLimitSeconds int
	CodeMaxPerHour       int
	CodeMaxAttempts      int
}

type Server struct {
	Addr              string        `yaml:"addr"`
	PublicBaseURL     string        `yaml:"public_base_url"`
	ShutdownTimeout   time.Duration `yaml:"shutdown_timeout"`
	ReadHeaderTimeout time.Duration `yaml:"read_header_timeout"`
	// BodyReadTimeout 限制读取请求正文的时间，防止慢速客户端长期占用连接。
	BodyReadTimeout time.Duration `yaml:"body_read_timeout"`
	MaxBodyBytes    int64         `yaml:"max_body_bytes"`
}

type Database struct {
	DSN string `yaml:"dsn"`
}

type Redis struct {
	Addr           string        `yaml:"addr"`
	Password       string        `yaml:"password"`
	DB             int           `yaml:"db"`
	Prefix         string        `yaml:"prefix"`
	ConcurrencyTTL time.Duration `yaml:"concurrency_ttl"`
}

type Security struct {
	MasterKey    string `yaml:"-"`
	CookieSecret string `yaml:"-"`
}

type Proxy struct {
	KeepaliveInterval       time.Duration `yaml:"keepalive_interval"`
	DefaultFirstByteTimeout time.Duration `yaml:"default_first_byte_timeout"`
	DefaultIdleTimeout      time.Duration `yaml:"default_idle_timeout"`
	DefaultTotalTimeout     time.Duration `yaml:"default_total_timeout"`
	ForwardMockHeaders      bool          `yaml:"forward_mock_headers"`
}

// Observability 控制请求和响应正文的采集。
// PayloadMode：off 关闭；token 只记录打开了开关的令牌；errors 只记录失败的请求；all 全部记录。
type Observability struct {
	PayloadMode          string `yaml:"payload_mode"`
	PayloadMaxBytes      int    `yaml:"payload_max_bytes"`
	PayloadRetentionDays int    `yaml:"payload_retention_days"`
}

type Usage struct {
	QueueSize     int           `yaml:"queue_size"`
	BatchSize     int           `yaml:"batch_size"`
	FlushInterval time.Duration `yaml:"flush_interval"`
	// StoreContent 预留。为 true 时未来可落请求/响应正文；本轮忽略该开关。
	StoreContent bool `yaml:"store_content"`
}

type Breaker struct {
	FailureThreshold int           `yaml:"failure_threshold"`
	Cooldown         time.Duration `yaml:"cooldown"`
	StateTTL         time.Duration `yaml:"state_ttl"`
}

type RateLimit struct {
	ConfigCacheTTL time.Duration `yaml:"config_cache_ttl"`
	Window         time.Duration `yaml:"window"`
	TPMTTL         time.Duration `yaml:"tpm_ttl"`
	RemainGreen    float64       `yaml:"remain_green"`
	RemainYellow   float64       `yaml:"remain_yellow"`
}

type Log struct {
	Level  string `yaml:"level"`
	Format string `yaml:"format"`
}

func Default() Config {
	return Config{
		Server: Server{
			Addr:              ":8080",
			ShutdownTimeout:   30 * time.Second,
			ReadHeaderTimeout: 10 * time.Second,
			BodyReadTimeout:   30 * time.Second,
			MaxBodyBytes:      8 << 20,
		},
		Database: Database{DSN: "postgres://aigw:aigw@127.0.0.1:5432/aigw?sslmode=disable"},
		Redis: Redis{
			Addr:           "127.0.0.1:6379",
			DB:             0,
			Prefix:         "aigw:",
			ConcurrencyTTL: 15 * time.Minute,
		},
		Proxy: Proxy{
			KeepaliveInterval:       15 * time.Second,
			DefaultFirstByteTimeout: 30 * time.Second,
			DefaultIdleTimeout:      60 * time.Second,
			DefaultTotalTimeout:     5 * time.Minute,
		},
		Observability: Observability{
			PayloadMode:          "token",
			PayloadMaxBytes:      32768,
			PayloadRetentionDays: 7,
		},
		Usage: Usage{
			QueueSize:     10000,
			BatchSize:     100,
			FlushInterval: time.Second,
		},
		Breaker: Breaker{
			FailureThreshold: 5,
			Cooldown:         30 * time.Second,
			StateTTL:         time.Hour,
		},
		RateLimit: RateLimit{
			ConfigCacheTTL: 5 * time.Second,
			Window:         time.Minute,
			TPMTTL:         2 * time.Minute,
			RemainGreen:    0.30,
			RemainYellow:   0.10,
		},
		CatalogCacheTTL: 5 * time.Second,
		Log:             Log{Level: "info", Format: "text"},
		Email: Email{
			SESRegion:            "ap-guangzhou",
			SESFromName:          "TokenFlux",
			CodeExpireMinutes:    5,
			CodeRateLimitSeconds: 60,
			CodeMaxPerHour:       10,
			CodeMaxAttempts:      5,
		},
	}
}

func Load(path string) (Config, error) {
	cfg := Default()
	if path != "" {
		b, err := os.ReadFile(path)
		if err != nil {
			return Config{}, fmt.Errorf("read config: %w", err)
		}
		if err := yaml.Unmarshal(b, &cfg); err != nil {
			return Config{}, fmt.Errorf("parse config: %w", err)
		}
	}
	applyEnv(&cfg)
	if err := cfg.Validate(); err != nil {
		return Config{}, err
	}
	return cfg, nil
}

func applyEnv(cfg *Config) {
	if v := os.Getenv("AIGW_HTTP_ADDR"); v != "" {
		cfg.Server.Addr = v
	}
	if v := os.Getenv("AIGW_PUBLIC_BASE_URL"); v != "" {
		cfg.Server.PublicBaseURL = v
	}
	if v := os.Getenv("AIGW_DATABASE_DSN"); v != "" {
		cfg.Database.DSN = v
	}
	if v := os.Getenv("AIGW_REDIS_ADDR"); v != "" {
		cfg.Redis.Addr = v
	}
	if v, ok := os.LookupEnv("AIGW_REDIS_PASSWORD"); ok {
		cfg.Redis.Password = v
	}
	if v := os.Getenv("AIGW_REDIS_DB"); v != "" {
		n, err := strconv.Atoi(v)
		if err == nil {
			cfg.Redis.DB = n
		}
	}
	if v := os.Getenv("AIGW_REDIS_PREFIX"); v != "" {
		cfg.Redis.Prefix = v
	}
	if v := os.Getenv("AIGW_LOG_LEVEL"); v != "" {
		cfg.Log.Level = v
	}
	if v := os.Getenv("AIGW_LOG_FORMAT"); v != "" {
		cfg.Log.Format = v
	}
	if v := os.Getenv("AIGW_STORE_CONTENT"); v != "" {
		cfg.Usage.StoreContent = v == "1" || v == "true"
	}
	cfg.Security.MasterKey = os.Getenv("AIGW_MASTER_KEY")
	cfg.Security.CookieSecret = os.Getenv("AIGW_COOKIE_SECRET")
	cfg.Email.SESSecretID = os.Getenv("AIGW_SES_SECRET_ID")
	cfg.Email.SESSecretKey = os.Getenv("AIGW_SES_SECRET_KEY")
	if v := os.Getenv("AIGW_SES_REGION"); v != "" {
		cfg.Email.SESRegion = v
	}
	if v := os.Getenv("AIGW_SES_FROM_EMAIL"); v != "" {
		cfg.Email.SESFromEmail = v
	}
	if v := os.Getenv("AIGW_SES_FROM_NAME"); v != "" {
		cfg.Email.SESFromName = v
	}
	if v := os.Getenv("AIGW_SES_TEMPLATE_ID"); v != "" {
		if n, err := strconv.Atoi(v); err == nil {
			cfg.Email.SESTemplateID = n
		}
	}
	if v := os.Getenv("AIGW_EMAIL_CODE_EXPIRE_MINUTES"); v != "" {
		if n, err := strconv.Atoi(v); err == nil && n > 0 {
			cfg.Email.CodeExpireMinutes = n
		}
	}
	if v := os.Getenv("AIGW_EMAIL_CODE_RATE_LIMIT_SECONDS"); v != "" {
		if n, err := strconv.Atoi(v); err == nil && n > 0 {
			cfg.Email.CodeRateLimitSeconds = n
		}
	}
	if v := os.Getenv("AIGW_EMAIL_CODE_MAX_PER_HOUR"); v != "" {
		if n, err := strconv.Atoi(v); err == nil && n > 0 {
			cfg.Email.CodeMaxPerHour = n
		}
	}
	if v := os.Getenv("AIGW_EMAIL_CODE_MAX_ATTEMPTS"); v != "" {
		if n, err := strconv.Atoi(v); err == nil && n > 0 {
			cfg.Email.CodeMaxAttempts = n
		}
	}
	if cfg.Email.SESRegion == "" {
		cfg.Email.SESRegion = "ap-guangzhou"
	}
	if cfg.Email.SESFromName == "" {
		cfg.Email.SESFromName = "TokenFlux"
	}
	if cfg.Email.CodeExpireMinutes <= 0 {
		cfg.Email.CodeExpireMinutes = 5
	}
	if cfg.Email.CodeRateLimitSeconds <= 0 {
		cfg.Email.CodeRateLimitSeconds = 60
	}
	if cfg.Email.CodeMaxPerHour <= 0 {
		cfg.Email.CodeMaxPerHour = 10
	}
	if cfg.Email.CodeMaxAttempts <= 0 {
		cfg.Email.CodeMaxAttempts = 5
	}
}

func (c *Config) Validate() error {
	if c.Server.Addr == "" {
		return fmt.Errorf("server.addr is required")
	}
	if c.Database.DSN == "" {
		return fmt.Errorf("database.dsn is required")
	}
	if c.Redis.Addr == "" {
		return fmt.Errorf("redis.addr is required")
	}
	if c.Redis.Prefix == "" {
		return fmt.Errorf("redis.prefix is required")
	}
	if c.Redis.DB < 0 {
		return fmt.Errorf("redis.db must be >= 0")
	}
	if c.Security.MasterKey == "" {
		return fmt.Errorf("AIGW_MASTER_KEY is required (32-byte key, hex or base64)")
	}
	if c.Security.CookieSecret == "" {
		return fmt.Errorf("AIGW_COOKIE_SECRET is required")
	}
	if c.Server.BodyReadTimeout <= 0 {
		return fmt.Errorf("server.body_read_timeout must be > 0")
	}
	if c.Usage.QueueSize < 1 {
		return fmt.Errorf("usage.queue_size must be >= 1")
	}
	if c.Usage.BatchSize < 1 {
		return fmt.Errorf("usage.batch_size must be >= 1")
	}
	if c.Breaker.FailureThreshold < 1 {
		return fmt.Errorf("breaker.failure_threshold must be >= 1")
	}
	if c.Proxy.KeepaliveInterval <= 0 {
		c.Proxy.KeepaliveInterval = 15 * time.Second
	}
	return nil
}
