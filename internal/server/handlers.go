package server

import (
	"context"
	"crypto/hmac"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"fmt"
	"time"

	tgbotapi "github.com/go-telegram-bot-api/telegram-bot-api"
	"github.com/gofiber/fiber/v2"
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

func extractMessageThreadID(body []byte) int64 {
	var raw struct {
		Message *struct {
			MessageThreadID int64 `json:"message_thread_id"`
		} `json:"message"`
	}
	if err := json.Unmarshal(body, &raw); err != nil || raw.Message == nil {
		return 0
	}
	return raw.Message.MessageThreadID
}

func (s *Server) handleWebhook(c *fiber.Ctx) error {
	sig := c.Get("X-Telegram-Bot-Api-Secret-Token")
	if s.cfg.WebhookSecret != "" && !ValidateTelegramWebhook(c.Body(), s.cfg.WebhookSecret, sig) {
		s.logger.Warn("Invalid webhook signature")
		return c.SendStatus(fiber.StatusUnauthorized)
	}

	var update tgbotapi.Update
	if err := json.Unmarshal(c.Body(), &update); err != nil {
		return c.SendStatus(fiber.StatusBadRequest)
	}

	if update.Message == nil || (!update.Message.Chat.IsGroup() && !update.Message.Chat.IsSuperGroup()) {
		return c.SendStatus(fiber.StatusOK)
	}

	var threadID int64
	if len(s.cfg.TargetThreadIDs) > 0 {
		threadID = extractMessageThreadID(c.Body())
		if update.Message.Chat.ID != s.cfg.TargetChatID || !s.cfg.HasTargetThread(threadID) {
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

	formatted := fmt.Sprintf("[%s] %s: %s\n",
		time.Unix(int64(update.Message.Date), 0).Format("15:04"),
		fromName,
		text)

	wctx, cancel := context.WithTimeout(c.Context(), 2*time.Second)
	defer cancel()

	isNew, err := s.storage.PushRawMessage(wctx, update.Message.Chat.ID, threadID, update.UpdateID, formatted)
	if err != nil {
		s.logger.Error("Failed to push raw message", "err", err)
		return c.SendStatus(fiber.StatusInternalServerError)
	}
	if isNew {
		s.metrics.MessagesReceived.Add(1)
	}

	return c.SendStatus(fiber.StatusOK)
}

// ValidateTelegramWebhook verifies the HMAC-SHA256 signature of an incoming webhook payload.
func ValidateTelegramWebhook(body []byte, secret, headerSig string) bool {
	if secret == "" {
		return true
	}
	mac := hmac.New(sha256.New, []byte(secret))
	mac.Write(body)
	expected := hex.EncodeToString(mac.Sum(nil))
	return hmac.Equal([]byte(expected), []byte(headerSig))
}
