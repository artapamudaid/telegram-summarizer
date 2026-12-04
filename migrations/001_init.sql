CREATE EXTENSION IF NOT EXISTS "pgcrypto";

CREATE TABLE IF NOT EXISTS tenants (
    id           UUID PRIMARY KEY DEFAULT gen_random_uuid(),
    name         TEXT NOT NULL,
    email        TEXT NOT NULL UNIQUE,
    api_key_hash TEXT NOT NULL UNIQUE,
    is_active    BOOLEAN NOT NULL DEFAULT TRUE,
    created_at   TIMESTAMPTZ NOT NULL DEFAULT NOW()
);

CREATE TABLE IF NOT EXISTS ai_providers (
    id               UUID PRIMARY KEY DEFAULT gen_random_uuid(),
    tenant_id        UUID NOT NULL REFERENCES tenants(id) ON DELETE CASCADE,
    name             TEXT NOT NULL,
    api_url          TEXT NOT NULL DEFAULT 'https://api.openai.com/v1/chat/completions',
    api_key          TEXT NOT NULL,
    model            TEXT NOT NULL DEFAULT 'gpt-4o-mini',
    timeout_seconds  INT  NOT NULL DEFAULT 60 CHECK (timeout_seconds > 0),
    rate_limit_rps   DOUBLE PRECISION NOT NULL DEFAULT 2 CHECK (rate_limit_rps > 0),
    rate_limit_burst INT  NOT NULL DEFAULT 5 CHECK (rate_limit_burst > 0),
    is_active        BOOLEAN NOT NULL DEFAULT TRUE,
    created_at       TIMESTAMPTZ NOT NULL DEFAULT NOW(),
    updated_at       TIMESTAMPTZ NOT NULL DEFAULT NOW(),
    CONSTRAINT uq_tenant_ai_name UNIQUE (tenant_id, name)
);

CREATE TABLE IF NOT EXISTS telegram_bots (
    id             UUID PRIMARY KEY DEFAULT gen_random_uuid(),
    tenant_id      UUID NOT NULL REFERENCES tenants(id) ON DELETE CASCADE,
    name           TEXT NOT NULL,
    bot_token      TEXT NOT NULL UNIQUE,
    webhook_secret TEXT NOT NULL DEFAULT '',
    bot_username   TEXT NOT NULL DEFAULT '',
    is_active      BOOLEAN NOT NULL DEFAULT TRUE,
    created_at     TIMESTAMPTZ NOT NULL DEFAULT NOW(),
    updated_at     TIMESTAMPTZ NOT NULL DEFAULT NOW(),
    CONSTRAINT uq_tenant_bot_name UNIQUE (tenant_id, name)
);

CREATE TABLE IF NOT EXISTS chat_configs (
    id                        UUID PRIMARY KEY DEFAULT gen_random_uuid(),
    tenant_id                 UUID NOT NULL REFERENCES tenants(id) ON DELETE CASCADE,
    name                      TEXT NOT NULL,
    bot_id                    UUID NOT NULL REFERENCES telegram_bots(id) ON DELETE RESTRICT,
    ai_provider_id            UUID NOT NULL REFERENCES ai_providers(id) ON DELETE RESTRICT,
    chat_id                   BIGINT NOT NULL,
    thread_ids                BIGINT[] NOT NULL DEFAULT '{}',
    timezone                  TEXT NOT NULL DEFAULT 'Asia/Jakarta',
    micro_chunk_size          INT NOT NULL DEFAULT 30 CHECK (micro_chunk_size > 0),
    final_summary_cron        TEXT,
    final_summary_every_hours INT CHECK (final_summary_every_hours IS NULL OR final_summary_every_hours > 0),
    is_active                 BOOLEAN NOT NULL DEFAULT TRUE,
    created_at                TIMESTAMPTZ NOT NULL DEFAULT NOW(),
    updated_at                TIMESTAMPTZ NOT NULL DEFAULT NOW(),
    CONSTRAINT uq_bot_chat UNIQUE (bot_id, chat_id),
    CONSTRAINT chk_schedule_exclusive CHECK (
        NOT (final_summary_cron IS NOT NULL AND final_summary_every_hours IS NOT NULL)
    )
);

CREATE TABLE IF NOT EXISTS discovered_chats (
    id           UUID PRIMARY KEY DEFAULT gen_random_uuid(),
    tenant_id    UUID NOT NULL REFERENCES tenants(id) ON DELETE CASCADE,
    bot_id       UUID NOT NULL REFERENCES telegram_bots(id) ON DELETE CASCADE,
    chat_id      BIGINT NOT NULL,
    chat_title   TEXT NOT NULL,
    chat_type    TEXT NOT NULL DEFAULT 'supergroup',
    last_seen_at TIMESTAMPTZ NOT NULL DEFAULT NOW(),
    CONSTRAINT uq_discovered_bot_chat UNIQUE (bot_id, chat_id)
);

CREATE TABLE IF NOT EXISTS discovered_threads (
    id           UUID PRIMARY KEY DEFAULT gen_random_uuid(),
    tenant_id    UUID NOT NULL REFERENCES tenants(id) ON DELETE CASCADE,
    bot_id       UUID NOT NULL REFERENCES telegram_bots(id) ON DELETE CASCADE,
    chat_id      BIGINT NOT NULL,
    thread_id    BIGINT NOT NULL,
    thread_name  TEXT NOT NULL,
    last_seen_at TIMESTAMPTZ NOT NULL DEFAULT NOW(),
    CONSTRAINT uq_discovered_bot_chat_thread UNIQUE (bot_id, chat_id, thread_id)
);

CREATE TABLE IF NOT EXISTS summary_reports (
    id             UUID PRIMARY KEY DEFAULT gen_random_uuid(),
    tenant_id      UUID NOT NULL REFERENCES tenants(id) ON DELETE CASCADE,
    chat_config_id UUID NOT NULL REFERENCES chat_configs(id) ON DELETE CASCADE,
    bot_id         UUID NOT NULL REFERENCES telegram_bots(id) ON DELETE CASCADE,
    chat_id        BIGINT NOT NULL,
    chat_name      TEXT NOT NULL,
    thread_id      BIGINT NOT NULL DEFAULT 0,
    thread_name    TEXT NOT NULL DEFAULT '',
    report_text    TEXT NOT NULL,
    micro_count    INT  NOT NULL DEFAULT 0,
    created_at     TIMESTAMPTZ NOT NULL DEFAULT NOW()
);

CREATE INDEX IF NOT EXISTS idx_chat_configs_active ON chat_configs (is_active) WHERE is_active = TRUE;
CREATE INDEX IF NOT EXISTS idx_chat_configs_bot_chat ON chat_configs (bot_id, chat_id);
CREATE INDEX IF NOT EXISTS idx_discovered_chats_bot ON discovered_chats (bot_id);
CREATE INDEX IF NOT EXISTS idx_discovered_threads_bot_chat ON discovered_threads (bot_id, chat_id);
CREATE INDEX IF NOT EXISTS idx_summary_reports_tenant_created ON summary_reports (tenant_id, created_at DESC);

-- Row-Level Security (RLS) for strict multi-tenant isolation
ALTER TABLE ai_providers       ENABLE ROW LEVEL SECURITY;
ALTER TABLE ai_providers       FORCE ROW LEVEL SECURITY;
ALTER TABLE telegram_bots      ENABLE ROW LEVEL SECURITY;
ALTER TABLE telegram_bots      FORCE ROW LEVEL SECURITY;
ALTER TABLE chat_configs       ENABLE ROW LEVEL SECURITY;
ALTER TABLE chat_configs       FORCE ROW LEVEL SECURITY;
ALTER TABLE discovered_chats   ENABLE ROW LEVEL SECURITY;
ALTER TABLE discovered_chats   FORCE ROW LEVEL SECURITY;
ALTER TABLE discovered_threads ENABLE ROW LEVEL SECURITY;
ALTER TABLE discovered_threads FORCE ROW LEVEL SECURITY;
ALTER TABLE summary_reports    ENABLE ROW LEVEL SECURITY;
ALTER TABLE summary_reports    FORCE ROW LEVEL SECURITY;

DO $$
DECLARE
    tbl TEXT;
BEGIN
    FOREACH tbl IN ARRAY ARRAY['ai_providers', 'telegram_bots', 'chat_configs', 'discovered_chats', 'discovered_threads', 'summary_reports']
    LOOP
        IF NOT EXISTS (
            SELECT 1 FROM pg_policies WHERE schemaname = 'public' AND tablename = tbl AND policyname = 'tenant_isolation'
        ) THEN
            EXECUTE format(
                'CREATE POLICY tenant_isolation ON %I USING (tenant_id = NULLIF(current_setting(''app.current_tenant_id'', true), '''')::uuid) WITH CHECK (tenant_id = NULLIF(current_setting(''app.current_tenant_id'', true), '''')::uuid)',
                tbl
            );
        END IF;
    END LOOP;
END $$;
