package app_test

import (
	"bytes"
	"context"
	"encoding/json"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"testing"

	"recapito/server/internal/app"
)

func run(t *testing.T, db string, args ...string) (int, string, string) {
	t.Helper()
	var out, errb bytes.Buffer
	env := map[string]string{"RECAPITO_DB": db}
	code := app.Run(context.Background(), args, func(k string) string { return env[k] }, strings.NewReader(""), &out, &errb)
	return code, out.String(), errb.String()
}

func titles(t *testing.T, c *child, adm map[string]string) map[string]bool {
	t.Helper()
	got := map[string]bool{}
	var after int64
	for {
		status, body, _ := call(t, "GET", fmt.Sprintf("%s/api/v1/messages?after_cursor=%d&limit=200", c.url, after), adm, nil)
		if status != 200 {
			t.Fatalf("list = %d %s", status, body)
		}
		var page struct {
			Messages []struct {
				Title string `json:"title"`
			} `json:"messages"`
			HasMore bool  `json:"has_more"`
			Next    int64 `json:"next_cursor"`
		}
		json.Unmarshal(body, &page)
		for _, m := range page.Messages {
			got[m.Title] = true
		}
		if !page.HasMore {
			return got
		}
		after = page.Next
	}
}

// Intent: the task's "consistent SQLite backup and a restore performed in the
// test". A backup taken from a live server under write load must restore to a
// working server holding exactly the messages that existed when it was taken.
func TestBackupWhileWritingThenRestore(t *testing.T) {
	dir := t.TempDir()
	db := filepath.Join(dir, "live.db")
	setPassword(t, db)
	c := startServer(t, db)
	adm := login(t, c)
	cred := newIntegration(t, c, adm)
	post := func(title string) int {
		status, _, _ := call(t, "POST", c.url+"/api/v1/ingest", map[string]string{"Authorization": "Bearer " + cred},
			map[string]string{"title": title, "text": "body"})
		return status
	}
	for i := 0; i < 20; i++ {
		if s := post(fmt.Sprintf("before-%d", i)); s != 201 {
			t.Fatalf("post = %d", s)
		}
	}

	// Writers keep committing while the backup runs; the backup must still be
	// one snapshot (integrity-checked by Backup itself).
	var wg sync.WaitGroup
	stop := make(chan struct{})
	for w := 0; w < 4; w++ {
		wg.Add(1)
		go func(w int) {
			defer wg.Done()
			for i := 0; ; i++ {
				select {
				case <-stop:
					return
				default:
				}
				post(fmt.Sprintf("during-%d-%d", w, i))
			}
		}(w)
	}
	bak := filepath.Join(dir, "snap.db")
	code, _, errs := run(t, db, "backup", bak)
	close(stop)
	wg.Wait()
	if code != 0 {
		t.Fatalf("backup = %d %s", code, errs)
	}
	if info, err := os.Stat(bak); err != nil || info.Mode().Perm() != 0o600 {
		t.Fatalf("backup file: %v %v; want mode 0600", info, err)
	}
	if code, _, _ := run(t, db, "backup", bak); code == 0 {
		t.Error("backup overwrote an existing file")
	}

	if s := post("after-backup"); s != 201 {
		t.Fatalf("post = %d", s)
	}
	liveTitles := titles(t, c, adm)
	if !liveTitles["after-backup"] {
		t.Fatal("live server lost a message")
	}
	c.kill()

	// Restore into a different path and start a real server on it.
	restored := filepath.Join(dir, "restored.db")
	code, out, errs := run(t, restored, "restore", bak)
	if code != 0 {
		t.Fatalf("restore = %d %s", code, errs)
	}
	if strings.Contains(out, "previous database kept") {
		t.Errorf("nothing existed at the target, but restore reported %q", out)
	}
	c2 := startServer(t, restored)
	adm2 := login(t, c2)
	got := titles(t, c2, adm2)
	for i := 0; i < 20; i++ {
		if !got[fmt.Sprintf("before-%d", i)] {
			t.Errorf("restored database lacks before-%d", i)
		}
	}
	if got["after-backup"] {
		t.Error("restored database holds a message written after the backup")
	}
	// The stored credential hash still accepts the integration's secret.
	status, _, _ := call(t, "POST", c2.url+"/api/v1/ingest", map[string]string{"Authorization": "Bearer " + cred},
		map[string]string{"title": "post-restore", "text": "x"})
	if status != 201 {
		t.Errorf("source credential after restore = %d, want 201", status)
	}
	c2.kill()

	// Restoring over an existing database moves it aside instead of deleting it.
	code, out, errs = run(t, db, "restore", bak)
	if code != 0 || !strings.Contains(out, "previous database kept as "+db+".pre-restore-") {
		t.Fatalf("restore over live = %d %q %q", code, out, errs)
	}
	matches, _ := filepath.Glob(db + ".pre-restore-*")
	if len(matches) == 0 {
		t.Error("previous database was not kept")
	}
}

// Intent: container operators back up and restore through standard streams,
// because a container's paths are not the host's.
func TestBackupAndRestoreThroughStandardStreams(t *testing.T) {
	dir := t.TempDir()
	db := filepath.Join(dir, "live.db")
	setPassword(t, db)
	env := map[string]string{"RECAPITO_DB": db}
	var snap, errb bytes.Buffer
	if code := app.Run(context.Background(), []string{"backup", "-"}, func(k string) string { return env[k] }, strings.NewReader(""), &snap, &errb); code != 0 {
		t.Fatalf("backup - = %d %s", code, errb.String())
	}
	if !bytes.HasPrefix(snap.Bytes(), []byte("SQLite format 3\x00")) {
		t.Fatalf("stdout does not start with the SQLite header (%d bytes); status text must go to stderr", snap.Len())
	}
	restored := filepath.Join(dir, "r.db")
	env2 := map[string]string{"RECAPITO_DB": restored}
	var out bytes.Buffer
	if code := app.Run(context.Background(), []string{"restore", "-"}, func(k string) string { return env2[k] }, bytes.NewReader(snap.Bytes()), &out, &errb); code != 0 {
		t.Fatalf("restore - = %d %s", code, errb.String())
	}
	c := startServer(t, restored)
	login(t, c)
	if left, _ := filepath.Glob(filepath.Join(dir, ".*-*")); len(left) != 0 {
		t.Errorf("temporary files left behind: %v", left)
	}
}

// Intent: a bad backup file must be refused before anything is replaced.
func TestRestoreRefusesBadBackups(t *testing.T) {
	dir := t.TempDir()
	db := filepath.Join(dir, "live.db")
	setPassword(t, db)
	before, _ := os.ReadFile(db)

	garbage := filepath.Join(dir, "garbage.db")
	os.WriteFile(garbage, []byte("this is not a database, just long enough to look like a file "+strings.Repeat("x", 200)), 0o600)
	if code, _, _ := run(t, db, "restore", garbage); code == 0 {
		t.Error("restore accepted a non-database file")
	}
	if code, _, _ := run(t, db, "restore", filepath.Join(dir, "missing.db")); code == 0 {
		t.Error("restore accepted a missing file")
	}
	after, _ := os.ReadFile(db)
	if !bytes.Equal(before, after) {
		t.Error("a refused restore changed the live database")
	}
	if m, _ := filepath.Glob(db + ".pre-restore-*"); len(m) != 0 {
		t.Errorf("a refused restore moved files aside: %v", m)
	}
}

func TestHealthcheckCommand(t *testing.T) {
	db := filepath.Join(t.TempDir(), "h.db")
	setPassword(t, db)
	c := startServer(t, db)
	addr := strings.TrimPrefix(c.url, "http://")
	var out, errb bytes.Buffer
	env := map[string]string{"RECAPITO_ADDR": addr}
	if code := app.Run(context.Background(), []string{"healthcheck"}, func(k string) string { return env[k] }, strings.NewReader(""), &out, &errb); code != 0 {
		t.Fatalf("healthcheck on running server = %d %s", code, errb.String())
	}
	c.kill()
	if code := app.Run(context.Background(), []string{"healthcheck"}, func(k string) string { return env[k] }, strings.NewReader(""), &out, &errb); code == 0 {
		t.Error("healthcheck passed with no server")
	}
}
