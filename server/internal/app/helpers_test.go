package app_test

import (
	"context"
	"database/sql"
	"os/signal"
	"syscall"
	"testing"

	_ "modernc.org/sqlite"
)

func notifyContext() (context.Context, context.CancelFunc) {
	return signal.NotifyContext(context.Background(), syscall.SIGTERM)
}

func poison(t *testing.T, path string) {
	t.Helper()
	db, err := sql.Open("sqlite", "file:"+path)
	if err != nil {
		t.Fatal(err)
	}
	defer db.Close()
	if _, err := db.Exec("INSERT INTO schema_migrations(version,name,applied_at) VALUES (999,'future.sql',0)"); err != nil {
		t.Fatal(err)
	}
}
