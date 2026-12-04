package db

import (
	"context"
	"crypto/rand"
	"crypto/sha256"
	_ "embed"
	"encoding/hex"
	"fmt"
	"time"

	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgxpool"
)

//go:embed schema.sql
var defaultSchemaSQL string

// Tenant represents a SaaS user/organization account.
type Tenant struct {
	ID        string    `json:"id"`
	Name      string    `json:"name"`
	Email     string    `json:"email"`
	IsActive  bool      `json:"is_active"`
	CreatedAt time.Time `json:"created_at"`
}

// AIProvider represents a reusable LLM API configuration owned by a tenant.
type AIProvider struct {
	ID             string    `json:"id"`
	TenantID       string    `json:"tenant_id"`
	Name           string    `json:"name"`
	APIURL         string    `json:"api_url"`
	APIKey         string    `json:"api_key,omitempty"`
	Model          string    `json:"model"`
	TimeoutSeconds int       `json:"timeout_seconds"`
	RateLimitRPS   float64   `json:"rate_limit_rps"`
	RateLimitBurst int       `json:"rate_limit_burst"`
	IsActive       bool      `json:"is_active"`
	CreatedAt      time.Time `json:"created_at"`
	UpdatedAt      time.Time `json:"updated_at"`
}

// TelegramBot represents a Telegram bot owned by a tenant.
type TelegramBot struct {
	ID            string    `json:"id"`
	TenantID      string    `json:"tenant_id"`
	Name          string    `json:"name"`
	BotToken      string    `json:"bot_token,omitempty"`
	WebhookSecret string    `json:"webhook_secret,omitempty"`
	BotUsername   string    `json:"bot_username"`
	IsActive      bool      `json:"is_active"`
	CreatedAt     time.Time `json:"created_at"`
	UpdatedAt     time.Time `json:"updated_at"`
}

// ChatConfig represents a target Telegram group/supergroup linked to a bot and an AI provider.
type ChatConfig struct {
	ID                     string    `json:"id"`
	TenantID               string    `json:"tenant_id"`
	Name                   string    `json:"name"`
	BotID                  string    `json:"bot_id"`
	AIProviderID           string    `json:"ai_provider_id"`
	ChatID                 int64     `json:"chat_id"`
	ThreadIDs              []int64   `json:"thread_ids"`
	Timezone               string    `json:"timezone"`
	MicroChunkSize         int       `json:"micro_chunk_size"`
	FinalSummaryCron       *string   `json:"final_summary_cron"`
	FinalSummaryEveryHours *int      `json:"final_summary_every_hours"`
	IsActive               bool      `json:"is_active"`
	CreatedAt              time.Time `json:"created_at"`
	UpdatedAt              time.Time `json:"updated_at"`
}

// DiscoveredThread represents a forum topic automatically discovered from webhook updates.
type DiscoveredThread struct {
	ThreadID   int64     `json:"thread_id"`
	ThreadName string    `json:"thread_name"`
	LastSeenAt time.Time `json:"last_seen_at"`
}

// DiscoveredChat represents a Telegram group/supergroup automatically discovered from webhook updates.
type DiscoveredChat struct {
	ChatID     int64              `json:"chat_id"`
	ChatTitle  string             `json:"chat_title"`
	ChatType   string             `json:"chat_type"`
	LastSeenAt time.Time          `json:"last_seen_at"`
	Threads    []DiscoveredThread `json:"threads"`
}

// ResolvedChat holds a ChatConfig joined with its TelegramBot and AIProvider.
type ResolvedChat struct {
	Chat       ChatConfig
	Bot        TelegramBot
	AIProvider AIProvider
}

// SummaryReport represents a persisted AI summary report readable by the tenant.
type SummaryReport struct {
	ID           string    `json:"id"`
	TenantID     string    `json:"tenant_id"`
	ChatConfigID string    `json:"chat_config_id"`
	BotID        string    `json:"bot_id"`
	ChatID       int64     `json:"chat_id"`
	ChatName     string    `json:"chat_name"`
	ThreadID     int64     `json:"thread_id"`
	ThreadName   string    `json:"thread_name"`
	ReportText   string    `json:"report_text"`
	MicroCount   int       `json:"micro_count"`
	CreatedAt    time.Time `json:"created_at"`
}

// ActiveThreadTargets returns ThreadIDs when configured, or []int64{0} for whole-chat mode.
func (c ChatConfig) ActiveThreadTargets() []int64 {
	if len(c.ThreadIDs) == 0 {
		return []int64{0}
	}
	return c.ThreadIDs
}

// HasThread reports whether threadID is in ThreadIDs.
func (c ChatConfig) HasThread(threadID int64) bool {
	for _, id := range c.ThreadIDs {
		if id == threadID {
			return true
		}
	}
	return false
}

// DB wraps a PostgreSQL connection pool.
type DB struct {
	pool *pgxpool.Pool
}

// New connects to PostgreSQL and verifies connectivity.
func New(ctx context.Context, databaseURL string) (*DB, error) {
	pool, err := pgxpool.New(ctx, databaseURL)
	if err != nil {
		return nil, fmt.Errorf("pgxpool.New: %w", err)
	}
	pingCtx, cancel := context.WithTimeout(ctx, 5*time.Second)
	defer cancel()
	if err := pool.Ping(pingCtx); err != nil {
		pool.Close()
		return nil, fmt.Errorf("postgres ping failed: %w", err)
	}
	return &DB{pool: pool}, nil
}

// Close closes the connection pool.
func (d *DB) Close() {
	d.pool.Close()
}

// Ping checks database health.
func (d *DB) Ping(ctx context.Context) error {
	return d.pool.Ping(ctx)
}

// EnsureSchema executes the embedded DDL statements to ensure all tables and RLS policies exist.
func (d *DB) EnsureSchema(ctx context.Context) error {
	_, err := d.pool.Exec(ctx, defaultSchemaSQL)
	return err
}

// HashAPIKey hashes a plaintext tenant API key with SHA-256.
func HashAPIKey(rawKey string) string {
	sum := sha256.Sum256([]byte(rawKey))
	return hex.EncodeToString(sum[:])
}

// GenerateAPIKey creates a new random tenant API key.
func GenerateAPIKey() (string, error) {
	b := make([]byte, 24)
	if _, err := rand.Read(b); err != nil {
		return "", err
	}
	return "ts_" + hex.EncodeToString(b), nil
}

// WithTenant executes fn inside a transaction with PostgreSQL RLS app.current_tenant_id set.
func (d *DB) WithTenant(ctx context.Context, tenantID string, fn func(tx pgx.Tx) error) error {
	tx, err := d.pool.Begin(ctx)
	if err != nil {
		return err
	}
	defer tx.Rollback(ctx) //nolint:errcheck

	if _, err := tx.Exec(ctx, `SELECT set_config('app.current_tenant_id', $1, true)`, tenantID); err != nil {
		return fmt.Errorf("set tenant rls context: %w", err)
	}
	if err := fn(tx); err != nil {
		return err
	}
	return tx.Commit(ctx)
}

// --- Tenants ---

func (d *DB) CreateTenant(ctx context.Context, name, email string) (*Tenant, string, error) {
	rawKey, err := GenerateAPIKey()
	if err != nil {
		return nil, "", err
	}
	hash := HashAPIKey(rawKey)

	var t Tenant
	err = d.pool.QueryRow(ctx, `
		INSERT INTO tenants (name, email, api_key_hash)
		VALUES ($1, $2, $3)
		RETURNING id, name, email, is_active, created_at`,
		name, email, hash,
	).Scan(&t.ID, &t.Name, &t.Email, &t.IsActive, &t.CreatedAt)
	if err != nil {
		return nil, "", err
	}
	return &t, rawKey, nil
}

func (d *DB) GetTenantByAPIKey(ctx context.Context, rawKey string) (*Tenant, error) {
	hash := HashAPIKey(rawKey)
	var t Tenant
	err := d.pool.QueryRow(ctx, `
		SELECT id, name, email, is_active, created_at
		FROM tenants WHERE api_key_hash = $1 AND is_active = TRUE`, hash,
	).Scan(&t.ID, &t.Name, &t.Email, &t.IsActive, &t.CreatedAt)
	if err != nil {
		if err == pgx.ErrNoRows {
			return nil, nil
		}
		return nil, err
	}
	return &t, nil
}

// --- AI Providers (RLS-scoped) ---

func (d *DB) ListAIProviders(ctx context.Context, tenantID string) ([]AIProvider, error) {
	var out []AIProvider
	err := d.WithTenant(ctx, tenantID, func(tx pgx.Tx) error {
		rows, err := tx.Query(ctx, `
			SELECT id, tenant_id, name, api_url, model, timeout_seconds, rate_limit_rps, rate_limit_burst, is_active, created_at, updated_at
			FROM ai_providers ORDER BY created_at DESC`)
		if err != nil {
			return err
		}
		defer rows.Close()
		for rows.Next() {
			var p AIProvider
			if err := rows.Scan(&p.ID, &p.TenantID, &p.Name, &p.APIURL, &p.Model, &p.TimeoutSeconds, &p.RateLimitRPS, &p.RateLimitBurst, &p.IsActive, &p.CreatedAt, &p.UpdatedAt); err != nil {
				return err
			}
			out = append(out, p)
		}
		return rows.Err()
	})
	return out, err
}

func (d *DB) CreateAIProvider(ctx context.Context, tenantID string, p AIProvider) (*AIProvider, error) {
	var created AIProvider
	err := d.WithTenant(ctx, tenantID, func(tx pgx.Tx) error {
		return tx.QueryRow(ctx, `
			INSERT INTO ai_providers (tenant_id, name, api_url, api_key, model, timeout_seconds, rate_limit_rps, rate_limit_burst, is_active)
			VALUES ($1, $2, $3, $4, $5, $6, $7, $8, $9)
			RETURNING id, tenant_id, name, api_url, model, timeout_seconds, rate_limit_rps, rate_limit_burst, is_active, created_at, updated_at`,
			tenantID, p.Name, p.APIURL, p.APIKey, p.Model, p.TimeoutSeconds, p.RateLimitRPS, p.RateLimitBurst, p.IsActive,
		).Scan(&created.ID, &created.TenantID, &created.Name, &created.APIURL, &created.Model, &created.TimeoutSeconds, &created.RateLimitRPS, &created.RateLimitBurst, &created.IsActive, &created.CreatedAt, &created.UpdatedAt)
	})
	if err != nil {
		return nil, err
	}
	return &created, nil
}

func (d *DB) DeleteAIProvider(ctx context.Context, tenantID, id string) error {
	return d.WithTenant(ctx, tenantID, func(tx pgx.Tx) error {
		_, err := tx.Exec(ctx, `DELETE FROM ai_providers WHERE id = $1`, id)
		return err
	})
}

// --- Telegram Bots (RLS-scoped for tenant API, direct lookup for webhook) ---

func (d *DB) ListBots(ctx context.Context, tenantID string) ([]TelegramBot, error) {
	var out []TelegramBot
	err := d.WithTenant(ctx, tenantID, func(tx pgx.Tx) error {
		rows, err := tx.Query(ctx, `
			SELECT id, tenant_id, name, bot_username, is_active, created_at, updated_at
			FROM telegram_bots ORDER BY created_at DESC`)
		if err != nil {
			return err
		}
		defer rows.Close()
		for rows.Next() {
			var b TelegramBot
			if err := rows.Scan(&b.ID, &b.TenantID, &b.Name, &b.BotUsername, &b.IsActive, &b.CreatedAt, &b.UpdatedAt); err != nil {
				return err
			}
			out = append(out, b)
		}
		return rows.Err()
	})
	return out, err
}

func (d *DB) GetBot(ctx context.Context, id string) (*TelegramBot, error) {
	var b TelegramBot
	err := d.pool.QueryRow(ctx, `
		SELECT id, tenant_id, name, bot_token, webhook_secret, bot_username, is_active, created_at, updated_at
		FROM telegram_bots WHERE id = $1`, id,
	).Scan(&b.ID, &b.TenantID, &b.Name, &b.BotToken, &b.WebhookSecret, &b.BotUsername, &b.IsActive, &b.CreatedAt, &b.UpdatedAt)
	if err != nil {
		if err == pgx.ErrNoRows {
			return nil, nil
		}
		return nil, err
	}
	return &b, nil
}

func (d *DB) CreateBot(ctx context.Context, tenantID string, b TelegramBot) (*TelegramBot, error) {
	var created TelegramBot
	err := d.WithTenant(ctx, tenantID, func(tx pgx.Tx) error {
		return tx.QueryRow(ctx, `
			INSERT INTO telegram_bots (tenant_id, name, bot_token, webhook_secret, bot_username, is_active)
			VALUES ($1, $2, $3, $4, $5, $6)
			RETURNING id, tenant_id, name, bot_username, is_active, created_at, updated_at`,
			tenantID, b.Name, b.BotToken, b.WebhookSecret, b.BotUsername, b.IsActive,
		).Scan(&created.ID, &created.TenantID, &created.Name, &created.BotUsername, &created.IsActive, &created.CreatedAt, &created.UpdatedAt)
	})
	if err != nil {
		return nil, err
	}
	return &created, nil
}

func (d *DB) DeleteBot(ctx context.Context, tenantID, id string) error {
	return d.WithTenant(ctx, tenantID, func(tx pgx.Tx) error {
		_, err := tx.Exec(ctx, `DELETE FROM telegram_bots WHERE id = $1`, id)
		return err
	})
}

// --- Discovered Chats & Threads (Human-Readable Names) ---

func (d *DB) UpsertDiscoveredChat(ctx context.Context, tenantID, botID string, chatID int64, chatTitle, chatType string) error {
	if chatTitle == "" {
		chatTitle = fmt.Sprintf("Grup %d", chatID)
	}
	return d.WithTenant(ctx, tenantID, func(tx pgx.Tx) error {
		_, err := tx.Exec(ctx, `
			INSERT INTO discovered_chats (tenant_id, bot_id, chat_id, chat_title, chat_type, last_seen_at)
			VALUES ($1, $2, $3, $4, $5, NOW())
			ON CONFLICT (bot_id, chat_id) DO UPDATE
			SET chat_title = EXCLUDED.chat_title,
			    chat_type  = EXCLUDED.chat_type,
			    last_seen_at = NOW()`,
			tenantID, botID, chatID, chatTitle, chatType)
		return err
	})
}

func (d *DB) UpsertDiscoveredThread(ctx context.Context, tenantID, botID string, chatID, threadID int64, threadName string, isRealName bool) error {
	if threadID <= 0 {
		return nil
	}
	if threadName == "" {
		threadName = fmt.Sprintf("Topic #%d", threadID)
	}
	return d.WithTenant(ctx, tenantID, func(tx pgx.Tx) error {
		_, err := tx.Exec(ctx, `
			INSERT INTO discovered_threads (tenant_id, bot_id, chat_id, thread_id, thread_name, last_seen_at)
			VALUES ($1, $2, $3, $4, $5, NOW())
			ON CONFLICT (bot_id, chat_id, thread_id) DO UPDATE
			SET thread_name = CASE
					WHEN $6 OR discovered_threads.thread_name LIKE 'Topic #%' THEN EXCLUDED.thread_name
					ELSE discovered_threads.thread_name
				END,
				last_seen_at = NOW()`,
			tenantID, botID, chatID, threadID, threadName, isRealName)
		return err
	})
}

func (d *DB) ListDiscoveredChats(ctx context.Context, tenantID, botID string) ([]DiscoveredChat, error) {
	var chats []DiscoveredChat
	err := d.WithTenant(ctx, tenantID, func(tx pgx.Tx) error {
		rows, err := tx.Query(ctx, `
			SELECT chat_id, chat_title, chat_type, last_seen_at
			FROM discovered_chats
			WHERE bot_id = $1
			ORDER BY last_seen_at DESC`, botID)
		if err != nil {
			return err
		}
		defer rows.Close()

		idxByChatID := make(map[int64]int)
		for rows.Next() {
			var dc DiscoveredChat
			if err := rows.Scan(&dc.ChatID, &dc.ChatTitle, &dc.ChatType, &dc.LastSeenAt); err != nil {
				return err
			}
			dc.Threads = []DiscoveredThread{}
			idxByChatID[dc.ChatID] = len(chats)
			chats = append(chats, dc)
		}
		if err := rows.Err(); err != nil {
			return err
		}

		tRows, err := tx.Query(ctx, `
			SELECT chat_id, thread_id, thread_name, last_seen_at
			FROM discovered_threads
			WHERE bot_id = $1
			ORDER BY thread_name ASC`, botID)
		if err != nil {
			return err
		}
		defer tRows.Close()

		for tRows.Next() {
			var chatID int64
			var dt DiscoveredThread
			if err := tRows.Scan(&chatID, &dt.ThreadID, &dt.ThreadName, &dt.LastSeenAt); err != nil {
				return err
			}
			if idx, ok := idxByChatID[chatID]; ok {
				chats[idx].Threads = append(chats[idx].Threads, dt)
			}
		}
		return tRows.Err()
	})
	return chats, err
}

// --- Chat Configs (RLS-scoped for tenant API, global active query for worker) ---

func (d *DB) ListChats(ctx context.Context, tenantID string) ([]ChatConfig, error) {
	var out []ChatConfig
	err := d.WithTenant(ctx, tenantID, func(tx pgx.Tx) error {
		rows, err := tx.Query(ctx, `
			SELECT id, tenant_id, name, bot_id, ai_provider_id, chat_id, thread_ids, timezone, micro_chunk_size,
			       final_summary_cron, final_summary_every_hours, is_active, created_at, updated_at
			FROM chat_configs ORDER BY created_at DESC`)
		if err != nil {
			return err
		}
		defer rows.Close()
		for rows.Next() {
			var c ChatConfig
			if err := rows.Scan(&c.ID, &c.TenantID, &c.Name, &c.BotID, &c.AIProviderID, &c.ChatID, &c.ThreadIDs, &c.Timezone,
				&c.MicroChunkSize, &c.FinalSummaryCron, &c.FinalSummaryEveryHours, &c.IsActive, &c.CreatedAt, &c.UpdatedAt); err != nil {
				return err
			}
			out = append(out, c)
		}
		return rows.Err()
	})
	return out, err
}

func (d *DB) CreateChat(ctx context.Context, tenantID string, c ChatConfig) (*ChatConfig, error) {
	if c.ThreadIDs == nil {
		c.ThreadIDs = []int64{}
	}
	var created ChatConfig
	err := d.WithTenant(ctx, tenantID, func(tx pgx.Tx) error {
		// Auto-fill group name from discovered_chats if caller left name empty
		if c.Name == "" {
			var title string
			if err := tx.QueryRow(ctx, `SELECT chat_title FROM discovered_chats WHERE bot_id = $1 AND chat_id = $2`, c.BotID, c.ChatID).Scan(&title); err == nil && title != "" {
				c.Name = title
			} else {
				c.Name = fmt.Sprintf("Grup %d", c.ChatID)
			}
		}
		return tx.QueryRow(ctx, `
			INSERT INTO chat_configs (tenant_id, name, bot_id, ai_provider_id, chat_id, thread_ids, timezone, micro_chunk_size, final_summary_cron, final_summary_every_hours, is_active)
			VALUES ($1, $2, $3, $4, $5, $6, $7, $8, $9, $10, $11)
			RETURNING id, tenant_id, name, bot_id, ai_provider_id, chat_id, thread_ids, timezone, micro_chunk_size,
			          final_summary_cron, final_summary_every_hours, is_active, created_at, updated_at`,
			tenantID, c.Name, c.BotID, c.AIProviderID, c.ChatID, c.ThreadIDs, c.Timezone, c.MicroChunkSize,
			c.FinalSummaryCron, c.FinalSummaryEveryHours, c.IsActive,
		).Scan(&created.ID, &created.TenantID, &created.Name, &created.BotID, &created.AIProviderID, &created.ChatID, &created.ThreadIDs,
			&created.Timezone, &created.MicroChunkSize, &created.FinalSummaryCron, &created.FinalSummaryEveryHours,
			&created.IsActive, &created.CreatedAt, &created.UpdatedAt)
	})
	if err != nil {
		return nil, err
	}
	return &created, nil
}

func (d *DB) DeleteChat(ctx context.Context, tenantID, id string) error {
	return d.WithTenant(ctx, tenantID, func(tx pgx.Tx) error {
		_, err := tx.Exec(ctx, `DELETE FROM chat_configs WHERE id = $1`, id)
		return err
	})
}

const resolvedChatSelect = `
	SELECT
		c.id, c.tenant_id, c.name, c.bot_id, c.ai_provider_id, c.chat_id, c.thread_ids, c.timezone,
		c.micro_chunk_size, c.final_summary_cron, c.final_summary_every_hours, c.is_active, c.created_at, c.updated_at,
		b.id, b.tenant_id, b.name, b.bot_token, b.webhook_secret, b.bot_username, b.is_active,
		a.id, a.tenant_id, a.name, a.api_url, a.api_key, a.model, a.timeout_seconds, a.rate_limit_rps, a.rate_limit_burst, a.is_active
	FROM chat_configs c
	JOIN telegram_bots b ON b.id = c.bot_id
	JOIN ai_providers a ON a.id = c.ai_provider_id
`

func scanResolvedChat(row pgx.Row) (*ResolvedChat, error) {
	var rc ResolvedChat
	err := row.Scan(
		&rc.Chat.ID, &rc.Chat.TenantID, &rc.Chat.Name, &rc.Chat.BotID, &rc.Chat.AIProviderID, &rc.Chat.ChatID, &rc.Chat.ThreadIDs, &rc.Chat.Timezone,
		&rc.Chat.MicroChunkSize, &rc.Chat.FinalSummaryCron, &rc.Chat.FinalSummaryEveryHours, &rc.Chat.IsActive, &rc.Chat.CreatedAt, &rc.Chat.UpdatedAt,
		&rc.Bot.ID, &rc.Bot.TenantID, &rc.Bot.Name, &rc.Bot.BotToken, &rc.Bot.WebhookSecret, &rc.Bot.BotUsername, &rc.Bot.IsActive,
		&rc.AIProvider.ID, &rc.AIProvider.TenantID, &rc.AIProvider.Name, &rc.AIProvider.APIURL, &rc.AIProvider.APIKey, &rc.AIProvider.Model,
		&rc.AIProvider.TimeoutSeconds, &rc.AIProvider.RateLimitRPS, &rc.AIProvider.RateLimitBurst, &rc.AIProvider.IsActive,
	)
	if err != nil {
		return nil, err
	}
	return &rc, nil
}

func (d *DB) ListActiveResolvedChats(ctx context.Context) ([]ResolvedChat, error) {
	rows, err := d.pool.Query(ctx, resolvedChatSelect+`
		WHERE c.is_active = TRUE AND b.is_active = TRUE AND a.is_active = TRUE
		ORDER BY c.created_at ASC`)
	if err != nil {
		return nil, err
	}
	defer rows.Close()

	var out []ResolvedChat
	for rows.Next() {
		rc, err := scanResolvedChat(rows)
		if err != nil {
			return nil, err
		}
		out = append(out, *rc)
	}
	return out, rows.Err()
}

func (d *DB) GetActiveResolvedChatByBotAndChatID(ctx context.Context, botID string, chatID int64) (*ResolvedChat, error) {
	rc, err := scanResolvedChat(d.pool.QueryRow(ctx, resolvedChatSelect+`
		WHERE c.bot_id = $1 AND c.chat_id = $2
		  AND c.is_active = TRUE AND b.is_active = TRUE AND a.is_active = TRUE`, botID, chatID))
	if err != nil {
		if err == pgx.ErrNoRows {
			return nil, nil
		}
		return nil, err
	}
	return rc, nil
}

// --- Summary Reports (RLS-scoped) ---

func (d *DB) SaveSummaryReport(ctx context.Context, r SummaryReport) error {
	return d.WithTenant(ctx, r.TenantID, func(tx pgx.Tx) error {
		if r.ThreadID > 0 && r.ThreadName == "" {
			var tName string
			if err := tx.QueryRow(ctx, `SELECT thread_name FROM discovered_threads WHERE bot_id = $1 AND chat_id = $2 AND thread_id = $3`,
				r.BotID, r.ChatID, r.ThreadID).Scan(&tName); err == nil && tName != "" {
				r.ThreadName = tName
			} else {
				r.ThreadName = fmt.Sprintf("Topic #%d", r.ThreadID)
			}
		}
		_, err := tx.Exec(ctx, `
			INSERT INTO summary_reports (tenant_id, chat_config_id, bot_id, chat_id, chat_name, thread_id, thread_name, report_text, micro_count)
			VALUES ($1, $2, $3, $4, $5, $6, $7, $8, $9)`,
			r.TenantID, r.ChatConfigID, r.BotID, r.ChatID, r.ChatName, r.ThreadID, r.ThreadName, r.ReportText, r.MicroCount)
		return err
	})
}

func (d *DB) ListSummaryReports(ctx context.Context, tenantID, chatConfigID string, limit int) ([]SummaryReport, error) {
	if limit <= 0 || limit > 200 {
		limit = 50
	}
	var out []SummaryReport
	err := d.WithTenant(ctx, tenantID, func(tx pgx.Tx) error {
		var rows pgx.Rows
		var err error
		if chatConfigID != "" {
			rows, err = tx.Query(ctx, `
				SELECT id, tenant_id, chat_config_id, bot_id, chat_id, chat_name, thread_id, thread_name, report_text, micro_count, created_at
				FROM summary_reports WHERE chat_config_id = $1 ORDER BY created_at DESC LIMIT $2`, chatConfigID, limit)
		} else {
			rows, err = tx.Query(ctx, `
				SELECT id, tenant_id, chat_config_id, bot_id, chat_id, chat_name, thread_id, thread_name, report_text, micro_count, created_at
				FROM summary_reports ORDER BY created_at DESC LIMIT $1`, limit)
		}
		if err != nil {
			return err
		}
		defer rows.Close()
		for rows.Next() {
			var r SummaryReport
			if err := rows.Scan(&r.ID, &r.TenantID, &r.ChatConfigID, &r.BotID, &r.ChatID, &r.ChatName, &r.ThreadID, &r.ThreadName, &r.ReportText, &r.MicroCount, &r.CreatedAt); err != nil {
				return err
			}
			out = append(out, r)
		}
		return rows.Err()
	})
	return out, err
}
