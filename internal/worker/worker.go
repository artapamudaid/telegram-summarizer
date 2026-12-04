package worker

import (
	"context"
	"log/slog"
	"sync"
	"time"

	"github.com/robfig/cron/v3"

	"telegram-summarizer/internal/config"
	"telegram-summarizer/internal/metrics"
	"telegram-summarizer/internal/storage"
	"telegram-summarizer/internal/summarizer"
)

// Manager coordinates background ticker workers and scheduled cron jobs.
type Manager struct {
	cfg        *config.Config
	summarizer *summarizer.Summarizer
	storage    *storage.Storage
	metrics    *metrics.Metrics
	logger     *slog.Logger

	cronJob *cron.Cron
	wg      sync.WaitGroup
}

// NewManager creates a new background worker Manager.
func NewManager(
	cfg *config.Config,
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
		cfg:        cfg,
		summarizer: sum,
		storage:    store,
		metrics:    m,
		logger:     logger,
		cronJob:    cron.New(cron.WithLocation(loc), cron.WithLogger(cron.DefaultLogger)),
	}
}

// Start launches the micro-summary ticker loop and schedules daily cron jobs.
func (m *Manager) Start(ctx context.Context) error {
	sem := make(chan struct{}, m.cfg.MaxConcurrentAI)

	m.wg.Add(1)
	go m.runMicroSummaryLoop(ctx, sem)

	if m.cfg.FinalSummaryEveryHours > 0 {
		m.wg.Add(1)
		go m.runFinalSummaryLoop(ctx)
	} else {
		// Final daily summary schedule from env
		if _, err := m.cronJob.AddFunc(m.cfg.FinalSummaryCron, func() {
			m.executeFinalSummary()
		}); err != nil {
			return err
		}
	}

	// Auto-delete data older than retention days schedule from env
	if _, err := m.cronJob.AddFunc(m.cfg.CleanupCron, func() {
		m.logger.Info("Cron: Running auto-delete cleanup")
		cronCtx, cancel := context.WithTimeout(context.Background(), 30*time.Second)
		defer cancel()
		for _, threadID := range m.cfg.ActiveThreadTargets() {
			if err := m.storage.TrimOldData(cronCtx, m.cfg.TargetChatID, threadID, m.cfg.DataRetentionDays); err != nil {
				m.logger.Error("Auto-delete failed", "thread_id", threadID, "err", err)
			}
		}
	}); err != nil {
		return err
	}

	m.cronJob.Start()
	return nil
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

func (m *Manager) executeFinalSummary() {
	m.logger.Info("Starting final summary")
	cronCtx, cancel := context.WithTimeout(context.Background(), 5*time.Minute)
	defer cancel()
	if err := m.summarizer.RunFinalSummary(cronCtx); err != nil {
		m.logger.Error("Final summary failed", "err", err)
		m.metrics.AICallsFailed.Add(1)
	} else {
		m.metrics.FinalSummaries.Add(1)
	}
}

func (m *Manager) runFinalSummaryLoop(ctx context.Context) {
	defer m.wg.Done()
	interval := time.Duration(m.cfg.FinalSummaryEveryHours) * time.Hour
	ticker := time.NewTicker(interval)
	defer ticker.Stop()

	for {
		select {
		case <-ctx.Done():
			m.logger.Info("Final summary interval worker shutting down")
			return
		case <-ticker.C:
			m.executeFinalSummary()
		}
	}
}

// Stop halts the cron scheduler and waits for all in-flight worker goroutines to finish.
func (m *Manager) Stop() {
	cronCtx := m.cronJob.Stop()
	<-cronCtx.Done()
	m.wg.Wait()
}
