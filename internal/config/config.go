package config

import (
	"errors"
	"fmt"
	"os"
	"strconv"
	"strings"
	"time"
)

// Config holds all application configuration loaded from environment variables.
type Config struct {
	TelegramToken      string
	WebhookSecret      string
	TargetChatID       int64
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
	}

	chatIDStr := getEnv("TARGET_CHAT_ID", "")
	chatID, err := strconv.ParseInt(chatIDStr, 10, 64)
	if err != nil || chatID == 0 {
		return nil, fmt.Errorf("TARGET_CHAT_ID invalid: %v", err)
	}
	cfg.TargetChatID = chatID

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
