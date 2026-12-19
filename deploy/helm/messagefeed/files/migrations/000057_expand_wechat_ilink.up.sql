CREATE TABLE wechat_settings (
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

CREATE TABLE wechat_contacts (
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

CREATE INDEX idx_wechat_contacts_role_user ON wechat_contacts (role, user_id);

CREATE TABLE wechat_send_ledger (
    idempotency_key TEXT PRIMARY KEY,
    client_id TEXT NOT NULL,
    to_user_id TEXT NOT NULL DEFAULT '',
    status TEXT NOT NULL DEFAULT 'intent',
    message_id TEXT NOT NULL DEFAULT '',
    created_at TIMESTAMPTZ NOT NULL DEFAULT NOW(),
    updated_at TIMESTAMPTZ NOT NULL DEFAULT NOW()
);

CREATE INDEX idx_wechat_send_ledger_created_at ON wechat_send_ledger (created_at);

CREATE TABLE wechat_seen_messages (
    message_id TEXT PRIMARY KEY,
    seen_at TIMESTAMPTZ NOT NULL DEFAULT NOW()
);

CREATE INDEX idx_wechat_seen_messages_seen_at ON wechat_seen_messages (seen_at);

CREATE TABLE wechat_quote_cache (
    message_id TEXT PRIMARY KEY,
    svr_id TEXT NOT NULL DEFAULT '',
    from_role TEXT NOT NULL DEFAULT 'user',
    kind TEXT NOT NULL DEFAULT 'text',
    text_content TEXT NOT NULL DEFAULT '',
    media_ref TEXT NOT NULL DEFAULT '',
    created_at TIMESTAMPTZ NOT NULL DEFAULT NOW()
);

CREATE INDEX idx_wechat_quote_cache_svr_id ON wechat_quote_cache (svr_id) WHERE svr_id <> '';
CREATE INDEX idx_wechat_quote_cache_created_at ON wechat_quote_cache (created_at);
