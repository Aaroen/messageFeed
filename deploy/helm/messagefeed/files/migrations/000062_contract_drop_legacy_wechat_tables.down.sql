CREATE TABLE IF NOT EXISTS wechat_settings (
    id SMALLINT PRIMARY KEY DEFAULT 1 CHECK (id = 1),
    enabled BOOLEAN NOT NULL DEFAULT FALSE,
    bot_token_ciphertext TEXT NOT NULL DEFAULT '',
    base_url TEXT NOT NULL DEFAULT '',
    bot_id TEXT NOT NULL DEFAULT '',
    status TEXT NOT NULL DEFAULT 'unconfigured',
    owner_user_id BIGINT NOT NULL DEFAULT 0,
    owner_external_user_id TEXT NOT NULL DEFAULT '',
    poll_cursor TEXT NOT NULL DEFAULT '',
    login_at TIMESTAMPTZ,
    token_expires_at TIMESTAMPTZ,
    last_poll_at TIMESTAMPTZ,
    last_poll_error TEXT NOT NULL DEFAULT '',
    created_at TIMESTAMPTZ NOT NULL DEFAULT NOW(),
    updated_at TIMESTAMPTZ NOT NULL DEFAULT NOW()
);

CREATE TABLE IF NOT EXISTS wechat_contacts (
    external_user_id TEXT PRIMARY KEY,
    user_id BIGINT NOT NULL DEFAULT 0,
    role TEXT NOT NULL DEFAULT 'pending',
    context_token_ciphertext TEXT NOT NULL DEFAULT '',
    first_seen_at TIMESTAMPTZ NOT NULL DEFAULT NOW(),
    last_seen_at TIMESTAMPTZ NOT NULL DEFAULT NOW(),
    seen_count BIGINT NOT NULL DEFAULT 1,
    created_at TIMESTAMPTZ NOT NULL DEFAULT NOW(),
    updated_at TIMESTAMPTZ NOT NULL DEFAULT NOW()
);

CREATE INDEX IF NOT EXISTS idx_wechat_contacts_role_user ON wechat_contacts (role, user_id);
