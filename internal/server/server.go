package server

import (
	"context"
	"crypto/subtle"
	"embed"
	"log/slog"
	"strings"
	"time"

	"github.com/gofiber/fiber/v2"
	fiberrecover "github.com/gofiber/fiber/v2/middleware/recover"

	"telegram-summarizer/internal/config"
	"telegram-summarizer/internal/db"
	"telegram-summarizer/internal/metrics"
	"telegram-summarizer/internal/storage"
	"telegram-summarizer/internal/summarizer"
	"telegram-summarizer/internal/worker"
)

//go:embed views/*
var viewsFS embed.FS

// Server wraps the Fiber HTTP server and its dependencies.
type Server struct {
	app        *fiber.App
	cfg        *config.Config
	db         *db.DB
	storage    *storage.Storage
	summarizer *summarizer.Summarizer
	worker     *worker.Manager
	metrics    *metrics.Metrics
	logger     *slog.Logger
	startTime  time.Time
}

// New creates and configures the Fiber HTTP server and registers all routes.
func New(
	cfg *config.Config,
	database *db.DB,
	store *storage.Storage,
	sum *summarizer.Summarizer,
	w *worker.Manager,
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
		db:         database,
		storage:    store,
		summarizer: sum,
		worker:     w,
		metrics:    m,
		logger:     logger,
		startTime:  time.Now(),
	}

	s.registerRoutes()
	return s
}

func (s *Server) serveView(name, contentType string) fiber.Handler {
	return func(c *fiber.Ctx) error {
		data, err := viewsFS.ReadFile("views/" + name)
		if err != nil {
			return c.SendStatus(fiber.StatusNotFound)
		}
		c.Set(fiber.HeaderContentType, contentType)
		return c.Send(data)
	}
}

func (s *Server) registerRoutes() {
	s.app.Get("/", s.serveView("login.html", fiber.MIMETextHTMLCharsetUTF8))
	s.app.Get("/chats", s.serveView("chats.html", fiber.MIMETextHTMLCharsetUTF8))
	s.app.Get("/reports", s.serveView("reports.html", fiber.MIMETextHTMLCharsetUTF8))
	s.app.Get("/bots", s.serveView("bots.html", fiber.MIMETextHTMLCharsetUTF8))
	s.app.Get("/ai-providers", s.serveView("ai_providers.html", fiber.MIMETextHTMLCharsetUTF8))
	s.app.Get("/static/style.css", s.serveView("style.css", "text/css; charset=utf-8"))
	s.app.Get("/static/app.js", s.serveView("app.js", "application/javascript; charset=utf-8"))
	s.app.Get("/health", s.handleHealth)
	s.app.Post("/webhook/:bot_id", s.handleWebhook)

	// Self-service tenant registration
	s.app.Post("/api/v1/register", s.handleRegisterTenant)

	// Admin-only manual triggers
	s.app.Post("/trigger/micro", s.requireAdminAuth, s.handleTriggerMicro)
	s.app.Post("/trigger/final", s.requireAdminAuth, s.handleTriggerFinal)

	// Tenant-scoped SaaS API (PostgreSQL RLS enforced)
	api := s.app.Group("/api/v1", s.requireTenantAuth)
	api.Get("/me", s.handleGetMe)

	api.Get("/ai-providers", s.handleListAIProviders)
	api.Post("/ai-providers", s.handleCreateAIProvider)
	api.Delete("/ai-providers/:id", s.handleDeleteAIProvider)

	api.Get("/bots", s.handleListBots)
	api.Post("/bots", s.handleCreateBot)
	api.Delete("/bots/:id", s.handleDeleteBot)
	api.Get("/bots/:id/discovered-chats", s.handleListDiscoveredChats)

	api.Get("/chats", s.handleListChats)
	api.Post("/chats", s.handleCreateChat)
	api.Delete("/chats/:id", s.handleDeleteChat)

	api.Get("/reports", s.handleListReports)
}

func (s *Server) requireAdminAuth(c *fiber.Ctx) error {
	if s.cfg.AdminAPIKey == "" {
		return c.Next()
	}
	given := c.Get("X-Admin-Key")
	if subtle.ConstantTimeCompare([]byte(given), []byte(s.cfg.AdminAPIKey)) != 1 {
		return c.Status(fiber.StatusUnauthorized).JSON(fiber.Map{"error": "unauthorized"})
	}
	return c.Next()
}

func (s *Server) requireTenantAuth(c *fiber.Ctx) error {
	rawKey := strings.TrimSpace(c.Get("X-API-Key"))
	if rawKey == "" {
		auth := c.Get("Authorization")
		if strings.HasPrefix(auth, "Bearer ") {
			rawKey = strings.TrimSpace(strings.TrimPrefix(auth, "Bearer "))
		}
	}
	if rawKey == "" {
		return c.Status(fiber.StatusUnauthorized).JSON(fiber.Map{"error": "missing X-API-Key"})
	}

	tenant, err := s.db.GetTenantByAPIKey(c.Context(), rawKey)
	if err != nil {
		s.logger.Error("Tenant lookup failed", "err", err)
		return c.Status(fiber.StatusInternalServerError).JSON(fiber.Map{"error": "auth failed"})
	}
	if tenant == nil {
		return c.Status(fiber.StatusUnauthorized).JSON(fiber.Map{"error": "invalid api key"})
	}

	c.Locals("tenant_id", tenant.ID)
	c.Locals("tenant", tenant)
	return c.Next()
}

func tenantIDFromCtx(c *fiber.Ctx) string {
	v, _ := c.Locals("tenant_id").(string)
	return v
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
