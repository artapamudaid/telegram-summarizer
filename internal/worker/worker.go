package worker

import (
	"context"
	"fmt"
	"log/slog"
	"sort"
	"strings"
	"sync"
	"time"

	"github.com/robfig/cron/v3"

	"telegram-summarizer/internal/config"
	"telegram-summarizer/internal/db"
	"telegram-summarizer/internal/metrics"
	"telegram-summarizer/internal/storage"
	"telegram-summarizer/internal/summarizer"
)

// Manager coordinates background micro-summary loops, dynamic per-chat summary schedules, and cleanup cron.
type Manager struct {
	cfg        *config.Config
	db         *db.DB
	summarizer *summarizer.Summarizer
	storage    *storage.Storage
	metrics    *metrics.Metrics
	logger     *slog.Logger

	cleanupCron *cron.Cron
	wg          sync.WaitGroup

	schedMu     sync.Mutex
	schedSig    string
	schedCancel context.CancelFunc
	schedCrons  []*cron.Cron
}

// NewManager creates a new background worker Manager.
func NewManager(
	cfg *config.Config,
	database *db.DB,
	sum *summarizer.Summarizer,
	store *storage.Storage,
	m *metrics.Metrics,
	logger *slog.Logger,
) *Manager {
	loc := cfg.Location
	if loc == nil {
		loc = time.Local
	}
	return &Manager{
		cfg:         cfg,
		db:          database,
		summarizer:  sum,
		storage:     store,
		metrics:     m,
		logger:      logger,
		cleanupCron: cron.New(cron.WithLocation(loc), cron.WithLogger(cron.DefaultLogger)),
	}
}

// Start launches the micro-summary ticker loop, dynamic per-chat schedule sync, and cleanup cron.
func (m *Manager) Start(ctx context.Context) error {
	sem := make(chan struct{}, m.cfg.MaxConcurrentAI)

	m.wg.Add(1)
	go m.runMicroSummaryLoop(ctx, sem)

	if err := m.syncSchedules(ctx); err != nil {
		m.logger.Warn("Initial schedule sync failed", "err", err)
	}

	m.wg.Add(1)
	go m.runScheduleSyncLoop(ctx)

	// Auto-delete data older than retention days across all active chats
	if _, err := m.cleanupCron.AddFunc(m.cfg.CleanupCron, func() {
		m.logger.Info("Cron: Running auto-delete cleanup")
		cronCtx, cancel := context.WithTimeout(context.Background(), 60*time.Second)
		defer cancel()
		chats, err := m.db.ListActiveResolvedChats(cronCtx)
		if err != nil {
			m.logger.Error("Auto-delete failed to list chats", "err", err)
			return
		}
		for _, rc := range chats {
			for _, threadID := range rc.Chat.ActiveThreadTargets() {
				if err := m.storage.TrimOldData(cronCtx, rc.Bot.ID, rc.Chat.ChatID, threadID, m.cfg.DataRetentionDays); err != nil {
					m.logger.Error("Auto-delete failed", "chat_id", rc.Chat.ChatID, "thread_id", threadID, "err", err)
				}
			}
		}
	}); err != nil {
		return err
	}

	m.cleanupCron.Start()
	return nil
}

// ReloadSchedules triggers an immediate resync of per-chat schedules from PostgreSQL.
func (m *Manager) ReloadSchedules(ctx context.Context) {
	if err := m.syncSchedules(ctx); err != nil {
		m.logger.Warn("Failed to reload schedules", "err", err)
	}
}

func (m *Manager) runScheduleSyncLoop(ctx context.Context) {
	defer m.wg.Done()
	ticker := time.NewTicker(1 * time.Minute)
	defer ticker.Stop()

	for {
		select {
		case <-ctx.Done():
			return
		case <-ticker.C:
			if err := m.syncSchedules(ctx); err != nil {
				m.logger.Warn("Schedule sync error", "err", err)
			}
		}
	}
}

func (m *Manager) syncSchedules(ctx context.Context) error {
	chats, err := m.db.ListActiveResolvedChats(ctx)
	if err != nil {
		return err
	}

	parts := make([]string, 0, len(chats))
	for _, rc := range chats {
		cronExpr := ""
		if rc.Chat.FinalSummaryCron != nil {
			cronExpr = *rc.Chat.FinalSummaryCron
		}
		everyH := 0
		if rc.Chat.FinalSummaryEveryHours != nil {
			everyH = *rc.Chat.FinalSummaryEveryHours
		}
		parts = append(parts, fmt.Sprintf("%s|%s|%s|%d|%s|%s",
			rc.Chat.ID, rc.Chat.Timezone, cronExpr, everyH, rc.Bot.BotToken, rc.AIProvider.APIKey))
	}
	sort.Strings(parts)
	sig := strings.Join(parts, ";")

	m.schedMu.Lock()
	defer m.schedMu.Unlock()

	if sig == m.schedSig && m.schedCancel != nil {
		return nil
	}

	m.stopDynamicSchedulesLocked()

	schedCtx, cancel := context.WithCancel(ctx)
	m.schedCancel = cancel
	m.schedSig = sig

	for _, rc := range chats {
		chatCfg := rc
		if chatCfg.Chat.FinalSummaryEveryHours != nil && *chatCfg.Chat.FinalSummaryEveryHours > 0 {
			hours := *chatCfg.Chat.FinalSummaryEveryHours
			m.wg.Add(1)
			go m.runChatIntervalLoop(schedCtx, chatCfg, time.Duration(hours)*time.Hour)
			continue
		}

		cronExpr := "59 23 * * *"
		if chatCfg.Chat.FinalSummaryCron != nil && *chatCfg.Chat.FinalSummaryCron != "" {
			cronExpr = *chatCfg.Chat.FinalSummaryCron
		}
		loc := m.cfg.Location
		if chatCfg.Chat.Timezone != "" {
			if parsed, err := time.LoadLocation(chatCfg.Chat.Timezone); err == nil {
				loc = parsed
			}
		}
		c := cron.New(cron.WithLocation(loc), cron.WithLogger(cron.DefaultLogger))
		if _, err := c.AddFunc(cronExpr, func() {
			m.executeChatFinalSummary(chatCfg)
		}); err != nil {
			m.logger.Error("Invalid cron for chat config", "chat_config_id", chatCfg.Chat.ID, "cron", cronExpr, "err", err)
			continue
		}
		c.Start()
		m.schedCrons = append(m.schedCrons, c)
	}

	m.logger.Info("Per-chat schedules synced", "active_chats", len(chats))
	return nil
}

func (m *Manager) stopDynamicSchedulesLocked() {
	if m.schedCancel != nil {
		m.schedCancel()
		m.schedCancel = nil
	}
	for _, c := range m.schedCrons {
		c.Stop()
	}
	m.schedCrons = nil
}

func (m *Manager) runChatIntervalLoop(ctx context.Context, rc db.ResolvedChat, interval time.Duration) {
	defer m.wg.Done()
	ticker := time.NewTicker(interval)
	defer ticker.Stop()

	for {
		select {
		case <-ctx.Done():
			return
		case <-ticker.C:
			m.executeChatFinalSummary(rc)
		}
	}
}

func (m *Manager) executeChatFinalSummary(rc db.ResolvedChat) {
	m.logger.Info("Starting scheduled final summary", "chat_name", rc.Chat.Name, "chat_id", rc.Chat.ChatID)
	cronCtx, cancel := context.WithTimeout(context.Background(), 5*time.Minute)
	defer cancel()
	if err := m.summarizer.RunFinalSummaryForChat(cronCtx, rc); err != nil {
		m.logger.Error("Final summary failed", "chat_name", rc.Chat.Name, "chat_id", rc.Chat.ChatID, "err", err)
		m.metrics.AICallsFailed.Add(1)
	} else {
		m.metrics.FinalSummaries.Add(1)
	}
}

func (m *Manager) runMicroSummaryLoop(ctx context.Context, sem chan struct{}) {
	defer m.wg.Done()
	ticker := time.NewTicker(m.cfg.MicroCheckInterval)
	defer ticker.Stop()

	for {
		select {
		case <-ctx.Done():
			m.logger.Info("Micro-summary worker shutting down")
			return
		case <-ticker.C:
			sem <- struct{}{}
			m.wg.Add(1)
			go func() {
				defer func() {
					<-sem
					m.wg.Done()
					if r := recover(); r != nil {
						m.logger.Error("Panic in micro-summary worker", "panic", r)
					}
				}()
				if err := m.summarizer.RunMicroSummary(ctx); err != nil {
					m.logger.Warn("Micro-summary error", "err", err)
					m.metrics.AICallsFailed.Add(1)
				} else {
					m.metrics.MicroSummaries.Add(1)
				}
			}()
		}
	}
}

// Stop halts all cron schedulers and waits for all in-flight worker goroutines to finish.
func (m *Manager) Stop() {
	m.schedMu.Lock()
	m.stopDynamicSchedulesLocked()
	m.schedMu.Unlock()

	cronCtx := m.cleanupCron.Stop()
	<-cronCtx.Done()
	m.wg.Wait()
	m.logger.Info("All workers stopped cleanly")
}
