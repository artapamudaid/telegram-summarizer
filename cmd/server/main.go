package main

import (
	"context"
	"fmt"
	"log/slog"
	"os"
	"os/signal"
	"strings"
	"syscall"
	"time"

	"telegram-summarizer/internal/ai"
	"telegram-summarizer/internal/config"
	"telegram-summarizer/internal/db"
	"telegram-summarizer/internal/metrics"
	"telegram-summarizer/internal/server"
	"telegram-summarizer/internal/storage"
	"telegram-summarizer/internal/summarizer"
	"telegram-summarizer/internal/telegram"
	"telegram-summarizer/internal/worker"
)

func main() {
	cfg, err := config.Load()
	if err != nil {
		fmt.Fprintf(os.Stderr, "Config error: %v\n", err)
		os.Exit(1)
	}

	if cfg.Location != nil {
		time.Local = cfg.Location
	}

	logger := newLogger(cfg.LogLevel)
	slog.SetDefault(logger)

	logger.Info("Starting telegram-summarizer (multi-bot/multi-group/multi-ai)",
		"timezone", cfg.Timezone,
		"cleanup_cron", cfg.CleanupCron,
		"retention_days", cfg.DataRetentionDays)

	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()

	database, err := db.New(ctx, cfg.DatabaseURL)
	if err != nil {
		logger.Error("Failed to connect to PostgreSQL", "err", err)
		os.Exit(1)
	}
	defer database.Close()

	if err := database.EnsureSchema(ctx); err != nil {
		logger.Error("Failed to ensure PostgreSQL schema", "err", err)
		os.Exit(1)
	}

	store, err := storage.NewStorage(cfg, logger)
	if err != nil {
		logger.Error("Failed to init Redis storage", "err", err)
		os.Exit(1)
	}
	defer store.Close()

	aiPool := ai.NewClientPool(logger)
	senderPool := telegram.NewSenderPool(logger)
	sum := summarizer.New(database, aiPool, store, senderPool, logger)
	m := &metrics.Metrics{}

	workers := worker.NewManager(cfg, database, sum, store, m, logger)
	if err := workers.Start(ctx); err != nil {
		logger.Error("Failed to start workers", "err", err)
		os.Exit(1)
	}

	srv := server.New(cfg, database, store, sum, workers, m, logger)
	errCh := make(chan error, 1)
	go func() {
		if err := srv.Start(); err != nil {
			errCh <- err
		}
	}()

	sigCh := make(chan os.Signal, 1)
	signal.Notify(sigCh, syscall.SIGINT, syscall.SIGTERM)

	select {
	case sig := <-sigCh:
		logger.Info("Shutdown signal received", "signal", sig)
	case err := <-errCh:
		logger.Error("HTTP server error", "err", err)
	}

	cancel()

	shutdownCtx, shutdownCancel := context.WithTimeout(context.Background(), 30*time.Second)
	defer shutdownCancel()

	if err := srv.Shutdown(shutdownCtx); err != nil {
		logger.Error("HTTP server shutdown error", "err", err)
	}
	workers.Stop()

	logger.Info("Shutdown complete")
}

func newLogger(level string) *slog.Logger {
	var lvl slog.Level
	switch strings.ToLower(level) {
	case "debug":
		lvl = slog.LevelDebug
	case "warn":
		lvl = slog.LevelWarn
	case "error":
		lvl = slog.LevelError
	default:
		lvl = slog.LevelInfo
	}
	return slog.New(slog.NewJSONHandler(os.Stdout, &slog.HandlerOptions{Level: lvl}))
}
