package telegram

import (
	"context"
	"log/slog"
	"strings"
	"time"

	tgbotapi "github.com/go-telegram-bot-api/telegram-bot-api"
)

const maxMessageLength = 4000

// Sender sends formatted messages to a target Telegram chat.
type Sender struct {
	bot    *tgbotapi.BotAPI
	chatID int64
	logger *slog.Logger
}

// NewSender creates a new Telegram Sender.
func NewSender(bot *tgbotapi.BotAPI, chatID int64, logger *slog.Logger) *Sender {
	return &Sender{
		bot:    bot,
		chatID: chatID,
		logger: logger,
	}
}

// Send delivers text to the configured chat, splitting long messages into chunks.
func (s *Sender) Send(ctx context.Context, text string) error {
	if len(text) <= maxMessageLength {
		msg := tgbotapi.NewMessage(s.chatID, text)
		msg.ParseMode = "Markdown"
		msg.DisableWebPagePreview = true
		_, err := s.bot.Send(msg)
		return err
	}

	chunks := SplitMessage(text, maxMessageLength)
	for i, chunk := range chunks {
		if i > 0 {
			select {
			case <-ctx.Done():
				return ctx.Err()
			case <-time.After(500 * time.Millisecond):
			}
		}

		m := tgbotapi.NewMessage(s.chatID, chunk)
		m.ParseMode = "Markdown"
		m.DisableWebPagePreview = true
		if _, err := s.bot.Send(m); err != nil {
			return err
		}
	}
	return nil
}

// SplitMessage splits text into chunks of at most maxLen bytes, preferring newline boundaries.
func SplitMessage(text string, maxLen int) []string {
	if maxLen <= 0 {
		return []string{text}
	}
	var chunks []string
	for len(text) > 0 {
		if len(text) <= maxLen {
			chunks = append(chunks, text)
			break
		}
		cut := maxLen
		if idx := strings.LastIndex(text[:maxLen], "\n"); idx > 0 {
			cut = idx
		}
		chunks = append(chunks, text[:cut])
		text = text[cut:]
	}
	return chunks
}
