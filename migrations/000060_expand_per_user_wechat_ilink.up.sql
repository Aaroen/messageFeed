CREATE TABLE IF NOT EXISTS wechat_user_settings (
    user_id BIGINT PRIMARY KEY REFERENCES users(id) ON DELETE CASCADE,
    enabled BOOLEAN NOT NULL DEFAULT FALSE,
    bot_token_ciphertext TEXT NOT NULL DEFAULT '',
    base_url TEXT NOT NULL DEFAULT '',
    bot_id TEXT NOT NULL DEFAULT '',
    status TEXT NOT NULL DEFAULT 'unconfigured',
    external_user_id TEXT NOT NULL DEFAULT '',
    context_token_ciphertext TEXT NOT NULL DEFAULT '',
    poll_cursor TEXT NOT NULL DEFAULT '',
    login_at TIMESTAMPTZ,
    token_expires_at TIMESTAMPTZ,
    last_poll_at TIMESTAMPTZ,
    last_poll_error TEXT NOT NULL DEFAULT '',
    created_at TIMESTAMPTZ NOT NULL DEFAULT NOW(),
    updated_at TIMESTAMPTZ NOT NULL DEFAULT NOW()
);

CREATE INDEX IF NOT EXISTS idx_wechat_user_settings_active
    ON wechat_user_settings (user_id)
    WHERE enabled = TRUE AND bot_token_ciphertext <> '';

INSERT INTO wechat_user_settings (
    user_id,
    enabled,
    bot_token_ciphertext,
    base_url,
    bot_id,
    status,
    external_user_id,
    context_token_ciphertext,
    poll_cursor,
    login_at,
    token_expires_at,
    last_poll_at,
    last_poll_error,
    created_at,
    updated_at
)
SELECT
    target.user_id,
    ws.enabled,
    ws.bot_token_ciphertext,
    ws.base_url,
    ws.bot_id,
    ws.status,
    ws.owner_external_user_id,
    COALESCE(
        (
            SELECT wc.context_token_ciphertext
            FROM wechat_contacts wc
            WHERE wc.external_user_id = ws.owner_external_user_id
              AND wc.user_id = target.user_id
              AND wc.role IN ('owner', 'allowed')
            ORDER BY CASE WHEN wc.role = 'owner' THEN 0 ELSE 1 END, wc.last_seen_at DESC
            LIMIT 1
        ),
        ''
    ),
    ws.poll_cursor,
    ws.login_at,
    ws.token_expires_at,
    ws.last_poll_at,
    ws.last_poll_error,
    ws.created_at,
    ws.updated_at
FROM wechat_settings ws
CROSS JOIN LATERAL (
    SELECT COALESCE(
        NULLIF(ws.owner_user_id, 0),
        (SELECT id FROM users WHERE role = 'owner' ORDER BY id ASC LIMIT 1)
    ) AS user_id
) target
WHERE ws.id = 1
  AND ws.bot_token_ciphertext <> ''
  AND target.user_id IS NOT NULL
ON CONFLICT (user_id) DO NOTHING;
