-- The generic webhook. SQLite cannot drop a CHECK in place, so integrations is
-- rebuilt, without one on protocol: CreateIntegration is what decides which
-- protocols exist, and a new one must not need a rebuild again.
CREATE TABLE integrations_new (
    id               TEXT PRIMARY KEY,
    name             TEXT NOT NULL,
    protocol         TEXT NOT NULL,
    topic            TEXT NOT NULL DEFAULT '',
    enabled          INTEGER NOT NULL DEFAULT 1,
    credential_hash  TEXT NOT NULL UNIQUE,
    credential_hint  TEXT NOT NULL,
    credential_scope TEXT NOT NULL DEFAULT 'write' CHECK (credential_scope = 'write'),
    created_at       INTEGER NOT NULL,
    rotated_at       INTEGER,
    last_received_at INTEGER,
    -- webhook only: which payload fields fill the message, as JSON
    mapping          TEXT NOT NULL DEFAULT ''
);
INSERT INTO integrations_new (id, name, protocol, topic, enabled, credential_hash, credential_hint, credential_scope, created_at, rotated_at, last_received_at)
    SELECT id, name, protocol, topic, enabled, credential_hash, credential_hint, credential_scope, created_at, rotated_at, last_received_at FROM integrations;
DROP TABLE integrations;
ALTER TABLE integrations_new RENAME TO integrations;

-- The last payload each webhook integration received, so the admin can pick
-- fields from it. Only the admin reads it; it expires like a message.
CREATE TABLE webhook_samples (
    integration_id TEXT PRIMARY KEY REFERENCES integrations(id) ON DELETE CASCADE,
    received_at    INTEGER NOT NULL,
    content_type   TEXT NOT NULL,
    body           TEXT NOT NULL
);
