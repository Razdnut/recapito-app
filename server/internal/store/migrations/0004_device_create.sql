-- Whether the admin lets this phone create integrations. Off for every phone,
-- those already paired included: a device credential otherwise only reads.
ALTER TABLE devices ADD COLUMN can_create_integrations INTEGER NOT NULL DEFAULT 0;
