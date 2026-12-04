package server

import (
	"context"
	"log/slog"
	"time"

	"github.com/gofiber/fiber/v2"
	fiberrecover "github.com/gofiber/fiber/v2/middleware/recover"

	"telegram-summarizer/internal/config"
	"telegram-summarizer/internal/metrics"
	"telegram-summarizer/internal/storage"
	"telegram-summarizer/internal/summarizer"
)

// Server wraps the Fiber HTTP server and its dependencies.
type Server struct {
	app        *fiber.App
	cfg        *config.Config
	storage    *storage.Storage
	summarizer *summarizer.Summarizer
	metrics    *metrics.Metrics
	logger     *slog.Logger
	startTime  time.Time
}

// New creates and configures the Fiber HTTP server and registers all routes.
func New(
	cfg *config.Config,
	store *storage.Storage,
	sum *summarizer.Summarizer,
	m *metrics.Metrics,
	logger *slog.Logger,
) *Server {
	app := fiber.New(fiber.Config{
		DisableStartupMessage: true,
		ReadTimeout:           10 * time.Second,
		WriteTimeout:          10 * time.Second,
	})
	app.Use(fiberrecover.New())

	s := &Server{
		app:        app,
		cfg:        cfg,
		storage:    store,
		summarizer: sum,
		metrics:    m,
		logger:     logger,
		startTime:  time.Now(),
	}

	s.registerRoutes()
	return s
}

func (s *Server) registerRoutes() {
	s.app.Get("/health", s.handleHealth)
	s.app.Post("/trigger/micro", s.handleTriggerMicro)
	s.app.Post("/trigger/final", s.handleTriggerFinal)
	s.app.Post("/webhook", s.handleWebhook)
}

// Start begins listening on the configured HTTP port.
func (s *Server) Start() error {
	s.logger.Info("HTTP server starting", "port", s.cfg.HTTPPort)
	return s.app.Listen(s.cfg.HTTPPort)
}

// Shutdown gracefully stops the HTTP server within the given context deadline.
func (s *Server) Shutdown(ctx context.Context) error {
	return s.app.ShutdownWithContext(ctx)
}
