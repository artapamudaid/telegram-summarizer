package summarizer

import (
	"context"
	"fmt"
	"log/slog"
	"strings"
	"time"

	"telegram-summarizer/internal/ai"
	"telegram-summarizer/internal/db"
	"telegram-summarizer/internal/storage"
	"telegram-summarizer/internal/telegram"
)

// Summarizer orchestrates micro-summaries and final reports across multiple bots, groups, threads, and AI providers.
type Summarizer struct {
	db         *db.DB
	aiPool     *ai.ClientPool
	storage    *storage.Storage
	senderPool *telegram.SenderPool
	logger     *slog.Logger
}

// New creates a new Summarizer.
func New(
	database *db.DB,
	aiPool *ai.ClientPool,
	store *storage.Storage,
	senderPool *telegram.SenderPool,
	logger *slog.Logger,
) *Summarizer {
	return &Summarizer{
		db:         database,
		aiPool:     aiPool,
		storage:    store,
		senderPool: senderPool,
		logger:     logger,
	}
}

func toProviderConfig(p db.AIProvider) ai.ProviderConfig {
	return ai.ProviderConfig{
		ID:             p.ID,
		APIURL:         p.APIURL,
		APIKey:         p.APIKey,
		Model:          p.Model,
		Timeout:        time.Duration(p.TimeoutSeconds) * time.Second,
		RateLimitRPS:   p.RateLimitRPS,
		RateLimitBurst: p.RateLimitBurst,
	}
}

// RunMicroSummary summarizes pending raw messages for all active chat configs that reached their chunk threshold.
func (s *Summarizer) RunMicroSummary(ctx context.Context) error {
	chats, err := s.db.ListActiveResolvedChats(ctx)
	if err != nil {
		return err
	}
	for _, rc := range chats {
		for _, threadID := range rc.Chat.ActiveThreadTargets() {
			if err := s.runMicroBatch(ctx, rc, threadID, int64(rc.Chat.MicroChunkSize)); err != nil {
				s.logger.Error("Micro-summary failed for chat",
					"chat_config_id", rc.Chat.ID, "chat_id", rc.Chat.ChatID, "thread_id", threadID, "err", err)
			}
		}
	}
	return nil
}

func (s *Summarizer) runMicroBatch(ctx context.Context, rc db.ResolvedChat, threadID, minMessages int64) error {
	count, err := s.storage.RawCount(ctx, rc.Bot.ID, rc.Chat.ChatID, threadID)
	if err != nil {
		return err
	}
	if count < minMessages {
		return nil
	}

	s.logger.Info("Starting micro-summary",
		"chat_name", rc.Chat.Name, "chat_id", rc.Chat.ChatID, "thread_id", threadID, "pending_messages", count)

	batchSize := int64(rc.Chat.MicroChunkSize)
	if batchSize <= 0 {
		batchSize = 30
	}
	if count < batchSize {
		batchSize = count
	}
	msgs, err := s.storage.PeekAndClaimRaw(ctx, rc.Bot.ID, rc.Chat.ChatID, threadID, batchSize)
	if err != nil || len(msgs) == 0 {
		return err
	}

	var sb strings.Builder
	ids := make([]string, 0, len(msgs))
	for _, m := range msgs {
		if msg, ok := m.Values["msg"].(string); ok {
			sb.WriteString(msg)
			sb.WriteString("\n")
		}
		ids = append(ids, m.ID)
	}

	prompt := fmt.Sprintf(`Kamu adalah AI pencatat notulensi profesional. Berikut potongan percakapan grup Telegram:

%s

Tugas:
1. Identifikasi TOPIK UTAMA dari percakapan ini.
2. Buat ringkasan sangat padat (maksimal 3 kalimat) tentang apa yang dibahas/disepakati.
3. Output HANYA dalam format persis:
TOPIK: [Nama Topik]
RINGKASAN: [Teks ringkasan]`, sb.String())

	aiClient := s.aiPool.Get(toProviderConfig(rc.AIProvider))
	summary, err := aiClient.Call(ctx, prompt)
	if err != nil {
		return fmt.Errorf("ai call failed: %w", err)
	}

	if err := s.storage.PushMicroSummary(ctx, rc.Bot.ID, rc.Chat.ChatID, threadID, summary); err != nil {
		return err
	}

	if err := s.storage.DeleteRawByID(ctx, rc.Bot.ID, rc.Chat.ChatID, threadID, ids); err != nil {
		s.logger.Error("Failed to delete processed raw messages",
			"chat_id", rc.Chat.ChatID, "thread_id", threadID, "err", err)
	}

	s.logger.Info("Micro-summary completed",
		"chat_name", rc.Chat.Name, "chat_id", rc.Chat.ChatID, "thread_id", threadID, "processed", len(msgs))
	return nil
}

// RunFinalSummary aggregates micro-summaries for all active chat configs.
func (s *Summarizer) RunFinalSummary(ctx context.Context) error {
	chats, err := s.db.ListActiveResolvedChats(ctx)
	if err != nil {
		return err
	}
	for _, rc := range chats {
		if err := s.RunFinalSummaryForChat(ctx, rc); err != nil {
			s.logger.Error("Final summary failed for chat",
				"chat_config_id", rc.Chat.ID, "chat_id", rc.Chat.ChatID, "err", err)
		}
	}
	return nil
}

// RunFinalSummaryForChat runs the final summary for all configured threads of a single chat config.
func (s *Summarizer) RunFinalSummaryForChat(ctx context.Context, rc db.ResolvedChat) error {
	for _, threadID := range rc.Chat.ActiveThreadTargets() {
		if err := s.runFinalSummaryForThread(ctx, rc, threadID); err != nil {
			return err
		}
	}
	return nil
}

func (s *Summarizer) runFinalSummaryForThread(ctx context.Context, rc db.ResolvedChat, threadID int64) error {
	// Flush sisa pesan mentah (< MicroChunkSize) jika ada agar ikut terangkum.
	for {
		count, err := s.storage.RawCount(ctx, rc.Bot.ID, rc.Chat.ChatID, threadID)
		if err != nil {
			return err
		}
		if count == 0 {
			break
		}
		if err := s.runMicroBatch(ctx, rc, threadID, 1); err != nil {
			return err
		}
	}

	micros, err := s.storage.GetAllMicroSummaries(ctx, rc.Bot.ID, rc.Chat.ChatID, threadID)
	if err != nil {
		return err
	}

	if len(micros) == 0 {
		s.logger.Info("No new messages to summarize, skipping final summary",
			"chat_name", rc.Chat.Name, "chat_id", rc.Chat.ChatID, "thread_id", threadID)
		return nil
	}

	loc := time.Local
	if rc.Chat.Timezone != "" {
		if parsedLoc, err := time.LoadLocation(rc.Chat.Timezone); err == nil {
			loc = parsedLoc
		}
	}
	today := time.Now().In(loc).Format("02 Jan 2006")
	combined := strings.Join(micros, "\n---\n")

	prompt := fmt.Sprintf(`Berikut kumpulan micro-summary dari diskusi grup hari ini:

%s

Tugas:
1. Gabungkan dan KELOMPOKKAN micro-summary berdasarkan TOPIK yang sama.
2. Buat Laporan Rekap Harian yang rapi, profesional, mudah dibaca.
3. Gunakan format Markdown Telegram.
4. Struktur output WAJIB:
   📊 **Rekap Diskusi Grup - %s**

   📌 **Topik yang Dibahas**
   - **[Topik 1]**: ringkasan...
   - **[Topik 2]**: ringkasan...

   ✅ **Kesimpulan & Keputusan**
   - poin...

   💡 **Action Items**
   - [tugas] (PIC: @username jika ada)

5. Gunakan emoji relevan. Maksimal 500 kata.`, combined, today)

	aiClient := s.aiPool.Get(toProviderConfig(rc.AIProvider))
	report, err := aiClient.Call(ctx, prompt)
	if err != nil {
		return fmt.Errorf("final summary failed: %w", err)
	}

	if err := s.senderPool.Send(ctx, rc.Bot.ID, rc.Bot.BotToken, rc.Chat.ChatID, threadID, report); err != nil {
		return fmt.Errorf("send failed: %w", err)
	}

	if err := s.db.SaveSummaryReport(ctx, db.SummaryReport{
		TenantID:     rc.Chat.TenantID,
		ChatConfigID: rc.Chat.ID,
		BotID:        rc.Bot.ID,
		ChatID:       rc.Chat.ChatID,
		ChatName:     rc.Chat.Name,
		ThreadID:     threadID,
		ReportText:   report,
		MicroCount:   len(micros),
	}); err != nil {
		s.logger.Error("Failed to save summary report to postgres",
			"chat_id", rc.Chat.ChatID, "thread_id", threadID, "err", err)
	}

	if err := s.storage.ClearMicroSummaries(ctx, rc.Bot.ID, rc.Chat.ChatID, threadID); err != nil {
		s.logger.Error("Failed to clear micro summaries",
			"chat_id", rc.Chat.ChatID, "thread_id", threadID, "err", err)
	}

	return nil
}
