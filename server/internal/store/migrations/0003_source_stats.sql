-- Bytes held by each source, kept exact by triggers like message_stats, so the
-- storage limit can tell which source fills the space without scanning.
CREATE TABLE source_stats (
    integration_id TEXT PRIMARY KEY,
    total_bytes    INTEGER NOT NULL
);
INSERT INTO source_stats(integration_id, total_bytes)
    SELECT integration_id, SUM(size) FROM messages GROUP BY integration_id;
CREATE TRIGGER messages_source_insert AFTER INSERT ON messages
BEGIN
    INSERT INTO source_stats(integration_id, total_bytes) VALUES (NEW.integration_id, NEW.size)
        ON CONFLICT(integration_id) DO UPDATE SET total_bytes = total_bytes + excluded.total_bytes;
END;
CREATE TRIGGER messages_source_delete AFTER DELETE ON messages
BEGIN
    UPDATE source_stats SET total_bytes = total_bytes - OLD.size WHERE integration_id = OLD.integration_id;
    DELETE FROM source_stats WHERE integration_id = OLD.integration_id AND total_bytes <= 0;
END;

-- The highest cursor the storage limit has removed, for gap detection.
ALTER TABLE message_stats ADD COLUMN evicted_cursor INTEGER NOT NULL DEFAULT 0;
