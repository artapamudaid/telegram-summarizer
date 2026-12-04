package config

import (
	"testing"
	"time"
)

func TestLoadSuccessAndDefaults(t *testing.T) {
	t.Setenv("DATABASE_URL", "postgres://postgres:postgres@localhost:5432/summarizer?sslmode=disable")

	cfg, err := Load()
	if err != nil {
		t.Fatalf("expected no error, got %v", err)
	}

	if cfg.HTTPPort != ":8080" {
		t.Errorf("expected default HTTPPort :8080, got %s", cfg.HTTPPort)
	}
	if cfg.MicroCheckInterval != 3*time.Minute {
		t.Errorf("expected default MicroCheckInterval 3m, got %v", cfg.MicroCheckInterval)
	}
	if cfg.DataRetentionDays != 7 {
		t.Errorf("expected default DataRetentionDays 7, got %d", cfg.DataRetentionDays)
	}
	if cfg.Timezone != "Asia/Jakarta" || cfg.Location == nil {
		t.Errorf("expected default Timezone Asia/Jakarta, got %s", cfg.Timezone)
	}
	if cfg.CleanupCron != "30 0 * * *" {
		t.Errorf("expected default CleanupCron '30 0 * * *', got %q", cfg.CleanupCron)
	}
}

func TestLoadValidationErrors(t *testing.T) {
	t.Setenv("DATABASE_URL", "")
	if _, err := Load(); err == nil {
		t.Fatal("expected error for missing DATABASE_URL")
	}

	t.Setenv("DATABASE_URL", "postgres://localhost/test")
	t.Setenv("TZ", "Invalid/Timezone")
	if _, err := Load(); err == nil {
		t.Fatal("expected error for invalid TZ")
	}

	t.Setenv("TZ", "Asia/Jakarta")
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
