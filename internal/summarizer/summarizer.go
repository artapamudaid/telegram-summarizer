package summarizer

import (
	"context"
	"fmt"
	"log/slog"
	"strings"
	"time"

	"telegram-summarizer/internal/ai"
	"telegram-summarizer/internal/config"
	"telegram-summarizer/internal/storage"
	"telegram-summarizer/internal/telegram"
)

// Summarizer orchestrates micro-summaries and daily final summaries.
type Summarizer struct {
	ai      *ai.Client
	storage *storage.Storage
	sender  *telegram.Sender
	cfg     *config.Config
	logger  *slog.Logger
}

// New creates a new Summarizer.
func New(
	aiClient *ai.Client,
	store *storage.Storage,
	sender *telegram.Sender,
	cfg *config.Config,
	logger *slog.Logger,
) *Summarizer {
	return &Summarizer{
		ai:      aiClient,
		storage: store,
		sender:  sender,
		cfg:     cfg,
		logger:  logger,
	}
}

// RunMicroSummary summarizes a batch of pending raw messages if enough have accumulated.
func (s *Summarizer) RunMicroSummary(ctx context.Context) error {
	for _, threadID := range s.cfg.ActiveThreadTargets() {
		if err := s.runMicroSummaryForThread(ctx, threadID); err != nil {
			return err
		}
	}
	return nil
}

func (s *Summarizer) runMicroSummaryForThread(ctx context.Context, threadID int64) error {
	return s.runMicroBatch(ctx, threadID, s.cfg.MicroChunkSize)
}

func (s *Summarizer) runMicroBatch(ctx context.Context, threadID, minMessages int64) error {
	count, err := s.storage.RawCount(ctx, s.cfg.TargetChatID, threadID)
	if err != nil {
		return err
	}
	if count < minMessages {
		return nil
	}

	s.logger.Info("Starting micro-summary", "thread_id", threadID, "pending_messages", count)

	batchSize := s.cfg.MicroChunkSize
	if count < batchSize {
		batchSize = count
	}
	msgs, err := s.storage.PeekAndClaimRaw(ctx, s.cfg.TargetChatID, threadID, batchSize)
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
2. Buat ringkasan sangat padat (maksimal 3 kalimat) tentang apa yang dibahas/diskepuskan.
3. Output HANYA dalam format persis:
TOPIK: [Nama Topik]
RINGKASAN: [Teks ringkasan]`, sb.String())

	summary, err := s.ai.Call(ctx, prompt)
	if err != nil {
		s.logger.Error("Micro-summary AI call failed", "err", err)
		return err
	}

	if err := s.storage.PushMicroSummary(ctx, s.cfg.TargetChatID, threadID, summary); err != nil {
		return err
	}

	if err := s.storage.DeleteRawByID(ctx, s.cfg.TargetChatID, threadID, ids); err != nil {
		s.logger.Error("Failed to delete processed raw messages", "thread_id", threadID, "err", err)
	}

	s.logger.Info("Micro-summary completed", "thread_id", threadID, "processed", len(msgs))
	return nil
}

// RunFinalSummary aggregates all micro-summaries into a daily report and sends it to Telegram.
func (s *Summarizer) RunFinalSummary(ctx context.Context) error {
	for _, threadID := range s.cfg.ActiveThreadTargets() {
		if err := s.runFinalSummaryForThread(ctx, threadID); err != nil {
			return err
		}
	}
	return nil
}

func (s *Summarizer) runFinalSummaryForThread(ctx context.Context, threadID int64) error {
	// Flush sisa pesan mentah (< MicroChunkSize) jika ada agar ikut terangkum.
	for {
		count, err := s.storage.RawCount(ctx, s.cfg.TargetChatID, threadID)
		if err != nil {
			return err
		}
		if count == 0 {
			break
		}
		if err := s.runMicroBatch(ctx, threadID, 1); err != nil {
			return err
		}
	}

	micros, err := s.storage.GetAllMicroSummaries(ctx, s.cfg.TargetChatID, threadID)
	if err != nil {
		return err
	}

	if len(micros) == 0 {
		s.logger.Info("No new messages to summarize, skipping final summary", "thread_id", threadID)
		return nil
	}

	combined := strings.Join(micros, "\n---\n")
	today := time.Now().Format("02 Jan 2006")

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

	report, err := s.ai.Call(ctx, prompt)
	if err != nil {
		return fmt.Errorf("final summary failed: %w", err)
	}

	if err := s.sender.Send(ctx, threadID, report); err != nil {
		return fmt.Errorf("send failed: %w", err)
	}

	if err := s.storage.ClearMicroSummaries(ctx, s.cfg.TargetChatID, threadID); err != nil {
		s.logger.Error("Failed to clear micro summaries", "thread_id", threadID, "err", err)
	}

	return nil
}
