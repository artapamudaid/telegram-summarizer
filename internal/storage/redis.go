package storage

import (
	"context"
	"fmt"
	"log/slog"
	"time"

	"github.com/redis/go-redis/v9"

	"telegram-summarizer/internal/config"
)

// Storage manages Redis Streams for raw messages and micro-summaries.
type Storage struct {
	rdb    *redis.Client
	logger *slog.Logger
}

// NewStorage connects to Redis and verifies connectivity with a ping.
func NewStorage(cfg *config.Config, logger *slog.Logger) (*Storage, error) {
	rdb := redis.NewClient(&redis.Options{
		Addr:     cfg.RedisURL,
		Password: cfg.RedisPassword,
		DB:       0,
		PoolSize: 20,
	})

	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()
	if err := rdb.Ping(ctx).Err(); err != nil {
		return nil, fmt.Errorf("redis ping failed: %w", err)
	}

	return &Storage{rdb: rdb, logger: logger}, nil
}

func (s *Storage) rawStreamKey(botID string, chatID, threadID int64) string {
	if threadID > 0 {
		return fmt.Sprintf("bot:%s:chat:%d:thread:%d:raw", botID, chatID, threadID)
	}
	return fmt.Sprintf("bot:%s:chat:%d:raw", botID, chatID)
}

func (s *Storage) microStreamKey(botID string, chatID, threadID int64) string {
	if threadID > 0 {
		return fmt.Sprintf("bot:%s:chat:%d:thread:%d:micro", botID, chatID, threadID)
	}
	return fmt.Sprintf("bot:%s:chat:%d:micro", botID, chatID)
}

func (s *Storage) dedupKey(botID string, chatID int64, updateID int) string {
	return fmt.Sprintf("dedup:%s:%d:%d", botID, chatID, updateID)
}

// Ping checks Redis health.
func (s *Storage) Ping(ctx context.Context) error {
	return s.rdb.Ping(ctx).Err()
}

// PushRawMessage appends a deduplicated message to the raw stream.
// Returns true if the message was new (not a duplicate).
func (s *Storage) PushRawMessage(ctx context.Context, botID string, chatID, threadID int64, updateID int, formattedMsg string) (bool, error) {
	dedup := s.dedupKey(botID, chatID, updateID)
	added, err := s.rdb.SetNX(ctx, dedup, "1", 24*time.Hour).Result()
	if err != nil {
		return false, err
	}
	if !added {
		return false, nil
	}

	_, err = s.rdb.XAdd(ctx, &redis.XAddArgs{
		Stream: s.rawStreamKey(botID, chatID, threadID),
		MaxLen: 1000,
		Approx: true,
		Values: map[string]interface{}{
			"msg": formattedMsg,
			"ts":  time.Now().UnixMilli(),
		},
	}).Result()
	return added, err
}

// PeekAndClaimRaw reads up to maxCount raw messages from the stream without deleting them.
func (s *Storage) PeekAndClaimRaw(ctx context.Context, botID string, chatID, threadID int64, maxCount int64) ([]redis.XMessage, error) {
	key := s.rawStreamKey(botID, chatID, threadID)
	streams, err := s.rdb.XRead(ctx, &redis.XReadArgs{
		Streams: []string{key, "0"},
		Count:   maxCount,
		Block:   0,
	}).Result()
	if err != nil {
		return nil, err
	}
	if len(streams) == 0 || len(streams[0].Messages) == 0 {
		return nil, nil
	}
	return streams[0].Messages, nil
}

// DeleteRawByID removes processed raw messages by their stream IDs.
func (s *Storage) DeleteRawByID(ctx context.Context, botID string, chatID, threadID int64, ids []string) error {
	if len(ids) == 0 {
		return nil
	}
	return s.rdb.XDel(ctx, s.rawStreamKey(botID, chatID, threadID), ids...).Err()
}

// PushMicroSummary appends a micro-summary to the micro stream.
func (s *Storage) PushMicroSummary(ctx context.Context, botID string, chatID, threadID int64, summary string) error {
	_, err := s.rdb.XAdd(ctx, &redis.XAddArgs{
		Stream: s.microStreamKey(botID, chatID, threadID),
		MaxLen: 500,
		Approx: true,
		Values: map[string]interface{}{
			"summary": summary,
			"ts":      time.Now().UnixMilli(),
		},
	}).Result()
	return err
}

// GetAllMicroSummaries returns all stored micro-summaries for a chat/thread.
func (s *Storage) GetAllMicroSummaries(ctx context.Context, botID string, chatID, threadID int64) ([]string, error) {
	msgs, err := s.rdb.XRange(ctx, s.microStreamKey(botID, chatID, threadID), "-", "+").Result()
	if err != nil {
		return nil, err
	}
	out := make([]string, 0, len(msgs))
	for _, m := range msgs {
		if summary, ok := m.Values["summary"].(string); ok {
			out = append(out, summary)
		}
	}
	return out, nil
}

// ClearMicroSummaries deletes all micro-summaries after a final report is sent.
func (s *Storage) ClearMicroSummaries(ctx context.Context, botID string, chatID, threadID int64) error {
	return s.rdb.Del(ctx, s.microStreamKey(botID, chatID, threadID)).Err()
}

// TrimOldData removes stream entries older than retentionDays.
func (s *Storage) TrimOldData(ctx context.Context, botID string, chatID, threadID int64, retentionDays int) error {
	cutoff := time.Now().AddDate(0, 0, -retentionDays).UnixMilli()
	cutoffID := fmt.Sprintf("%d-0", cutoff)

	rawKey := s.rawStreamKey(botID, chatID, threadID)
	microKey := s.microStreamKey(botID, chatID, threadID)

	if err := s.rdb.XTrimMinID(ctx, rawKey, cutoffID).Err(); err != nil {
		return fmt.Errorf("trim raw: %w", err)
	}
	if err := s.rdb.XTrimMinID(ctx, microKey, cutoffID).Err(); err != nil {
		return fmt.Errorf("trim micro: %w", err)
	}

	s.logger.Info("Auto-delete completed",
		"retention_days", retentionDays,
		"cutoff_ts", cutoff)
	return nil
}

// RawCount returns the number of pending raw messages for a chat/thread.
func (s *Storage) RawCount(ctx context.Context, botID string, chatID, threadID int64) (int64, error) {
	return s.rdb.XLen(ctx, s.rawStreamKey(botID, chatID, threadID)).Result()
}

// Close closes the underlying Redis client.
func (s *Storage) Close() error {
	return s.rdb.Close()
}
