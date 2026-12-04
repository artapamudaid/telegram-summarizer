package config

import (
	"errors"
	"fmt"
	"os"
	"strconv"
	"strings"
	"time"

	"github.com/robfig/cron/v3"
)

// Config holds global service configuration loaded from environment variables.
// Bot tokens, target groups/threads, and AI provider keys are stored in PostgreSQL.
type Config struct {
	DatabaseURL        string
	AdminAPIKey        string
	RedisURL           string
	RedisPassword      string
	HTTPPort           string
	MicroCheckInterval time.Duration
	MaxConcurrentAI    int
	LogLevel           string
	DataRetentionDays  int
	Timezone           string
	Location           *time.Location
	CleanupCron        string
}

// Load reads and validates configuration from environment variables.
func Load() (*Config, error) {
	cfg := &Config{
		DatabaseURL:        getEnv("DATABASE_URL", ""),
		AdminAPIKey:        getEnv("ADMIN_API_KEY", ""),
		RedisURL:           getEnv("REDIS_URL", "localhost:6379"),
		RedisPassword:      getEnv("REDIS_PASSWORD", ""),
		HTTPPort:           normalizePort(getEnv("HTTP_PORT", ":8080")),
		MicroCheckInterval: getEnvDuration("MICRO_CHECK_INTERVAL", 3*time.Minute),
		MaxConcurrentAI:    getEnvInt("MAX_CONCURRENT_AI_CALLS", 3),
		LogLevel:           getEnv("LOG_LEVEL", "info"),
		DataRetentionDays:  getEnvInt("DATA_RETENTION_DAYS", 7),
		Timezone:           getEnv("TZ", "Asia/Jakarta"),
		CleanupCron:        getEnv("CLEANUP_CRON", "30 0 * * *"),
	}

	if cfg.DatabaseURL == "" {
		return nil, errors.New("DATABASE_URL wajib diisi")
	}

	loc, err := time.LoadLocation(cfg.Timezone)
	if err != nil {
		return nil, fmt.Errorf("TZ invalid (%q): %w", cfg.Timezone, err)
	}
	cfg.Location = loc

	if _, err := cron.ParseStandard(cfg.CleanupCron); err != nil {
		return nil, fmt.Errorf("CLEANUP_CRON invalid (%q): %w", cfg.CleanupCron, err)
	}

	return cfg, nil
}

func normalizePort(port string) string {
	if port == "" {
		return ":8080"
	}
	if !strings.Contains(port, ":") {
		return ":" + port
	}
	return port
}

func getEnv(key, fallback string) string {
	if v := os.Getenv(key); v != "" {
		return v
	}
	return fallback
}

func getEnvInt(key string, fallback int) int {
	if v := os.Getenv(key); v != "" {
		if i, err := strconv.Atoi(v); err == nil {
			return i
		}
	}
	return fallback
}

func getEnvDuration(key string, fallback time.Duration) time.Duration {
	if v := os.Getenv(key); v != "" {
		if d, err := time.ParseDuration(v); err == nil {
			return d
		}
	}
	return fallback
}
