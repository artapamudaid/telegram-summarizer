package config

import (
	"testing"
	"time"
)

func TestLoadSuccessAndDefaults(t *testing.T) {
	t.Setenv("TARGET_CHAT_ID", "-1001234567890")
	t.Setenv("TELEGRAM_BOT_TOKEN", "bot-token")
	t.Setenv("AI_API_KEY", "sk-test")

	cfg, err := Load()
	if err != nil {
		t.Fatalf("expected no error, got %v", err)
	}

	if cfg.TargetChatID != -1001234567890 {
		t.Errorf("unexpected TargetChatID: %d", cfg.TargetChatID)
	}
	if cfg.HTTPPort != ":8080" {
		t.Errorf("expected default HTTPPort :8080, got %s", cfg.HTTPPort)
	}
	if cfg.AITimeout != 60*time.Second {
		t.Errorf("expected default AITimeout 60s, got %v", cfg.AITimeout)
	}
	if cfg.DataRetentionDays != 7 {
		t.Errorf("expected default DataRetentionDays 7, got %d", cfg.DataRetentionDays)
	}
}

func TestLoadValidationErrors(t *testing.T) {
	t.Setenv("TARGET_CHAT_ID", "invalid")
	t.Setenv("TELEGRAM_BOT_TOKEN", "bot-token")
	t.Setenv("AI_API_KEY", "sk-test")
	if _, err := Load(); err == nil {
		t.Fatal("expected error for invalid TARGET_CHAT_ID")
	}

	t.Setenv("TARGET_CHAT_ID", "-100123")
	t.Setenv("TELEGRAM_BOT_TOKEN", "")
	if _, err := Load(); err == nil {
		t.Fatal("expected error for missing TELEGRAM_BOT_TOKEN")
	}

	t.Setenv("TELEGRAM_BOT_TOKEN", "bot-token")
	t.Setenv("AI_API_KEY", "")
	if _, err := Load(); err == nil {
		t.Fatal("expected error for missing AI_API_KEY")
	}
}

func TestNormalizePort(t *testing.T) {
	if got := normalizePort("8080"); got != ":8080" {
		t.Errorf("expected :8080, got %s", got)
	}
	if got := normalizePort(":9090"); got != ":9090" {
		t.Errorf("expected :9090, got %s", got)
	}
	if got := normalizePort(""); got != ":8080" {
		t.Errorf("expected :8080, got %s", got)
	}
}
