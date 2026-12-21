CREATE TABLE admins (
    id            INTEGER PRIMARY KEY,
    username      TEXT NOT NULL UNIQUE,
    password_hash TEXT NOT NULL,
    created_at    INTEGER NOT NULL
);

CREATE TABLE admin_sessions (
    token_hash TEXT PRIMARY KEY,
    admin_id   INTEGER NOT NULL REFERENCES admins(id) ON DELETE CASCADE,
    csrf_token TEXT NOT NULL,
    created_at INTEGER NOT NULL,
    expires_at INTEGER NOT NULL
);
CREATE INDEX admin_sessions_expires ON admin_sessions(expires_at);

-- A credential row's scope names the only thing it may do: 'write' credentials
-- belong to one integration and publish to it, 'read' credentials belong to one
-- device and read messages. No other combination exists.
CREATE TABLE integrations (
    id               TEXT PRIMARY KEY,
    name             TEXT NOT NULL,
    protocol         TEXT NOT NULL CHECK (protocol IN ('ntfy','gotify','discord','slack')),
    topic            TEXT NOT NULL DEFAULT '',
    enabled          INTEGER NOT NULL DEFAULT 1,
    credential_hash  TEXT NOT NULL UNIQUE,
    credential_hint  TEXT NOT NULL,
    credential_scope TEXT NOT NULL DEFAULT 'write' CHECK (credential_scope = 'write'),
    created_at       INTEGER NOT NULL,
    rotated_at       INTEGER,
    last_received_at INTEGER
);

CREATE TABLE pairing_tokens (
    token_hash TEXT PRIMARY KEY,
    created_at INTEGER NOT NULL,
    expires_at INTEGER NOT NULL,
    used_at    INTEGER
);

CREATE TABLE devices (
    id               TEXT PRIMARY KEY,
    name             TEXT NOT NULL,
    platform         TEXT NOT NULL,
    credential_hash  TEXT NOT NULL UNIQUE,
    credential_scope TEXT NOT NULL DEFAULT 'read' CHECK (credential_scope = 'read'),
    created_at       INTEGER NOT NULL,
    last_seen_at     INTEGER NOT NULL,
    revoked_at       INTEGER
);

-- cursor is AUTOINCREMENT so a cursor is never reused after rows are deleted.
CREATE TABLE messages (
    cursor         INTEGER PRIMARY KEY AUTOINCREMENT,
    id             TEXT NOT NULL UNIQUE,
    integration_id TEXT NOT NULL,
    protocol       TEXT NOT NULL,
    received_at    INTEGER NOT NULL,
    priority_rank  INTEGER NOT NULL,
    title          TEXT NOT NULL,
    text           TEXT NOT NULL,
    body_json      TEXT NOT NULL,
    size           INTEGER NOT NULL
);
CREATE INDEX messages_received ON messages(received_at);
CREATE INDEX messages_integration ON messages(integration_id, cursor);

CREATE TABLE settings (
    key   TEXT PRIMARY KEY,
    value TEXT NOT NULL
);

-- message_stats.total_bytes always equals SUM(messages.size). Triggers keep it
-- exact on every insert and delete path, so the storage limit never scans the table.
CREATE TABLE message_stats (
    id          INTEGER PRIMARY KEY CHECK (id = 1),
    total_bytes INTEGER NOT NULL
);
INSERT INTO message_stats(id, total_bytes) VALUES (1, 0);
CREATE TRIGGER messages_stats_insert AFTER INSERT ON messages
BEGIN UPDATE message_stats SET total_bytes = total_bytes + NEW.size WHERE id = 1; END;
CREATE TRIGGER messages_stats_delete AFTER DELETE ON messages
BEGIN UPDATE message_stats SET total_bytes = total_bytes - OLD.size WHERE id = 1; END;
