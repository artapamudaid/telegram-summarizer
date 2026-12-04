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

// Config holds all application configuration loaded from environment variables.
type Config struct {
	TelegramToken      string
	WebhookSecret      string
	TargetChatID       int64
	TargetThreadIDs    []int64
	RedisURL           string
	RedisPassword      string
	AIURL              string
	AIKey              string
	AIModel            string
	AITimeout          time.Duration
	HTTPPort           string
	MicroChunkSize     int64
	MicroCheckInterval time.Duration
	MaxConcurrentAI    int
	RateLimitRPS       float64
	RateLimitBurst     int
	LogLevel           string
	DataRetentionDays  int
	Timezone               string
	Location               *time.Location
	FinalSummaryCron       string
	FinalSummaryEveryHours int
	CleanupCron            string
}

// Load reads and validates configuration from environment variables.
func Load() (*Config, error) {
	cfg := &Config{
		TelegramToken:     getEnv("TELEGRAM_BOT_TOKEN", ""),
		WebhookSecret:     getEnv("TELEGRAM_WEBHOOK_SECRET", ""),
		RedisURL:          getEnv("REDIS_URL", "localhost:6379"),
		RedisPassword:     getEnv("REDIS_PASSWORD", ""),
		AIURL:             getEnv("AI_API_URL", "https://api.openai.com/v1/chat/completions"),
		AIKey:             getEnv("AI_API_KEY", ""),
		AIModel:           getEnv("AI_MODEL", "gpt-4o-mini"),
		HTTPPort:          getEnv("HTTP_PORT", ":8080"),
		LogLevel:          getEnv("LOG_LEVEL", "info"),
		DataRetentionDays: getEnvInt("DATA_RETENTION_DAYS", 7),
		Timezone:          getEnv("TZ", "Asia/Jakarta"),
		CleanupCron:       getEnv("CLEANUP_CRON", "30 0 * * *"),
	}

	chatIDStr := getEnv("TARGET_CHAT_ID", "")
	chatID, err := strconv.ParseInt(chatIDStr, 10, 64)
	if err != nil || chatID == 0 {
		return nil, fmt.Errorf("TARGET_CHAT_ID invalid: %v", err)
	}
	cfg.TargetChatID = chatID

	if threadIDsRaw := strings.TrimSpace(getEnv("TARGET_THREAD_IDS", getEnv("TARGET_THREAD_ID", ""))); threadIDsRaw != "" {
		ids, err := parseThreadIDs(threadIDsRaw)
		if err != nil {
			return nil, err
		}
		cfg.TargetThreadIDs = ids
	}

	cfg.HTTPPort = normalizePort(cfg.HTTPPort)
	cfg.AITimeout = getEnvDuration("AI_TIMEOUT", 60*time.Second)
	cfg.MicroChunkSize = int64(getEnvInt("MICRO_CHUNK_SIZE", 30))
	cfg.MicroCheckInterval = getEnvDuration("MICRO_CHECK_INTERVAL", 3*time.Minute)
	cfg.MaxConcurrentAI = getEnvInt("MAX_CONCURRENT_AI_CALLS", 3)
	cfg.RateLimitRPS = getEnvFloat("RATE_LIMIT_RPS", 2)
	cfg.RateLimitBurst = getEnvInt("RATE_LIMIT_BURST", 5)

	if cfg.TelegramToken == "" {
		return nil, errors.New("TELEGRAM_BOT_TOKEN wajib diisi")
	}
	if cfg.AIKey == "" {
		return nil, errors.New("AI_API_KEY wajib diisi")
	}

	loc, err := time.LoadLocation(cfg.Timezone)
	if err != nil {
		return nil, fmt.Errorf("TZ invalid (%q): %w", cfg.Timezone, err)
	}
	cfg.Location = loc

	cronStr := strings.TrimSpace(os.Getenv("FINAL_SUMMARY_CRON"))
	everyHoursStr := strings.TrimSpace(os.Getenv("FINAL_SUMMARY_EVERY_HOURS"))
	if cronStr != "" && everyHoursStr != "" {
		return nil, errors.New("FINAL_SUMMARY_CRON dan FINAL_SUMMARY_EVERY_HOURS tidak boleh diisi bersamaan")
	}

	if everyHoursStr != "" {
		hours, err := strconv.Atoi(everyHoursStr)
		if err != nil || hours <= 0 {
			return nil, fmt.Errorf("FINAL_SUMMARY_EVERY_HOURS invalid (%q): harus angka > 0", everyHoursStr)
		}
		cfg.FinalSummaryEveryHours = hours
	} else {
		if cronStr == "" {
			cronStr = "59 23 * * *"
		}
		if _, err := cron.ParseStandard(cronStr); err != nil {
			return nil, fmt.Errorf("FINAL_SUMMARY_CRON invalid (%q): %w", cronStr, err)
		}
		cfg.FinalSummaryCron = cronStr
	}

	if _, err := cron.ParseStandard(cfg.CleanupCron); err != nil {
		return nil, fmt.Errorf("CLEANUP_CRON invalid (%q): %w", cfg.CleanupCron, err)
	}

	return cfg, nil
}

// HasTargetThread reports whether threadID is in the configured TargetThreadIDs.
func (c *Config) HasTargetThread(threadID int64) bool {
	for _, id := range c.TargetThreadIDs {
		if id == threadID {
			return true
		}
	}
	return false
}

// ActiveThreadTargets returns TargetThreadIDs when configured, or []int64{0} for whole-chat mode.
func (c *Config) ActiveThreadTargets() []int64 {
	if len(c.TargetThreadIDs) == 0 {
		return []int64{0}
	}
	return c.TargetThreadIDs
}

func parseThreadIDs(raw string) ([]int64, error) {
	parts := strings.Split(raw, ",")
	seen := make(map[int64]struct{}, len(parts))
	ids := make([]int64, 0, len(parts))
	for _, p := range parts {
		trimmed := strings.TrimSpace(p)
		if trimmed == "" {
			continue
		}
		id, err := strconv.ParseInt(trimmed, 10, 64)
		if err != nil || id <= 0 {
			return nil, fmt.Errorf("TARGET_THREAD_IDS invalid (%q): %v", trimmed, err)
		}
		if _, ok := seen[id]; ok {
			continue
		}
		seen[id] = struct{}{}
		ids = append(ids, id)
	}
	if len(ids) == 0 {
		return nil, errors.New("TARGET_THREAD_IDS invalid: empty")
	}
	return ids, nil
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

func getEnvFloat(key string, fallback float64) float64 {
	if v := os.Getenv(key); v != "" {
		if f, err := strconv.ParseFloat(v, 64); err == nil {
			return f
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
