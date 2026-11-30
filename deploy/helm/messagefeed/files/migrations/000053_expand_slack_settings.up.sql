CREATE TABLE slack_settings (
    id INTEGER PRIMARY KEY CHECK (id = 1),
    bot_token_ciphertext TEXT NOT NULL,
    app_token_ciphertext TEXT NOT NULL,
    team_id TEXT NOT NULL,
    bot_user_id TEXT NOT NULL
);
