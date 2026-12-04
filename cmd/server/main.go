package main

import (
	"context"
	"fmt"
	"log/slog"
	"os"
	"os/signal"
	"syscall"
	"time"

	tgbotapi "github.com/go-telegram-bot-api/telegram-bot-api"

	"telegram-summarizer/internal/ai"
	"telegram-summarizer/internal/config"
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

	logger.Info("Starting telegram-summarizer",
		"chat_id", cfg.TargetChatID,
		"timezone", cfg.Timezone,
		"final_summary_cron", cfg.FinalSummaryCron,
		"cleanup_cron", cfg.CleanupCron,
		"model", cfg.AIModel,
		"retention_days", cfg.DataRetentionDays)

	store, err := storage.NewStorage(cfg, logger)
	if err != nil {
		logger.Error("Failed to init storage", "err", err)
		os.Exit(1)
	}
	defer store.Close()

	bot, err := tgbotapi.NewBotAPI(cfg.TelegramToken)
	if err != nil {
		logger.Error("Failed to init telegram bot", "err", err)
		os.Exit(1)
	}
	logger.Info("Telegram bot authenticated", "username", bot.Self.UserName)

	aiClient := ai.NewClient(cfg, logger)
	sender := telegram.NewSender(bot, cfg.TargetChatID, logger)
	sum := summarizer.New(aiClient, store, sender, cfg, logger)
	m := &metrics.Metrics{}

	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()

	workers := worker.NewManager(cfg, sum, store, m, logger)
	if err := workers.Start(ctx); err != nil {
		logger.Error("Failed to start workers", "err", err)
		os.Exit(1)
	}

	srv := server.New(cfg, store, sum, m, logger)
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
		logger.Error("Server error", "err", err)
	}

	logger.Info("Initiating graceful shutdown...")
	cancel()

	shutdownCtx, shutdownCancel := context.WithTimeout(context.Background(), 10*time.Second)
	defer shutdownCancel()
	if err := srv.Shutdown(shutdownCtx); err != nil {
		logger.Error("Fiber shutdown error", "err", err)
	}

	workers.Stop()

	logger.Info("Shutdown complete",
		"messages_received", m.MessagesReceived.Load(),
		"micro_summaries", m.MicroSummaries.Load(),
		"final_summaries", m.FinalSummaries.Load(),
		"ai_calls_failed", m.AICallsFailed.Load(),
	)
}

func newLogger(level string) *slog.Logger {
	var logLevel slog.Level
	switch level {
	case "debug":
		logLevel = slog.LevelDebug
	case "warn":
		logLevel = slog.LevelWarn
	case "error":
		logLevel = slog.LevelError
	default:
		logLevel = slog.LevelInfo
	}
	return slog.New(slog.NewJSONHandler(os.Stdout, &slog.HandlerOptions{Level: logLevel}))
}
