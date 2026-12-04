package server

import (
	"context"
	"crypto/hmac"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"fmt"
	"strings"
	"time"

	tgbotapi "github.com/go-telegram-bot-api/telegram-bot-api"
	"github.com/gofiber/fiber/v2"
	"github.com/google/uuid"
	"github.com/robfig/cron/v3"

	"telegram-summarizer/internal/db"
)

func (s *Server) handleHealth(c *fiber.Ctx) error {
	pingCtx, cancel := context.WithTimeout(c.Context(), 2*time.Second)
	defer cancel()

	if err := s.storage.Ping(pingCtx); err != nil {
		return c.Status(fiber.StatusServiceUnavailable).JSON(fiber.Map{
			"status": "unhealthy",
			"redis":  err.Error(),
		})
	}
	if err := s.db.Ping(pingCtx); err != nil {
		return c.Status(fiber.StatusServiceUnavailable).JSON(fiber.Map{
			"status":   "unhealthy",
			"postgres": err.Error(),
		})
	}

	return c.JSON(fiber.Map{
		"status": "healthy",
		"metrics": fiber.Map{
			"messages_received": s.metrics.MessagesReceived.Load(),
			"micro_summaries":   s.metrics.MicroSummaries.Load(),
			"final_summaries":   s.metrics.FinalSummaries.Load(),
			"ai_calls_failed":   s.metrics.AICallsFailed.Load(),
		},
		"uptime": time.Since(s.startTime).String(),
	})
}

func (s *Server) handleTriggerMicro(c *fiber.Ctx) error {
	go func() {
		ctx, cancel := context.WithTimeout(context.Background(), 2*time.Minute)
		defer cancel()
		if err := s.summarizer.RunMicroSummary(ctx); err != nil {
			s.logger.Error("Manual micro trigger failed", "err", err)
		}
	}()
	return c.JSON(fiber.Map{"status": "triggered"})
}

func (s *Server) handleTriggerFinal(c *fiber.Ctx) error {
	go func() {
		ctx, cancel := context.WithTimeout(context.Background(), 5*time.Minute)
		defer cancel()
		if err := s.summarizer.RunFinalSummary(ctx); err != nil {
			s.logger.Error("Manual final trigger failed", "err", err)
		}
	}()
	return c.JSON(fiber.Map{"status": "triggered"})
}

type updateMeta struct {
	ChatID           int64
	ChatTitle        string
	ChatType         string
	ThreadID         int64
	ThreadName       string
	IsRealThreadName bool
}

func extractUpdateMeta(body []byte) updateMeta {
	var raw struct {
		Message *struct {
			Chat struct {
				ID    int64  `json:"id"`
				Title string `json:"title"`
				Type  string `json:"type"`
			} `json:"chat"`
			MessageThreadID   int64 `json:"message_thread_id"`
			ForumTopicCreated *struct {
				Name string `json:"name"`
			} `json:"forum_topic_created"`
			ForumTopicEdited *struct {
				Name string `json:"name"`
			} `json:"forum_topic_edited"`
			ReplyToMessage *struct {
				ForumTopicCreated *struct {
					Name string `json:"name"`
				} `json:"forum_topic_created"`
			} `json:"reply_to_message"`
		} `json:"message"`
		MyChatMember *struct {
			Chat struct {
				ID    int64  `json:"id"`
				Title string `json:"title"`
				Type  string `json:"type"`
			} `json:"chat"`
		} `json:"my_chat_member"`
	}
	if err := json.Unmarshal(body, &raw); err != nil {
		return updateMeta{}
	}

	var meta updateMeta
	if raw.Message != nil {
		meta.ChatID = raw.Message.Chat.ID
		meta.ChatTitle = raw.Message.Chat.Title
		meta.ChatType = raw.Message.Chat.Type
		meta.ThreadID = raw.Message.MessageThreadID
		if raw.Message.ForumTopicCreated != nil && raw.Message.ForumTopicCreated.Name != "" {
			meta.ThreadName = raw.Message.ForumTopicCreated.Name
			meta.IsRealThreadName = true
		} else if raw.Message.ForumTopicEdited != nil && raw.Message.ForumTopicEdited.Name != "" {
			meta.ThreadName = raw.Message.ForumTopicEdited.Name
			meta.IsRealThreadName = true
		} else if raw.Message.ReplyToMessage != nil && raw.Message.ReplyToMessage.ForumTopicCreated != nil && raw.Message.ReplyToMessage.ForumTopicCreated.Name != "" {
			meta.ThreadName = raw.Message.ReplyToMessage.ForumTopicCreated.Name
			meta.IsRealThreadName = true
		}
		return meta
	}

	if raw.MyChatMember != nil {
		meta.ChatID = raw.MyChatMember.Chat.ID
		meta.ChatTitle = raw.MyChatMember.Chat.Title
		meta.ChatType = raw.MyChatMember.Chat.Type
	}
	return meta
}

func (s *Server) handleWebhook(c *fiber.Ctx) error {
	botID := c.Params("bot_id")
	if _, err := uuid.Parse(botID); err != nil {
		return c.SendStatus(fiber.StatusBadRequest)
	}

	rctx, cancel := context.WithTimeout(c.Context(), 3*time.Second)
	defer cancel()

	bot, err := s.db.GetBot(rctx, botID)
	if err != nil {
		s.logger.Error("Failed to lookup bot", "bot_id", botID, "err", err)
		return c.SendStatus(fiber.StatusInternalServerError)
	}
	if bot == nil || !bot.IsActive {
		return c.SendStatus(fiber.StatusNotFound)
	}

	sig := c.Get("X-Telegram-Bot-Api-Secret-Token")
	if bot.WebhookSecret != "" && !ValidateTelegramWebhook(c.Body(), bot.WebhookSecret, sig) {
		s.logger.Warn("Invalid webhook signature", "bot_id", botID)
		return c.SendStatus(fiber.StatusUnauthorized)
	}

	meta := extractUpdateMeta(c.Body())
	if meta.ChatID != 0 && (meta.ChatType == "group" || meta.ChatType == "supergroup") {
		if err := s.db.UpsertDiscoveredChat(rctx, bot.TenantID, bot.ID, meta.ChatID, meta.ChatTitle, meta.ChatType); err != nil {
			s.logger.Warn("Failed to upsert discovered chat", "err", err)
		}
		if meta.ThreadID > 0 {
			if err := s.db.UpsertDiscoveredThread(rctx, bot.TenantID, bot.ID, meta.ChatID, meta.ThreadID, meta.ThreadName, meta.IsRealThreadName); err != nil {
				s.logger.Warn("Failed to upsert discovered thread", "err", err)
			}
		}
	}

	var update tgbotapi.Update
	if err := json.Unmarshal(c.Body(), &update); err != nil {
		return c.SendStatus(fiber.StatusBadRequest)
	}

	if update.Message == nil || (!update.Message.Chat.IsGroup() && !update.Message.Chat.IsSuperGroup()) {
		return c.SendStatus(fiber.StatusOK)
	}

	rc, err := s.db.GetActiveResolvedChatByBotAndChatID(rctx, botID, update.Message.Chat.ID)
	if err != nil {
		s.logger.Error("Failed to lookup chat config", "bot_id", botID, "chat_id", update.Message.Chat.ID, "err", err)
		return c.SendStatus(fiber.StatusInternalServerError)
	}
	if rc == nil {
		return c.SendStatus(fiber.StatusOK)
	}

	var threadID int64
	if len(rc.Chat.ThreadIDs) > 0 {
		threadID = meta.ThreadID
		if !rc.Chat.HasThread(threadID) {
			return c.SendStatus(fiber.StatusOK)
		}
	}

	text := update.Message.Text
	if text == "" {
		text = update.Message.Caption
	}
	if text == "" {
		return c.SendStatus(fiber.StatusOK)
	}

	fromName := "Unknown"
	if update.Message.From != nil && update.Message.From.FirstName != "" {
		fromName = update.Message.From.FirstName
	}

	loc := time.Local
	if rc.Chat.Timezone != "" {
		if parsed, err := time.LoadLocation(rc.Chat.Timezone); err == nil {
			loc = parsed
		}
	}
	formatted := fmt.Sprintf("[%s] %s: %s\n",
		time.Unix(int64(update.Message.Date), 0).In(loc).Format("15:04"),
		fromName,
		text)

	isNew, err := s.storage.PushRawMessage(rctx, botID, update.Message.Chat.ID, threadID, update.UpdateID, formatted)
	if err != nil {
		s.logger.Error("Failed to push raw message", "bot_id", botID, "chat_id", update.Message.Chat.ID, "err", err)
		return c.SendStatus(fiber.StatusInternalServerError)
	}
	if isNew {
		s.metrics.MessagesReceived.Add(1)
	}

	return c.SendStatus(fiber.StatusOK)
}

// --- Tenant Registration & Profile ---

func (s *Server) handleRegisterTenant(c *fiber.Ctx) error {
	var req struct {
		Name  string `json:"name"`
		Email string `json:"email"`
	}
	if err := c.BodyParser(&req); err != nil {
		return c.Status(fiber.StatusBadRequest).JSON(fiber.Map{"error": "invalid json"})
	}
	req.Name = strings.TrimSpace(req.Name)
	req.Email = strings.TrimSpace(strings.ToLower(req.Email))
	if req.Name == "" || req.Email == "" || !strings.Contains(req.Email, "@") {
		return c.Status(fiber.StatusBadRequest).JSON(fiber.Map{"error": "nama dan email valid wajib diisi"})
	}

	tenant, rawKey, err := s.db.CreateTenant(c.Context(), req.Name, req.Email)
	if err != nil {
		return c.Status(fiber.StatusBadRequest).JSON(fiber.Map{"error": "gagal mendaftar (email mungkin sudah terdaftar)"})
	}
	return c.Status(fiber.StatusCreated).JSON(fiber.Map{
		"data":    tenant,
		"api_key": rawKey,
	})
}

func (s *Server) handleGetMe(c *fiber.Ctx) error {
	return c.JSON(fiber.Map{"data": c.Locals("tenant")})
}

// --- Tenant-Scoped CRUD Endpoints (PostgreSQL RLS) ---

func (s *Server) handleListAIProviders(c *fiber.Ctx) error {
	items, err := s.db.ListAIProviders(c.Context(), tenantIDFromCtx(c))
	if err != nil {
		return c.Status(fiber.StatusInternalServerError).JSON(fiber.Map{"error": err.Error()})
	}
	return c.JSON(fiber.Map{"data": items})
}

func (s *Server) handleCreateAIProvider(c *fiber.Ctx) error {
	var req struct {
		Name           string  `json:"name"`
		APIURL         string  `json:"api_url"`
		APIKey         string  `json:"api_key"`
		Model          string  `json:"model"`
		TimeoutSeconds int     `json:"timeout_seconds"`
		RateLimitRPS   float64 `json:"rate_limit_rps"`
		RateLimitBurst int     `json:"rate_limit_burst"`
		IsActive       *bool   `json:"is_active"`
	}
	if err := c.BodyParser(&req); err != nil {
		return c.Status(fiber.StatusBadRequest).JSON(fiber.Map{"error": "invalid json"})
	}
	if req.Name == "" || req.APIKey == "" {
		return c.Status(fiber.StatusBadRequest).JSON(fiber.Map{"error": "name and api_key are required"})
	}
	if req.APIURL == "" {
		req.APIURL = "https://api.openai.com/v1/chat/completions"
	}
	if req.Model == "" {
		req.Model = "gpt-4o-mini"
	}
	if req.TimeoutSeconds <= 0 {
		req.TimeoutSeconds = 60
	}
	if req.RateLimitRPS <= 0 {
		req.RateLimitRPS = 2
	}
	if req.RateLimitBurst <= 0 {
		req.RateLimitBurst = 5
	}
	active := true
	if req.IsActive != nil {
		active = *req.IsActive
	}

	created, err := s.db.CreateAIProvider(c.Context(), tenantIDFromCtx(c), db.AIProvider{
		Name:           req.Name,
		APIURL:         req.APIURL,
		APIKey:         req.APIKey,
		Model:          req.Model,
		TimeoutSeconds: req.TimeoutSeconds,
		RateLimitRPS:   req.RateLimitRPS,
		RateLimitBurst: req.RateLimitBurst,
		IsActive:       active,
	})
	if err != nil {
		return c.Status(fiber.StatusBadRequest).JSON(fiber.Map{"error": err.Error()})
	}
	return c.Status(fiber.StatusCreated).JSON(fiber.Map{"data": created})
}

func (s *Server) handleDeleteAIProvider(c *fiber.Ctx) error {
	if err := s.db.DeleteAIProvider(c.Context(), tenantIDFromCtx(c), c.Params("id")); err != nil {
		return c.Status(fiber.StatusBadRequest).JSON(fiber.Map{"error": err.Error()})
	}
	return c.SendStatus(fiber.StatusNoContent)
}

func (s *Server) handleListBots(c *fiber.Ctx) error {
	items, err := s.db.ListBots(c.Context(), tenantIDFromCtx(c))
	if err != nil {
		return c.Status(fiber.StatusInternalServerError).JSON(fiber.Map{"error": err.Error()})
	}
	return c.JSON(fiber.Map{"data": items})
}

func (s *Server) handleCreateBot(c *fiber.Ctx) error {
	var req struct {
		Name          string `json:"name"`
		BotToken      string `json:"bot_token"`
		WebhookSecret string `json:"webhook_secret"`
		BotUsername   string `json:"bot_username"`
		IsActive      *bool  `json:"is_active"`
	}
	if err := c.BodyParser(&req); err != nil {
		return c.Status(fiber.StatusBadRequest).JSON(fiber.Map{"error": "invalid json"})
	}
	if req.Name == "" || req.BotToken == "" {
		return c.Status(fiber.StatusBadRequest).JSON(fiber.Map{"error": "name and bot_token are required"})
	}
	active := true
	if req.IsActive != nil {
		active = *req.IsActive
	}

	created, err := s.db.CreateBot(c.Context(), tenantIDFromCtx(c), db.TelegramBot{
		Name:          req.Name,
		BotToken:      req.BotToken,
		WebhookSecret: req.WebhookSecret,
		BotUsername:   req.BotUsername,
		IsActive:      active,
	})
	if err != nil {
		return c.Status(fiber.StatusBadRequest).JSON(fiber.Map{"error": err.Error()})
	}
	return c.Status(fiber.StatusCreated).JSON(fiber.Map{
		"data":        created,
		"webhook_url": fmt.Sprintf("/webhook/%s", created.ID),
	})
}

func (s *Server) handleDeleteBot(c *fiber.Ctx) error {
	if err := s.db.DeleteBot(c.Context(), tenantIDFromCtx(c), c.Params("id")); err != nil {
		return c.Status(fiber.StatusBadRequest).JSON(fiber.Map{"error": err.Error()})
	}
	return c.SendStatus(fiber.StatusNoContent)
}

func (s *Server) handleListDiscoveredChats(c *fiber.Ctx) error {
	botID := c.Params("id")
	if _, err := uuid.Parse(botID); err != nil {
		return c.Status(fiber.StatusBadRequest).JSON(fiber.Map{"error": "invalid bot id"})
	}
	items, err := s.db.ListDiscoveredChats(c.Context(), tenantIDFromCtx(c), botID)
	if err != nil {
		return c.Status(fiber.StatusInternalServerError).JSON(fiber.Map{"error": err.Error()})
	}
	return c.JSON(fiber.Map{"data": items})
}

func (s *Server) handleListChats(c *fiber.Ctx) error {
	items, err := s.db.ListChats(c.Context(), tenantIDFromCtx(c))
	if err != nil {
		return c.Status(fiber.StatusInternalServerError).JSON(fiber.Map{"error": err.Error()})
	}
	return c.JSON(fiber.Map{"data": items})
}

func (s *Server) handleCreateChat(c *fiber.Ctx) error {
	var req struct {
		Name                   string  `json:"name"`
		BotID                  string  `json:"bot_id"`
		AIProviderID           string  `json:"ai_provider_id"`
		ChatID                 int64   `json:"chat_id"`
		ThreadIDs              []int64 `json:"thread_ids"`
		Timezone               string  `json:"timezone"`
		MicroChunkSize         int     `json:"micro_chunk_size"`
		FinalSummaryCron       *string `json:"final_summary_cron"`
		FinalSummaryEveryHours *int    `json:"final_summary_every_hours"`
		IsActive               *bool   `json:"is_active"`
	}
	if err := c.BodyParser(&req); err != nil {
		return c.Status(fiber.StatusBadRequest).JSON(fiber.Map{"error": "invalid json"})
	}
	if req.BotID == "" || req.AIProviderID == "" || req.ChatID == 0 {
		return c.Status(fiber.StatusBadRequest).JSON(fiber.Map{"error": "bot_id, ai_provider_id, and chat_id are required"})
	}
	if req.Timezone == "" {
		req.Timezone = "Asia/Jakarta"
	}
	if _, err := time.LoadLocation(req.Timezone); err != nil {
		return c.Status(fiber.StatusBadRequest).JSON(fiber.Map{"error": "invalid timezone"})
	}
	if req.MicroChunkSize <= 0 {
		req.MicroChunkSize = 30
	}
	if req.FinalSummaryCron != nil && *req.FinalSummaryCron != "" && req.FinalSummaryEveryHours != nil {
		return c.Status(fiber.StatusBadRequest).JSON(fiber.Map{"error": "final_summary_cron and final_summary_every_hours cannot both be set"})
	}
	if req.FinalSummaryCron != nil && *req.FinalSummaryCron != "" {
		if _, err := cron.ParseStandard(*req.FinalSummaryCron); err != nil {
			return c.Status(fiber.StatusBadRequest).JSON(fiber.Map{"error": "invalid final_summary_cron"})
		}
	} else if req.FinalSummaryEveryHours == nil {
		defaultCron := "59 23 * * *"
		req.FinalSummaryCron = &defaultCron
	} else if *req.FinalSummaryEveryHours <= 0 {
		return c.Status(fiber.StatusBadRequest).JSON(fiber.Map{"error": "final_summary_every_hours must be > 0"})
	}

	active := true
	if req.IsActive != nil {
		active = *req.IsActive
	}

	created, err := s.db.CreateChat(c.Context(), tenantIDFromCtx(c), db.ChatConfig{
		Name:                   req.Name,
		BotID:                  req.BotID,
		AIProviderID:           req.AIProviderID,
		ChatID:                 req.ChatID,
		ThreadIDs:              req.ThreadIDs,
		Timezone:               req.Timezone,
		MicroChunkSize:         req.MicroChunkSize,
		FinalSummaryCron:       req.FinalSummaryCron,
		FinalSummaryEveryHours: req.FinalSummaryEveryHours,
		IsActive:               active,
	})
	if err != nil {
		return c.Status(fiber.StatusBadRequest).JSON(fiber.Map{"error": err.Error()})
	}

	if s.worker != nil {
		go s.worker.ReloadSchedules(context.Background())
	}
	return c.Status(fiber.StatusCreated).JSON(fiber.Map{"data": created})
}

func (s *Server) handleDeleteChat(c *fiber.Ctx) error {
	if err := s.db.DeleteChat(c.Context(), tenantIDFromCtx(c), c.Params("id")); err != nil {
		return c.Status(fiber.StatusBadRequest).JSON(fiber.Map{"error": err.Error()})
	}
	if s.worker != nil {
		go s.worker.ReloadSchedules(context.Background())
	}
	return c.SendStatus(fiber.StatusNoContent)
}

func (s *Server) handleListReports(c *fiber.Ctx) error {
	chatConfigID := strings.TrimSpace(c.Query("chat_config_id"))
	if chatConfigID != "" {
		if _, err := uuid.Parse(chatConfigID); err != nil {
			return c.Status(fiber.StatusBadRequest).JSON(fiber.Map{"error": "invalid chat_config_id"})
		}
	}
	limit := c.QueryInt("limit", 50)
	items, err := s.db.ListSummaryReports(c.Context(), tenantIDFromCtx(c), chatConfigID, limit)
	if err != nil {
		return c.Status(fiber.StatusInternalServerError).JSON(fiber.Map{"error": err.Error()})
	}
	return c.JSON(fiber.Map{"data": items})
}

// ValidateTelegramWebhook verifies the HMAC-SHA256 signature of an incoming webhook payload.
func ValidateTelegramWebhook(body []byte, secret, signature string) bool {
	if secret == "" {
		return true
	}
	mac := hmac.New(sha256.New, []byte(secret))
	mac.Write(body)
	expected := hex.EncodeToString(mac.Sum(nil))
	return hmac.Equal([]byte(expected), []byte(signature))
}
