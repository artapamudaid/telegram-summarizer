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
	if len(cfg.TargetThreadIDs) != 0 {
		t.Errorf("expected default TargetThreadIDs empty, got %v", cfg.TargetThreadIDs)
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
	if cfg.Timezone != "Asia/Jakarta" || cfg.Location == nil {
		t.Errorf("expected default Timezone Asia/Jakarta, got %s", cfg.Timezone)
	}
	if cfg.FinalSummaryCron != "59 23 * * *" {
		t.Errorf("expected default FinalSummaryCron '59 23 * * *', got %q", cfg.FinalSummaryCron)
	}
	if cfg.FinalSummaryEveryHours != 0 {
		t.Errorf("expected default FinalSummaryEveryHours 0, got %d", cfg.FinalSummaryEveryHours)
	}
	if cfg.CleanupCron != "30 0 * * *" {
		t.Errorf("expected default CleanupCron '30 0 * * *', got %q", cfg.CleanupCron)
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

	t.Setenv("AI_API_KEY", "sk-test")
	t.Setenv("TARGET_THREAD_IDS", "42, 99, 42, 105")
	cfg, err := Load()
	if err != nil {
		t.Fatalf("expected valid TARGET_THREAD_IDS to pass, got %v", err)
	}
	if len(cfg.TargetThreadIDs) != 3 || cfg.TargetThreadIDs[0] != 42 || cfg.TargetThreadIDs[1] != 99 || cfg.TargetThreadIDs[2] != 105 {
		t.Errorf("unexpected TargetThreadIDs: %v", cfg.TargetThreadIDs)
	}
	if !cfg.HasTargetThread(99) || cfg.HasTargetThread(123) {
		t.Errorf("HasTargetThread check failed")
	}

	t.Setenv("TARGET_THREAD_IDS", "42,invalid")
	if _, err := Load(); err == nil {
		t.Fatal("expected error for invalid TARGET_THREAD_IDS")
	}

	t.Setenv("TARGET_THREAD_IDS", "42")
	t.Setenv("TZ", "Invalid/Timezone")
	if _, err := Load(); err == nil {
		t.Fatal("expected error for invalid TZ")
	}

	t.Setenv("TZ", "Asia/Jakarta")
	t.Setenv("FINAL_SUMMARY_CRON", "not-a-cron")
	if _, err := Load(); err == nil {
		t.Fatal("expected error for invalid FINAL_SUMMARY_CRON")
	}

	t.Setenv("FINAL_SUMMARY_CRON", "0 21 * * *")
	t.Setenv("FINAL_SUMMARY_EVERY_HOURS", "4")
	if _, err := Load(); err == nil {
		t.Fatal("expected error when both FINAL_SUMMARY_CRON and FINAL_SUMMARY_EVERY_HOURS are set")
	}

	t.Setenv("FINAL_SUMMARY_CRON", "")
	t.Setenv("FINAL_SUMMARY_EVERY_HOURS", "0")
	if _, err := Load(); err == nil {
		t.Fatal("expected error for FINAL_SUMMARY_EVERY_HOURS <= 0")
	}

	t.Setenv("FINAL_SUMMARY_EVERY_HOURS", "4")
	cfg2, err := Load()
	if err != nil {
		t.Fatalf("expected valid FINAL_SUMMARY_EVERY_HOURS to pass, got %v", err)
	}
	if cfg2.FinalSummaryEveryHours != 4 || cfg2.FinalSummaryCron != "" {
		t.Errorf("unexpected interval config: hours=%d cron=%q", cfg2.FinalSummaryEveryHours, cfg2.FinalSummaryCron)
	}

	t.Setenv("FINAL_SUMMARY_EVERY_HOURS", "")
	t.Setenv("FINAL_SUMMARY_CRON", "0 21 * * *")
	t.Setenv("CLEANUP_CRON", "not-a-cron")
	if _, err := Load(); err == nil {
		t.Fatal("expected error for invalid CLEANUP_CRON")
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
