package store

import (
	"context"
	"database/sql"
	"path/filepath"
	"testing"
)

// Intent: a database written by 0.1.0 and 0.2.0 (schema 1) opens with its
// integrations and their credentials intact, and then accepts a webhook.
func TestUpgradeFromSchema1(t *testing.T) {
	ctx := context.Background()
	path := filepath.Join(t.TempDir(), "old.db")
	first, err := migrationFiles.ReadFile("migrations/0001_init.sql")
	if err != nil {
		t.Fatal(err)
	}
	db, err := sql.Open("sqlite", path)
	if err != nil {
		t.Fatal(err)
	}
	for _, q := range []string{
		string(first),
		"CREATE TABLE schema_migrations (version INTEGER PRIMARY KEY, name TEXT NOT NULL, applied_at INTEGER NOT NULL)",
		"INSERT INTO schema_migrations VALUES (1,'0001_init.sql',1)",
		"INSERT INTO messages VALUES (1,'msg_old','int_old','ntfy',1,3,'t','x','{}',42)",
		"INSERT INTO devices VALUES ('dev_old','Pixel','android','devhash','read',5,6,NULL)",
		"INSERT INTO integrations VALUES ('int_old','Kuma','ntfy','alerts',1,'hash','ab12','write',5,6,7)",
	} {
		if _, err := db.ExecContext(ctx, q); err != nil {
			t.Fatal(err)
		}
	}
	if err := db.Close(); err != nil {
		t.Fatal(err)
	}

	st, err := Open(path)
	if err != nil {
		t.Fatal(err)
	}
	defer st.Close()
	got, err := st.Integration(ctx, "int_old")
	if err != nil {
		t.Fatal(err)
	}
	if got.Name != "Kuma" || got.Protocol != "ntfy" || got.Topic != "alerts" || !got.Enabled || got.CredentialHint != "ab12" ||
		got.CreatedAt.UnixMilli() != 5 || got.RotatedAt.UnixMilli() != 6 || got.LastReceivedAt.UnixMilli() != 7 || got.Mapping != nil {
		t.Errorf("integration after upgrade: %+v", got)
	}
	var hash string
	if err := st.db.QueryRow("SELECT credential_hash FROM integrations WHERE id = 'int_old'").Scan(&hash); err != nil || hash != "hash" {
		t.Errorf("credential hash = %q, %v", hash, err)
	}
	if devs, err := st.Devices(ctx); err != nil || len(devs) != 1 || devs[0].Name != "Pixel" || devs[0].CanCreateIntegrations {
		t.Errorf("devices after upgrade = %+v, %v", devs, err)
	}
	var held int
	if err := st.db.QueryRow("SELECT total_bytes FROM source_stats WHERE integration_id = 'int_old'").Scan(&held); err != nil || held != 42 {
		t.Errorf("bytes held by the old source = %d, %v", held, err)
	}
	if set, err := st.Settings(ctx); err != nil || set.MaxAttachmentBytes != DefaultMaxAttachmentBytes {
		t.Errorf("settings after upgrade = %+v, %v", set, err)
	}
	if _, _, err := st.CreateIntegration(ctx, "Alerts", "webhook", ""); err != nil {
		t.Errorf("create webhook after upgrade: %v", err)
	}
}
