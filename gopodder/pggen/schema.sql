-- Baseline schema, frozen. It only runs on a database without a recorded
-- schema version. Do not edit it: add a numbered file under migrations/.

CREATE TABLE IF NOT EXISTS accounts (
    id TEXT NOT NULL PRIMARY KEY,
    username TEXT NOT NULL UNIQUE,
    pwhash TEXT NOT NULL,
    role TEXT NOT NULL DEFAULT 'standard',
    session_id TEXT,
    session_created BIGINT,
    created_at BIGINT NOT NULL DEFAULT 0,
    last_login BIGINT
);

CREATE TABLE IF NOT EXISTS users (
    username TEXT NOT NULL PRIMARY KEY,
    pwhash TEXT NOT NULL,
    -- session_id and session_created are dropped by migrations/0001.
    session_id TEXT,
    session_created BIGINT,
    account_id TEXT NOT NULL REFERENCES accounts(id),
    last_activity BIGINT,
    share_token TEXT
);

-- One row per logged-in device of a sync login.
CREATE TABLE IF NOT EXISTS user_sessions (
    id TEXT NOT NULL PRIMARY KEY,
    username TEXT NOT NULL REFERENCES users(username) ON DELETE CASCADE,
    created BIGINT NOT NULL
);

CREATE TABLE IF NOT EXISTS devices (
    id TEXT NOT NULL,
    username TEXT NOT NULL,
    caption TEXT,
    type TEXT NOT NULL DEFAULT 'other',
    last_activity BIGINT,
    UNIQUE(id, username)
);

CREATE TABLE IF NOT EXISTS subscriptions (
    username TEXT NOT NULL,
    url TEXT NOT NULL,
    created BIGINT NOT NULL,
    deleted BIGINT,
    UNIQUE(url, username)
);

CREATE TABLE IF NOT EXISTS episodes (
    username TEXT NOT NULL,
    device TEXT,
    podcast TEXT NOT NULL,
    episode TEXT NOT NULL,
    timestamp BIGINT,
    guid TEXT,
    action TEXT NOT NULL,
    started BIGINT,
    position BIGINT,
    total BIGINT,
    modified BIGINT NOT NULL,
    content_hash TEXT NOT NULL DEFAULT '',
    UNIQUE(username, podcast, episode)
);

CREATE TABLE IF NOT EXISTS api_keys (
    id TEXT NOT NULL PRIMARY KEY,
    account_id TEXT NOT NULL REFERENCES accounts(id),
    name TEXT NOT NULL,
    prefix TEXT NOT NULL,
    hash TEXT NOT NULL,
    role TEXT NOT NULL DEFAULT 'standard',
    created_at BIGINT NOT NULL,
    last_used BIGINT
);

CREATE TABLE IF NOT EXISTS settings (
    key TEXT NOT NULL PRIMARY KEY,
    value TEXT NOT NULL
);

CREATE INDEX IF NOT EXISTS idx_accounts_session_id ON accounts(session_id) WHERE session_id IS NOT NULL;
CREATE INDEX IF NOT EXISTS idx_users_session_id ON users(session_id) WHERE session_id IS NOT NULL;
CREATE INDEX IF NOT EXISTS idx_users_account_id ON users(account_id);
CREATE INDEX IF NOT EXISTS idx_user_sessions_username ON user_sessions(username);
CREATE INDEX IF NOT EXISTS idx_devices_username ON devices(username);
CREATE INDEX IF NOT EXISTS idx_subscriptions_username ON subscriptions(username) WHERE deleted IS NULL;
CREATE INDEX IF NOT EXISTS idx_subscriptions_username_created ON subscriptions(username, created);
CREATE INDEX IF NOT EXISTS idx_subscriptions_username_deleted ON subscriptions(username, deleted) WHERE deleted IS NOT NULL;
CREATE INDEX IF NOT EXISTS idx_episodes_username_modified ON episodes(username, modified);
CREATE INDEX IF NOT EXISTS idx_users_share_token ON users(share_token) WHERE share_token IS NOT NULL;
CREATE INDEX IF NOT EXISTS idx_api_keys_account_id ON api_keys(account_id);
CREATE INDEX IF NOT EXISTS idx_api_keys_prefix ON api_keys(prefix);
