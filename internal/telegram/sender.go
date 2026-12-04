package telegram

import (
	"context"
	"log/slog"
	"net/url"
	"strconv"
	"strings"
	"sync"
	"time"

	tgbotapi "github.com/go-telegram-bot-api/telegram-bot-api"
)

const maxMessageLength = 4000

// SenderPool manages cached Telegram BotAPI clients for multiple bots.
type SenderPool struct {
	mu     sync.RWMutex
	bots   map[string]*tgbotapi.BotAPI
	logger *slog.Logger
}

// NewSenderPool creates a new SenderPool.
func NewSenderPool(logger *slog.Logger) *SenderPool {
	return &SenderPool{
		bots:   make(map[string]*tgbotapi.BotAPI),
		logger: logger,
	}
}

func (p *SenderPool) getBot(botID, botToken string) (*tgbotapi.BotAPI, error) {
	key := botID + "|" + botToken
	p.mu.RLock()
	if b, ok := p.bots[key]; ok {
		p.mu.RUnlock()
		return b, nil
	}
	p.mu.RUnlock()

	p.mu.Lock()
	defer p.mu.Unlock()
	if b, ok := p.bots[key]; ok {
		return b, nil
	}
	b, err := tgbotapi.NewBotAPI(botToken)
	if err != nil {
		return nil, err
	}
	p.bots[key] = b
	return b, nil
}

// Send delivers text using the specified bot token to chatID (and optional threadID), splitting long messages.
func (p *SenderPool) Send(ctx context.Context, botID, botToken string, chatID, threadID int64, text string) error {
	bot, err := p.getBot(botID, botToken)
	if err != nil {
		return err
	}
	sender := &Sender{bot: bot, chatID: chatID, logger: p.logger}
	return sender.Send(ctx, threadID, text)
}

// Sender sends formatted messages to a target Telegram chat (and optional forum thread).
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

// Send delivers text to the configured chat (and thread if threadID > 0), splitting long messages into chunks.
func (s *Sender) Send(ctx context.Context, threadID int64, text string) error {
	if len(text) <= maxMessageLength {
		return s.sendChunk(threadID, text)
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

		if err := s.sendChunk(threadID, chunk); err != nil {
			return err
		}
	}
	return nil
}

func (s *Sender) sendChunk(threadID int64, text string) error {
	if threadID > 0 {
		params := url.Values{
			"chat_id":                  {strconv.FormatInt(s.chatID, 10)},
			"message_thread_id":        {strconv.FormatInt(threadID, 10)},
			"text":                     {text},
			"parse_mode":               {"Markdown"},
			"disable_web_page_preview": {"true"},
		}
		_, err := s.bot.MakeRequest("sendMessage", params)
		return err
	}

	msg := tgbotapi.NewMessage(s.chatID, text)
	msg.ParseMode = "Markdown"
	msg.DisableWebPagePreview = true
	_, err := s.bot.Send(msg)
	return err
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
