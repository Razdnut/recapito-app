package store

import (
	"bytes"
	"context"
	"errors"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"recapito/server/internal/model"
	"recapito/server/internal/secret"
)

type clock struct{ t time.Time }

func (c *clock) now() time.Time          { return c.t }
func (c *clock) advance(d time.Duration) { c.t = c.t.Add(d) }

func newStore(t *testing.T) (*Store, *clock, string) {
	t.Helper()
	path := filepath.Join(t.TempDir(), "r.db")
	clk := &clock{t: time.Date(2026, 12, 21, 8, 0, 0, 0, time.UTC)}
	st, err := Open(path, WithClock(clk.now))
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { st.Close() })
	return st, clk, path
}

func msgFor(integ Integration, text string) model.Message {
	return model.Message{
		Source:   model.SourceInfo{IntegrationID: integ.ID, Protocol: model.Protocol(integ.Protocol), Name: integ.Name},
		Text:     text,
		Priority: model.WebhookDefaultPriority(),
	}
}

// Intent: "SQLite with migrations" - migrations apply once, in order, and a newer database is refused.
func TestMigrationsApplyOnceAndRefuseNewerSchema(t *testing.T) {
	st, _, path := newStore(t)
	ctx := context.Background()
	got, err := st.AppliedMigrations(ctx)
	if err != nil || len(got) != SchemaVersion() || got[0] != 1 {
		t.Fatalf("applied = %v, err %v; want 1..%d", got, err, SchemaVersion())
	}
	if _, err := st.db.Exec("INSERT INTO settings(key,value) VALUES ('keep','1')"); err != nil {
		t.Fatal(err)
	}
	st.Close()

	st2, err := Open(path)
	if err != nil {
		t.Fatalf("reopen: %v", err)
	}
	got2, _ := st2.AppliedMigrations(ctx)
	if len(got2) != len(got) {
		t.Fatalf("reopen re-applied migrations: %v", got2)
	}
	var v string
	if err := st2.db.QueryRow("SELECT value FROM settings WHERE key='keep'").Scan(&v); err != nil || v != "1" {
		t.Fatalf("reopen lost data: %v %q", err, v)
	}
	if _, err := st2.db.Exec("INSERT INTO schema_migrations(version,name,applied_at) VALUES (999,'future.sql',0)"); err != nil {
		t.Fatal(err)
	}
	st2.Close()
	if _, err := Open(path); err == nil || !strings.Contains(err.Error(), "newer") {
		t.Fatalf("Open on newer schema = %v, want refusal", err)
	}
}

// Intent: "hashed write-only source credentials shown once" - no plaintext token or password reaches the file.
func TestCredentialsStoredHashedOnly(t *testing.T) {
	st, _, path := newStore(t)
	ctx := context.Background()
	integ, cred, err := st.CreateIntegration(ctx, "Kuma", "ntfy", "alerts")
	if err != nil {
		t.Fatal(err)
	}
	_, untouched, err := st.CreateIntegration(ctx, "Grafana", "slack", "")
	if err != nil {
		t.Fatal(err)
	}
	_, rotated, err := st.RotateIntegration(ctx, integ.ID)
	if err != nil {
		t.Fatal(err)
	}
	pair, _, err := st.CreatePairingToken(ctx, time.Minute)
	if err != nil {
		t.Fatal(err)
	}
	_, devTok, _, err := st.PairDevice(ctx, pair, "Pixel", "android")
	if err != nil {
		t.Fatal(err)
	}
	pw := "correct horse battery staple"
	hash, _ := secret.HashPassword(pw)
	if err := st.SetAdmin(ctx, "admin", hash); err != nil {
		t.Fatal(err)
	}
	admin, _ := st.AdminByUsername(ctx, "admin")
	sessTok, _, err := st.CreateSession(ctx, admin.ID, admin.PasswordHash, time.Hour)
	if err != nil {
		t.Fatal(err)
	}
	// Close checkpoints the WAL into the main file; scan both in case anything stays behind.
	st.Close()
	var all []byte
	for _, p := range []string{path, path + "-wal"} {
		if b, err := os.ReadFile(p); err == nil {
			all = append(all, b...)
		}
	}
	for name, plain := range map[string]string{"source (replaced by rotation)": cred, "source (never rotated)": untouched, "rotated source": rotated, "pairing": pair, "device": devTok, "session": sessTok, "password": pw} {
		raw := strings.TrimPrefix(strings.TrimPrefix(plain, "rcp_"), "src_")
		if bytes.Contains(all, []byte(plain)) || (len(raw) > 20 && bytes.Contains(all, []byte(raw))) {
			t.Errorf("%s credential found in plaintext in the database file", name)
		}
	}
	if !bytes.Contains(all, []byte(secret.HashToken(rotated))) {
		t.Error("expected the hash of the current credential to be stored")
	}
}

// Intent: messages are kept for 7 days unless the admin chose otherwise.
func TestRetentionDefaultsToSevenDays(t *testing.T) {
	st, clk, _ := newStore(t)
	ctx := context.Background()
	integ, _, _ := st.CreateIntegration(ctx, "Kuma", "ntfy", "alerts")
	set, _ := st.Settings(ctx)
	if set.RetentionHours != 168 {
		t.Fatalf("default retention = %d, want 168", set.RetentionHours)
	}
	old, _ := st.InsertMessage(ctx, msgFor(integ, "old"))
	clk.advance(167*time.Hour + 30*time.Minute)
	young, _ := st.InsertMessage(ctx, msgFor(integ, "young"))
	clk.advance(31 * time.Minute) // old is now 168h01m, young is 31m
	n, err := st.Prune(ctx)
	if err != nil || n != 1 {
		t.Fatalf("Prune = %d, %v; want 1 deleted", n, err)
	}
	page, _ := st.List(ctx, MessageFilter{})
	if len(page.Messages) != 1 || page.Messages[0].ID != young.ID {
		t.Fatalf("remaining = %+v, want only %s (old %s)", page.Messages, young.ID, old.ID)
	}
	// A message just inside the window stays.
	clk.advance(167*time.Hour + 28*time.Minute) // young is 167h59m
	if n, _ := st.Prune(ctx); n != 0 {
		t.Fatalf("pruned a message younger than 7 days")
	}
	// Retention is configurable.
	three := 3
	if _, err := st.UpdateSettings(ctx, &three, nil, nil); err != nil {
		t.Fatal(err)
	}
	page, _ = st.List(ctx, MessageFilter{})
	if len(page.Messages) != 0 {
		t.Fatalf("shortening retention to 3h kept %d messages", len(page.Messages))
	}
}

// Intent: the default changed from 12 hours after 0.1.0; a stored choice, 12
// included, is still the admin's, and changing one field does not store the other.
func TestStoredRetentionOutlivesTheDefault(t *testing.T) {
	st, _, _ := newStore(t)
	ctx := context.Background()
	limit := int64(64 << 20)
	if set, err := st.UpdateSettings(ctx, nil, &limit, nil); err != nil || set.RetentionHours != DefaultRetentionHours {
		t.Fatalf("storage-only change: %+v, %v", set, err)
	}
	var n int
	if err := st.db.QueryRow("SELECT COUNT(*) FROM settings WHERE key = 'retention_hours'").Scan(&n); err != nil || n != 0 {
		t.Fatalf("a storage-only change stored a retention: %d, %v", n, err)
	}
	twelve := 12
	if _, err := st.UpdateSettings(ctx, &twelve, nil, nil); err != nil {
		t.Fatal(err)
	}
	if set, _ := st.Settings(ctx); set.RetentionHours != 12 || set.MaxStorageBytes != limit {
		t.Fatalf("stored choice = %+v, want 12 hours and %d bytes", set, limit)
	}
}

// Intent: "space limit" - the oldest messages go first and the newest is never evicted.
func TestStorageLimitDropsOldestKeepsNewest(t *testing.T) {
	st, _, _ := newStore(t)
	ctx := context.Background()
	integ, _, _ := st.CreateIntegration(ctx, "Kuma", "ntfy", "alerts")
	big := strings.Repeat("x", 300<<10)
	var ids []string
	for i := 0; i < 3; i++ {
		m, err := st.InsertMessage(ctx, msgFor(integ, big))
		if err != nil {
			t.Fatal(err)
		}
		ids = append(ids, m.ID)
	}
	limit := int64(MinMaxStorageBytes) // 1 MiB: three 300 KiB messages fit
	if _, err := st.UpdateSettings(ctx, nil, &limit, nil); err != nil {
		t.Fatal(err)
	}
	if p, _ := st.List(ctx, MessageFilter{}); len(p.Messages) != 3 {
		t.Fatalf("3 x 300KiB under a 1MiB limit: kept %d", len(p.Messages))
	}
	fourth, _ := st.InsertMessage(ctx, msgFor(integ, big)) // 4 x 300KiB > 1MiB
	fifth, _ := st.InsertMessage(ctx, msgFor(integ, big))
	p, _ := st.List(ctx, MessageFilter{})
	var got []string
	for _, m := range p.Messages {
		got = append(got, m.ID)
	}
	if len(got) != 3 || got[0] != ids[2] || got[1] != fourth.ID || got[2] != fifth.ID {
		t.Fatalf("kept %v, want newest three [%s %s %s]", got, ids[2], fourth.ID, fifth.ID)
	}
	if p.OldestAvailable != 3 {
		t.Fatalf("oldest available = %d, want 3", p.OldestAvailable)
	}
}

// Intent: private API 5.3 cursor semantics - catch-up ascends, history descends, expired cursors flag a gap.
func TestCursorPagingAndGap(t *testing.T) {
	st, _, _ := newStore(t)
	ctx := context.Background()
	integ, _, _ := st.CreateIntegration(ctx, "Kuma", "ntfy", "alerts")
	for _, txt := range []string{"a", "b", "c", "d", "e"} {
		if _, err := st.InsertMessage(ctx, msgFor(integ, txt)); err != nil {
			t.Fatal(err)
		}
	}
	p, _ := st.List(ctx, MessageFilter{AfterCursor: 2, Limit: 2})
	if len(p.Messages) != 2 || p.Messages[0].Text != "c" || p.Messages[1].Text != "d" || !p.HasMore {
		t.Fatalf("after 2 limit 2 = %+v hasMore %v", p.Messages, p.HasMore)
	}
	if p, _ = st.List(ctx, MessageFilter{Limit: 2}); p.Messages[0].Text != "a" || p.Messages[1].Text != "b" || !p.HasMore {
		t.Fatalf("default page must ascend from the oldest: %+v", p.Messages)
	}
	p, _ = st.List(ctx, MessageFilter{BeforeCursor: 4, Limit: 10})
	if len(p.Messages) != 3 || p.Messages[0].Text != "c" || p.Messages[2].Text != "a" {
		t.Fatalf("before 4 = %+v", p.Messages)
	}
	p, _ = st.List(ctx, MessageFilter{Query: "D"})
	if len(p.Messages) != 1 || p.Messages[0].Text != "d" {
		t.Fatalf("search D = %+v", p.Messages)
	}
	if _, err := st.DeleteMessage(ctx, p.Messages[0].ID); err != nil {
		t.Fatal(err)
	}
	f, _ := st.InsertMessage(ctx, msgFor(integ, "f"))
	if f.Cursor != 6 {
		t.Fatalf("cursor after delete = %d, want 6 (never reused)", f.Cursor)
	}
	for _, id := range []int64{1, 2} {
		st.db.Exec("DELETE FROM messages WHERE cursor = ?", id)
	}
	p, _ = st.List(ctx, MessageFilter{AfterCursor: 0})
	if p.OldestAvailable != 3 || p.GapDetected {
		t.Fatalf("oldest %d gap %v", p.OldestAvailable, p.GapDetected)
	}
	st.db.Exec("DELETE FROM messages WHERE cursor = 3")
	p, _ = st.List(ctx, MessageFilter{AfterCursor: 1})
	if !p.GapDetected {
		t.Fatalf("after_cursor 1 with oldest %d should report a gap", p.OldestAvailable)
	}
}

// Intent: "per-phone revocable credentials" - a pairing token is single-use and expires.
func TestPairingTokenSingleUseAndExpiry(t *testing.T) {
	st, clk, _ := newStore(t)
	ctx := context.Background()
	tok, _, _ := st.CreatePairingToken(ctx, 10*time.Minute)
	d, cred, _, err := st.PairDevice(ctx, tok, "Pixel", "android")
	if err != nil {
		t.Fatal(err)
	}
	if _, _, _, err := st.PairDevice(ctx, tok, "Other", "android"); err != ErrNotFound {
		t.Fatalf("second use = %v, want ErrNotFound", err)
	}
	if got, err := st.DeviceByCredential(ctx, cred); err != nil || got.ID != d.ID {
		t.Fatalf("lookup = %v, %v", got, err)
	}
	if err := st.RevokeDevice(ctx, d.ID); err != nil {
		t.Fatal(err)
	}
	if _, err := st.DeviceByCredential(ctx, cred); err != ErrNotFound {
		t.Fatalf("revoked lookup = %v", err)
	}
	tok2, _, _ := st.CreatePairingToken(ctx, 10*time.Minute)
	clk.advance(11 * time.Minute)
	if _, _, _, err := st.PairDevice(ctx, tok2, "Late", "android"); err != ErrNotFound {
		t.Fatalf("expired token = %v", err)
	}
	tok3, _, _ := st.CreatePairingToken(ctx, 10*time.Minute)
	if _, _, _, err := st.PairDevice(ctx, tok3, "", "android"); err != ErrInvalid {
		t.Fatalf("invalid name = %v", err)
	}
	if _, _, _, err := st.PairDevice(ctx, tok3, "Retry", "android"); err != nil {
		t.Fatalf("a failed pairing must not spend the token: %v", err)
	}
}

// Intent: one admin account; a password change must not be undone by a login verified earlier.
func TestSingleAdminAndSessionNeedsCurrentPassword(t *testing.T) {
	st, _, _ := newStore(t)
	ctx := context.Background()
	oldHash, _ := secret.HashPassword("first password long")
	if err := st.SetAdmin(ctx, "admin", oldHash); err != nil {
		t.Fatal(err)
	}
	if err := st.SetAdmin(ctx, "other", oldHash); !errors.Is(err, ErrConflict) {
		t.Fatalf("second admin name = %v, want ErrConflict", err)
	}
	adm, _ := st.AdminByUsername(ctx, "admin")
	// A login verified against oldHash, then a reset, then the session insert.
	newHash, _ := secret.HashPassword("second password long")
	if err := st.SetAdmin(ctx, "admin", newHash); err != nil {
		t.Fatal(err)
	}
	if _, _, err := st.CreateSession(ctx, adm.ID, oldHash, time.Hour); !errors.Is(err, ErrNotFound) {
		t.Fatalf("session from a pre-reset login = %v, want ErrNotFound", err)
	}
	if tok, _, err := st.CreateSession(ctx, adm.ID, newHash, time.Hour); err != nil {
		t.Fatal(err)
	} else if err := st.SetAdmin(ctx, "admin", oldHash); err != nil {
		t.Fatal(err)
	} else if _, err := st.SessionByToken(ctx, tok); !errors.Is(err, ErrNotFound) {
		t.Fatalf("session survived a password reset: %v", err)
	}
}

// Intent: "immediate rotation": a write whose source check passed earlier cannot commit after rotation, disable or delete.
func TestSourceInsertRechecksCredentialAtCommit(t *testing.T) {
	st, _, _ := newStore(t)
	ctx := context.Background()
	integ, cred, _ := st.CreateIntegration(ctx, "Kuma", "ntfy", "alerts")
	if _, err := st.InsertSourceMessage(ctx, msgFor(integ, "ok"), cred); err != nil {
		t.Fatal(err)
	}
	_, newCred, _ := st.RotateIntegration(ctx, integ.ID)
	if _, err := st.InsertSourceMessage(ctx, msgFor(integ, "late"), cred); !errors.Is(err, ErrNotFound) {
		t.Fatalf("write with rotated-away credential = %v", err)
	}
	off := false
	st.UpdateIntegration(ctx, integ.ID, nil, &off)
	if _, err := st.InsertSourceMessage(ctx, msgFor(integ, "late"), newCred); !errors.Is(err, ErrNotFound) {
		t.Fatalf("write to disabled integration = %v", err)
	}
	on := true
	st.UpdateIntegration(ctx, integ.ID, nil, &on)
	if p, _ := st.List(ctx, MessageFilter{}); len(p.Messages) != 1 {
		t.Fatalf("stored %d messages, want only the first", len(p.Messages))
	}
	st.DeleteIntegration(ctx, integ.ID)
	if _, err := st.InsertSourceMessage(ctx, msgFor(integ, "late"), newCred); !errors.Is(err, ErrNotFound) {
		t.Fatalf("write to deleted integration = %v", err)
	}
	if p, _ := st.List(ctx, MessageFilter{}); len(p.Messages) != 0 {
		t.Fatalf("stored %d messages after the integration was deleted, want none", len(p.Messages))
	}
}

// Intent: the storage limit uses a maintained total; it must equal the real sum after every kind of delete.
func TestRetainedByteTotalMatchesRows(t *testing.T) {
	st, clk, _ := newStore(t)
	ctx := context.Background()
	integ, _, _ := st.CreateIntegration(ctx, "Kuma", "ntfy", "alerts")
	check := func(when string) {
		t.Helper()
		var stat, sum int64
		st.db.QueryRow("SELECT total_bytes FROM message_stats").Scan(&stat)
		st.db.QueryRow("SELECT COALESCE(SUM(size),0) FROM messages").Scan(&sum)
		if stat != sum {
			t.Fatalf("%s: message_stats %d != sum(size) %d", when, stat, sum)
		}
	}
	var first model.Message
	for i := 0; i < 5; i++ {
		m, _ := st.InsertMessage(ctx, msgFor(integ, strings.Repeat("x", 100*(i+1))))
		if i == 0 {
			first = m
		}
		clk.advance(time.Hour)
	}
	check("after inserts")
	st.DeleteMessage(ctx, first.ID)
	check("after delete")
	clk.advance(10 * time.Hour)
	st.Prune(ctx)
	check("after retention prune")
	other, _, _ := st.CreateIntegration(ctx, "Test", "gotify", "")
	st.InsertMessage(ctx, msgFor(other, "x"))
	st.DeleteIntegration(ctx, other.ID)
	check("after deleting an integration")
	st.ClearMessages(ctx)
	check("after clear")
}

// Intent: "honor literal database paths" - characters SQLite treats as URI syntax stay part of the file name.
func TestOpenUsesLiteralPath(t *testing.T) {
	dir := filepath.Join(t.TempDir(), "a?b#c%20d")
	if err := os.MkdirAll(dir, 0o755); err != nil {
		t.Fatal(err)
	}
	path := filepath.Join(dir, "r.db?mode=ro#frag.db")
	st, err := Open(path)
	if err != nil {
		t.Fatal(err)
	}
	st.Close()
	if _, err := os.Stat(path); err != nil {
		t.Fatalf("database not created at the literal path: %v", err)
	}
}

// Intent: one-time pairing result carries the cursor read in the same transaction.
func TestPairDeviceReturnsCursorFromSameTransaction(t *testing.T) {
	st, _, _ := newStore(t)
	ctx := context.Background()
	integ, _, _ := st.CreateIntegration(ctx, "Kuma", "ntfy", "alerts")
	st.InsertMessage(ctx, msgFor(integ, "a"))
	st.InsertMessage(ctx, msgFor(integ, "b"))
	tok, _, _ := st.CreatePairingToken(ctx, time.Minute)
	_, _, latest, err := st.PairDevice(ctx, tok, "Pixel", "android")
	if err != nil || latest != 2 {
		t.Fatalf("latest = %d, err %v; want 2", latest, err)
	}
}

// Intent: a source that floods the server uses up its own history first: below
// half of the space, the others keep theirs. One source alone may use it all.
func TestStorageLimitProtectsOtherSources(t *testing.T) {
	st, _, _ := newStore(t)
	ctx := context.Background()
	quiet, _, _ := st.CreateIntegration(ctx, "Backup", "webhook", "")
	loud, _, _ := st.CreateIntegration(ctx, "Loud", "webhook", "")
	limit := int64(MinMaxStorageBytes)
	if _, err := st.UpdateSettings(ctx, nil, &limit, nil); err != nil {
		t.Fatal(err)
	}
	put := func(i Integration, n int) {
		for ; n > 0; n-- {
			if _, err := st.InsertMessage(ctx, msgFor(i, strings.Repeat("x", 100<<10))); err != nil {
				t.Fatal(err)
			}
		}
	}
	count := func(i Integration) int {
		p, err := st.List(ctx, MessageFilter{IntegrationID: i.ID})
		if err != nil {
			t.Fatal(err)
		}
		return len(p.Messages)
	}
	put(loud, 30)
	if n := count(loud); n != 10 {
		t.Fatalf("a single source keeps %d messages, want all 10 that fit", n)
	}
	put(quiet, 4)
	put(loud, 100)
	if q, l := count(quiet), count(loud); q != 4 || l != 6 {
		t.Fatalf("quiet keeps %d of 4, loud %d of 6", q, l)
	}
	var stats, rows int64
	if err := st.db.QueryRow("SELECT (SELECT SUM(total_bytes) FROM source_stats), (SELECT SUM(size) FROM messages)").Scan(&stats, &rows); err != nil || stats != rows {
		t.Fatalf("per-source total %d, rows %d, %v", stats, rows, err)
	}
	if err := st.ClearMessages(ctx); err != nil {
		t.Fatal(err)
	}
	if err := st.db.QueryRow("SELECT COUNT(*) FROM source_stats").Scan(&rows); err != nil || rows != 0 {
		t.Fatalf("%d per-source totals left after a clear, %v", rows, err)
	}
}
