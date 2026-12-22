package config

import (
	"fmt"
	"os"
	"strconv"
	"time"
)

type Config struct {
	Server   ServerConfig   `yaml:"server"`
	Database DatabaseConfig `yaml:"database"`
	NATS     NATSConfig     `yaml:"nats"`
	Auth     AuthConfig     `yaml:"auth"`
	Logging  LoggingConfig  `yaml:"logging"`
	Metrics  MetricsConfig  `yaml:"metrics"`
	Tabletop TabletopConfig `yaml:"tabletop"`
	// the campaign's log (internal/campaignlog): how long its entries stay
	CampaignLog CampaignLogConfig `yaml:"campaign_log"`
}

// CampaignLogConfig is how much of a campaign's log the daily trim keeps. An entry goes at whichever limit comes
// first; a fight's entries go sooner, when it ends.
type CampaignLogConfig struct {
	KeepDays int `yaml:"keep_days"`
	// per campaign, outside fights
	KeepEntries int `yaml:"keep_entries"`
	// whispers and rolls only some see
	PrivateKeepDays int `yaml:"private_keep_days"`
}

// TabletopConfig tunes the VTT (internal/tabletop). The defaults are the sizing in DECISIONS.md ("Many
// go_dnd pods from the start", "The event log is partitioned by month and kept 90 days").
type TabletopConfig struct {
	// how long the event log is kept; whole months are dropped, so LogKeepDays to LogKeepDays+31 are
	LogKeepDays int `yaml:"log_keep_days"`
	// monthly partitions made ahead, so a write never lands in event_default
	LogMonthsAhead int `yaml:"log_months_ahead"`
	// how long a trashed scene can be restored before the daily job deletes it for good
	TrashKeepDays int `yaml:"trash_keep_days"`
	// comment line on idle streams; under 100 s, or Cloudflare closes them
	Heartbeat time.Duration `yaml:"heartbeat"`
	// a stream ends after this (plus up to a sixth more, so a deploy's reconnects spread out) and the tab
	// reconnects, re-checking its access
	StreamMaxAge time.Duration `yaml:"stream_max_age"`
	// each stream tells its tab to wait a random time in this range before reconnecting, so a pod
	// shutting down doesn't bring all its streams back at the same moment
	StreamRetryMin time.Duration `yaml:"stream_retry_min"`
	StreamRetryMax time.Duration `yaml:"stream_retry_max"`
	// how often a pod compares each campaign's last_seq with what it delivered
	CheckInterval time.Duration `yaml:"check_interval"`
	// pings: a burst per user per pod, refilled at PingsPerSecond
	PingBurst      int `yaml:"ping_burst"`
	PingsPerSecond int `yaml:"pings_per_second"`
	// development only: monster.place takes monsters outside the SRD when asked (srd_only false). On by
	// default only when ENVIRONMENT is development: their stat blocks and art are 5e.tools data we may not
	// publish
	AllowNonSRD bool `yaml:"allow_non_srd"`
}

type ServerConfig struct {
	Port            int           `yaml:"port"`
	ReadTimeout     time.Duration `yaml:"read_timeout"`
	WriteTimeout    time.Duration `yaml:"write_timeout"`
	ShutdownTimeout time.Duration `yaml:"shutdown_timeout"`
}

type DatabaseConfig struct {
	MasterURL       string        `yaml:"master_url"`
	ReplicaURL      string        `yaml:"replica_url"`
	MaxOpenConns    int           `yaml:"max_open_conns"`
	MaxIdleConns    int           `yaml:"max_idle_conns"`
	ConnMaxLifetime time.Duration `yaml:"conn_max_lifetime"`
}

type NATSConfig struct {
	URL           string        `yaml:"url"`
	ReconnectWait time.Duration `yaml:"reconnect_wait"`
	MaxReconnects int           `yaml:"max_reconnects"`
}

type AuthConfig struct {
	ServiceURL  string `yaml:"service_url"`
	KeycloakURL string `yaml:"keycloak_url"`
	Realm       string `yaml:"realm"`
	ClientID    string `yaml:"client_id"`
}

type LoggingConfig struct {
	Level        string `yaml:"level"`
	Format       string `yaml:"format"` // "json" or "console"
	EnableColors bool   `yaml:"enable_colors"`
}

type MetricsConfig struct {
	Enabled bool   `yaml:"enabled"`
	Path    string `yaml:"path"`
}

func LoadFromEnv() (*Config, error) {
	cfg := &Config{
		Server: ServerConfig{
			Port:            getEnvAsInt("SERVER_PORT", 8004),
			ReadTimeout:     getEnvAsDuration("SERVER_READ_TIMEOUT", 30*time.Second),
			WriteTimeout:    getEnvAsDuration("SERVER_WRITE_TIMEOUT", 30*time.Second),
			ShutdownTimeout: getEnvAsDuration("SERVER_SHUTDOWN_TIMEOUT", 30*time.Second),
		},
		Database: DatabaseConfig{
			MasterURL:       getEnv("DATABASE_MASTER_URL", "postgres://postgres:admin@localhost:5432/ttrpg-pg?sslmode=disable&search_path=dnd"),
			ReplicaURL:      getEnv("DATABASE_REPLICA_URL", "postgres://postgres:admin@localhost:5432/ttrpg-pg?sslmode=disable&search_path=dnd"),
			MaxOpenConns:    getEnvAsInt("DATABASE_MAX_OPEN_CONNS", 25),
			MaxIdleConns:    getEnvAsInt("DATABASE_MAX_IDLE_CONNS", 5),
			ConnMaxLifetime: getEnvAsDuration("DATABASE_CONN_MAX_LIFETIME", 5*time.Minute),
		},
		NATS: NATSConfig{
			URL:           getEnv("NATS_URL", "nats://localhost:4222"),
			ReconnectWait: getEnvAsDuration("NATS_RECONNECT_WAIT", 2*time.Second),
			// -1: keep trying. A pod that gave up would never get table events from the others again
			MaxReconnects: getEnvAsInt("NATS_MAX_RECONNECTS", -1),
		},
		Auth: AuthConfig{
			ServiceURL:  getEnv("AUTH_SERVICE_URL", "http://localhost:8081"),
			KeycloakURL: getEnv("KEYCLOAK_URL", "http://localhost:8080"),
			Realm:       getEnv("KEYCLOAK_REALM", "ttrpg"),
			ClientID:    getEnv("KEYCLOAK_CLIENT_ID", "auth-service"),
		},
		Logging: LoggingConfig{
			Level:        getEnv("LOG_LEVEL", "info"),
			Format:       getEnv("LOG_FORMAT", getDefaultLogFormat()),
			EnableColors: getEnvAsBool("LOG_ENABLE_COLORS", isLocalDevelopment()),
		},
		Metrics: MetricsConfig{
			Enabled: getEnvAsBool("METRICS_ENABLED", true),
			Path:    getEnv("METRICS_PATH", "/metrics"),
		},
		Tabletop: TabletopConfig{
			LogKeepDays:    getEnvAsInt("TABLE_LOG_KEEP_DAYS", 90),
			LogMonthsAhead: getEnvAsInt("TABLE_LOG_MONTHS_AHEAD", 3),
			TrashKeepDays:  getEnvAsInt("TABLE_TRASH_KEEP_DAYS", 30),
			Heartbeat:      getEnvAsDuration("TABLE_STREAM_HEARTBEAT", 20*time.Second),
			StreamMaxAge:   getEnvAsDuration("TABLE_STREAM_MAX_AGE", 30*time.Minute),
			StreamRetryMin: getEnvAsDuration("TABLE_STREAM_RETRY_MIN", 2*time.Second),
			StreamRetryMax: getEnvAsDuration("TABLE_STREAM_RETRY_MAX", 10*time.Second),
			CheckInterval:  getEnvAsDuration("TABLE_CHECK_INTERVAL", 20*time.Second),
			PingBurst:      getEnvAsInt("TABLE_PING_BURST", 10),
			PingsPerSecond: getEnvAsInt("TABLE_PINGS_PER_SECOND", 5),
			AllowNonSRD:    getEnvAsBool("TABLE_ALLOW_NON_SRD", isLocalDevelopment()),
		},
		CampaignLog: CampaignLogConfig{
			KeepDays:        getEnvAsInt("CAMPAIGN_LOG_KEEP_DAYS", 180),
			KeepEntries:     getEnvAsInt("CAMPAIGN_LOG_KEEP_ENTRIES", 5000),
			PrivateKeepDays: getEnvAsInt("CAMPAIGN_LOG_PRIVATE_KEEP_DAYS", 7),
		},
	}

	if err := cfg.Validate(); err != nil {
		return nil, fmt.Errorf("configuration validation failed: %w", err)
	}

	return cfg, nil
}

func (c *Config) Validate() error {
	if c.Server.Port < 1 || c.Server.Port > 65535 {
		return fmt.Errorf("invalid server port: %d", c.Server.Port)
	}
	if c.Server.ReadTimeout <= 0 {
		return fmt.Errorf("server read timeout must be positive")
	}
	if c.Server.WriteTimeout <= 0 {
		return fmt.Errorf("server write timeout must be positive")
	}
	if c.Server.ShutdownTimeout <= 0 {
		return fmt.Errorf("server shutdown timeout must be positive")
	}
	if c.Database.MasterURL == "" {
		return fmt.Errorf("database master URL is required")
	}
	if c.Database.ReplicaURL == "" {
		return fmt.Errorf("database replica URL is required")
	}
	if c.Database.MaxOpenConns < 1 {
		return fmt.Errorf("database max open connections must be at least 1")
	}
	if c.Database.MaxIdleConns < 0 {
		return fmt.Errorf("database max idle connections cannot be negative")
	}
	if c.Database.MaxIdleConns > c.Database.MaxOpenConns {
		return fmt.Errorf("database max idle connections cannot exceed max open connections")
	}
	if c.NATS.URL == "" {
		return fmt.Errorf("NATS URL is required")
	}
	if c.NATS.ReconnectWait <= 0 {
		return fmt.Errorf("NATS reconnect wait must be positive")
	}
	if c.NATS.MaxReconnects < -1 {
		return fmt.Errorf("NATS max reconnects must be -1 (forever) or more")
	}
	if c.Auth.ServiceURL == "" {
		return fmt.Errorf("auth service URL is required")
	}
	if c.Auth.KeycloakURL == "" {
		return fmt.Errorf("keycloak URL is required")
	}
	if c.Auth.Realm == "" {
		return fmt.Errorf("keycloak realm is required")
	}
	if c.Auth.ClientID == "" {
		return fmt.Errorf("keycloak client ID is required")
	}
	validLevels := map[string]bool{"debug": true, "info": true, "warn": true, "error": true}
	if !validLevels[c.Logging.Level] {
		return fmt.Errorf("invalid log level: %s (must be debug, info, warn, or error)", c.Logging.Level)
	}
	validFormats := map[string]bool{"json": true, "console": true}
	if !validFormats[c.Logging.Format] {
		return fmt.Errorf("invalid log format: %s (must be json or console)", c.Logging.Format)
	}
	if c.Metrics.Enabled && c.Metrics.Path == "" {
		return fmt.Errorf("metrics path is required when metrics are enabled")
	}
	t := c.Tabletop
	switch {
	case t.LogKeepDays < 1:
		return fmt.Errorf("TABLE_LOG_KEEP_DAYS must be at least 1")
	case t.LogMonthsAhead < 1 || t.LogMonthsAhead > 24:
		return fmt.Errorf("TABLE_LOG_MONTHS_AHEAD must be 1 to 24")
	case t.TrashKeepDays < 1:
		return fmt.Errorf("TABLE_TRASH_KEEP_DAYS must be at least 1")
	case t.Heartbeat < time.Second || t.Heartbeat >= 100*time.Second:
		return fmt.Errorf("TABLE_STREAM_HEARTBEAT must be 1s to under 100s (Cloudflare closes idle streams at 100s)")
	case t.StreamMaxAge < time.Minute:
		return fmt.Errorf("TABLE_STREAM_MAX_AGE must be at least 1m")
	case t.StreamRetryMin < 100*time.Millisecond || t.StreamRetryMax < t.StreamRetryMin:
		return fmt.Errorf("TABLE_STREAM_RETRY_MIN must be at least 100ms, and TABLE_STREAM_RETRY_MAX at least that")
	case t.CheckInterval < time.Second:
		return fmt.Errorf("TABLE_CHECK_INTERVAL must be at least 1s")
	case t.PingBurst < 1 || t.PingsPerSecond < 1:
		return fmt.Errorf("TABLE_PING_BURST and TABLE_PINGS_PER_SECOND must be at least 1")
	}
	l := c.CampaignLog
	switch {
	case l.KeepDays < 1 || l.PrivateKeepDays < 1:
		return fmt.Errorf("CAMPAIGN_LOG_KEEP_DAYS and CAMPAIGN_LOG_PRIVATE_KEEP_DAYS must be at least 1")
	case l.KeepEntries < 100:
		return fmt.Errorf("CAMPAIGN_LOG_KEEP_ENTRIES must be at least 100")
	}
	return nil
}

func getEnv(key, defaultValue string) string {
	if value := os.Getenv(key); value != "" {
		return value
	}
	return defaultValue
}

func getEnvAsInt(key string, defaultValue int) int {
	valueStr := os.Getenv(key)
	if valueStr == "" {
		return defaultValue
	}
	value, err := strconv.Atoi(valueStr)
	if err != nil {
		return defaultValue
	}
	return value
}

func getEnvAsBool(key string, defaultValue bool) bool {
	valueStr := os.Getenv(key)
	if valueStr == "" {
		return defaultValue
	}
	value, err := strconv.ParseBool(valueStr)
	if err != nil {
		return defaultValue
	}
	return value
}

func getEnvAsDuration(key string, defaultValue time.Duration) time.Duration {
	valueStr := os.Getenv(key)
	if valueStr == "" {
		return defaultValue
	}
	value, err := time.ParseDuration(valueStr)
	if err != nil {
		return defaultValue
	}
	return value
}

func isLocalDevelopment() bool {
	env := os.Getenv("ENVIRONMENT")
	if env == "development" || env == "dev" || env == "local" {
		return true
	}
	if env == "production" || env == "prod" || env == "staging" {
		return false
	}
	// default to production-safe behavior when ENVIRONMENT is unset
	return false
}

func getDefaultLogFormat() string {
	if isLocalDevelopment() {
		return "console"
	}
	return "json"
}
