package app_test

import (
	"bufio"
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net"
	"net/http"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"sync"
	"sync/atomic"
	"syscall"
	"testing"
	"time"

	"recapito/server/internal/app"
)

const childEnv = "RECAPITO_TEST_CHILD"

// TestMain lets the test binary act as the real server process: the same
// app.Run entry point as cmd/recapito, started as a child we can SIGKILL.
func TestMain(m *testing.M) {
	if os.Getenv(childEnv) == "1" {
		ctx, stop := notifyContext()
		defer stop()
		os.Exit(app.Run(ctx, os.Args[len(os.Args)-1:], os.Getenv, os.Stdin, os.Stdout, os.Stderr))
	}
	os.Exit(m.Run())
}

const password = "correct horse battery staple"

type child struct {
	cmd    *exec.Cmd
	url    string
	stderr *syncBuf
}

type syncBuf struct {
	mu sync.Mutex
	b  bytes.Buffer
}

func (s *syncBuf) Write(p []byte) (int, error) { s.mu.Lock(); defer s.mu.Unlock(); return s.b.Write(p) }
func (s *syncBuf) String() string              { s.mu.Lock(); defer s.mu.Unlock(); return s.b.String() }

func setPassword(t *testing.T, db string) {
	t.Helper()
	var out, errb bytes.Buffer
	env := map[string]string{"RECAPITO_DB": db}
	code := app.Run(context.Background(), []string{"set-admin-password", "admin"}, func(k string) string { return env[k] },
		strings.NewReader(password+"\n"), &out, &errb)
	if code != 0 {
		t.Fatalf("set-admin-password = %d %s", code, errb.String())
	}
}

func startServer(t *testing.T, db string, extraEnv ...string) *child {
	t.Helper()
	cmd := exec.Command(os.Args[0], "serve")
	cmd.Env = append(os.Environ(), childEnv+"=1", "RECAPITO_DB="+db, "RECAPITO_ADDR=127.0.0.1:0",
		"RECAPITO_SECURE_COOKIES=false", "RECAPITO_SOURCE_RATE_PER_MIN=600000", "RECAPITO_SOURCE_BURST=100000",
		"RECAPITO_IP_RATE_PER_MIN=600000", "RECAPITO_IP_BURST=100000", "RECAPITO_SECURITY_ALERTS=false")
	cmd.Env = append(cmd.Env, extraEnv...)
	stderr := &syncBuf{}
	cmd.Stderr = stderr
	stdout, _ := cmd.StdoutPipe()
	if err := cmd.Start(); err != nil {
		t.Fatal(err)
	}
	c := &child{cmd: cmd, stderr: stderr}
	t.Cleanup(func() { cmd.Process.Kill(); cmd.Wait() })
	line, err := bufio.NewReader(stdout).ReadString('\n')
	if err != nil {
		t.Fatalf("server did not start: %v\nstderr: %s", err, stderr.String())
	}
	c.url = "http://" + strings.TrimSpace(strings.TrimPrefix(line, "listening "))
	return c
}

func (c *child) kill() {
	c.cmd.Process.Signal(syscall.SIGKILL)
	c.cmd.Wait()
}

func call(t testing.TB, method, url string, hdr map[string]string, body any) (int, []byte, http.Header) {
	t.Helper()
	var rd io.Reader
	if body != nil {
		b, _ := json.Marshal(body)
		rd = bytes.NewReader(b)
	}
	req, _ := http.NewRequest(method, url, rd)
	for k, v := range hdr {
		req.Header.Set(k, v)
	}
	res, err := http.DefaultClient.Do(req)
	if err != nil {
		return 0, nil, nil
	}
	defer res.Body.Close()
	b, _ := io.ReadAll(res.Body)
	return res.StatusCode, b, res.Header
}

func login(t *testing.T, c *child) map[string]string {
	t.Helper()
	status, body, h := call(t, "POST", c.url+"/api/v1/admin/login", nil, map[string]string{"username": "admin", "password": password})
	if status != 200 {
		t.Fatalf("login = %d %s", status, body)
	}
	var out struct {
		CSRF string `json:"csrf_token"`
	}
	json.Unmarshal(body, &out)
	cookie := strings.SplitN(h.Get("Set-Cookie"), ";", 2)[0]
	return map[string]string{"Cookie": cookie, "X-CSRF-Token": out.CSRF}
}

func newIntegration(t *testing.T, c *child, adm map[string]string) string {
	t.Helper()
	status, body, _ := call(t, "POST", c.url+"/api/v1/admin/integrations", adm, map[string]string{"name": "Kuma", "protocol": "ntfy", "topic": "alerts"})
	if status != 201 {
		t.Fatalf("create integration = %d %s", status, body)
	}
	var out struct {
		Credential string `json:"credential"`
	}
	json.Unmarshal(body, &out)
	return out.Credential
}

// Intent: "restart-during-receive" - every message the server answered 201 for
// survives a SIGKILL while other receives are still in flight, exactly once, with the cursor it was given.
func TestRestartDuringReceive(t *testing.T) {
	db := filepath.Join(t.TempDir(), "r.db")
	setPassword(t, db)
	c := startServer(t, db)
	adm := login(t, c)
	cred := newIntegration(t, c, adm)

	type ack struct {
		ID     string `json:"id"`
		Cursor int64  `json:"cursor"`
		Title  string `json:"-"`
	}
	var mu sync.Mutex
	var acked []ack
	var sent []string
	var inflight, answered atomic.Int64
	var wg sync.WaitGroup
	stop := make(chan struct{})
	for w := 0; w < 8; w++ {
		wg.Add(1)
		go func(w int) {
			defer wg.Done()
			for i := 0; ; i++ {
				select {
				case <-stop:
					return
				default:
				}
				title := fmt.Sprintf("w%d-%d", w, i)
				mu.Lock()
				sent = append(sent, title)
				mu.Unlock()
				inflight.Add(1)
				status, body, _ := call(t, "POST", c.url+"/api/v1/ingest", map[string]string{"Authorization": "Bearer " + cred},
					map[string]string{"title": title, "text": "payload"})
				inflight.Add(-1)
				if status != 201 {
					continue
				}
				answered.Add(1)
				a := ack{Title: title}
				json.Unmarshal(body, &a)
				mu.Lock()
				acked = append(acked, a)
				mu.Unlock()
			}
		}(w)
	}
	// Requests whose body is only partly sent are being received by the server when
	// it is killed. With Expect: 100-continue the server answers "100 Continue" only
	// when its handler starts reading the body, so receiving that interim response
	// proves a handler is mid-receive; no final response may follow before the kill.
	const stalledN = 3
	addr := strings.TrimPrefix(c.url, "http://")
	stalled := make([]net.Conn, stalledN)
	readers := make([]*bufio.Reader, stalledN)
	for i := range stalled {
		conn, err := net.Dial("tcp", addr)
		if err != nil {
			t.Fatal(err)
		}
		defer conn.Close()
		fmt.Fprintf(conn, "POST /api/v1/ingest HTTP/1.1\r\nHost: x\r\nAuthorization: Bearer %s\r\nContent-Type: application/json\r\nExpect: 100-continue\r\nContent-Length: 500\r\n\r\n", cred)
		conn.SetReadDeadline(time.Now().Add(10 * time.Second))
		br := bufio.NewReader(conn)
		resp, err := http.ReadResponse(br, nil)
		if err != nil || resp.StatusCode != http.StatusContinue {
			t.Fatalf("stalled request %d: no 100 Continue from the server (%v, %v)", i, resp, err)
		}
		readers[i] = br
		fmt.Fprintf(conn, "{\"text\":\"%s%d\"", stalledText, i)
		stalled[i] = conn
	}
	deadline := time.Now().Add(15 * time.Second)
	time.Sleep(200 * time.Millisecond)
	for i, conn := range stalled {
		conn.SetReadDeadline(time.Now().Add(50 * time.Millisecond))
		// The same buffered reader that consumed the interim response, so bytes it
		// already holds cannot be missed.
		if n, err := readers[i].Read(make([]byte, 1)); n != 0 || !isTimeout(err) {
			t.Fatalf("stalled request %d was answered before the kill (read %d bytes, %v)", i, n, err)
		}
	}
	// Kill only once receives have been answered and the partial requests are held.
	for answered.Load() < 20 {
		if time.Now().After(deadline) {
			t.Fatalf("too few answered receives (%d)", answered.Load())
		}
		time.Sleep(time.Millisecond)
	}
	inflightAtKill := inflight.Load()
	c.kill()
	close(stop)
	wg.Wait()
	t.Logf("killed with %d requests in flight after %d acknowledged", inflightAtKill, len(acked))

	c2 := startServer(t, db)
	adm2 := login(t, c2)
	stored := map[string]int64{}
	titles := map[string]int{}
	var after int64
	for {
		status, body, _ := call(t, "GET", fmt.Sprintf("%s/api/v1/messages?after_cursor=%d&limit=200", c2.url, after), adm2, nil)
		if status != 200 {
			t.Fatalf("list = %d %s", status, body)
		}
		var page struct {
			Messages []struct {
				ID     string `json:"id"`
				Cursor int64  `json:"cursor"`
				Title  string `json:"title"`
			} `json:"messages"`
			HasMore bool  `json:"has_more"`
			Next    int64 `json:"next_cursor"`
		}
		json.Unmarshal(body, &page)
		for _, m := range page.Messages {
			if _, dup := stored[m.ID]; dup {
				t.Fatalf("message id %s stored twice", m.ID)
			}
			stored[m.ID] = m.Cursor
			titles[m.Title]++
		}
		if !page.HasMore {
			break
		}
		after = page.Next
	}
	submitted := map[string]bool{}
	for _, tl := range sent {
		submitted[tl] = true
	}
	for tl := range titles {
		if strings.Contains(tl, stalledText) {
			t.Fatalf("a request that was never fully received was stored: %q", tl)
		}
	}
	for tl, n := range titles {
		if n != 1 {
			t.Fatalf("submitted message %q stored %d times", tl, n)
		}
		if !submitted[tl] {
			t.Fatalf("stored message %q was never submitted", tl)
		}
	}
	var maxAck int64
	for _, a := range acked {
		cur, ok := stored[a.ID]
		if !ok {
			t.Fatalf("acknowledged message %s (%s, cursor %d) missing after restart", a.ID, a.Title, a.Cursor)
		}
		if cur != a.Cursor {
			t.Fatalf("message %s cursor %d after restart, acknowledged as %d", a.ID, cur, a.Cursor)
		}
		if a.Cursor > maxAck {
			maxAck = a.Cursor
		}
	}
	// The restarted server keeps numbering above everything it handed out.
	cred2 := newIntegration(t, c2, adm2)
	_, body, _ := call(t, "POST", c2.url+"/api/v1/ingest", map[string]string{"Authorization": "Bearer " + cred2}, map[string]string{"text": "after restart"})
	var a ack
	json.Unmarshal(body, &a)
	if a.Cursor <= maxAck {
		t.Fatalf("cursor after restart %d does not exceed acknowledged max %d", a.Cursor, maxAck)
	}
}

// Intent: "random write-only source credentials; separate revocable phone credentials" on the real process,
// and "hashed ... shown once": the live database and WAL never hold a plaintext credential.
func TestCredentialIsolationOnRealBinary(t *testing.T) {
	db := filepath.Join(t.TempDir(), "r.db")
	setPassword(t, db)
	c := startServer(t, db)
	adm := login(t, c)
	src := newIntegration(t, c, adm)

	var listed struct {
		Integrations []struct {
			ID string `json:"id"`
		} `json:"integrations"`
	}
	_, body, _ := call(t, "GET", c.url+"/api/v1/admin/integrations", adm, nil)
	json.Unmarshal(body, &listed)
	intID := listed.Integrations[0].ID

	_, body, _ = call(t, "POST", c.url+"/api/v1/admin/devices/pairing-token", adm, nil)
	var pt struct {
		Token string `json:"pairing_token"`
	}
	json.Unmarshal(body, &pt)
	_, body, _ = call(t, "POST", c.url+"/api/v1/devices/pair", nil, map[string]string{"pairing_token": pt.Token, "device_name": "Pixel"})
	var dv struct {
		Token  string              `json:"device_token"`
		Device struct{ ID string } `json:"device"`
	}
	json.Unmarshal(body, &dv)

	bearer := func(tok string) map[string]string { return map[string]string{"Authorization": "Bearer " + tok} }
	expect := func(what string, want int, method, path string, hdr map[string]string, body any) {
		t.Helper()
		if got, b, _ := call(t, method, c.url+path, hdr, body); got != want {
			t.Errorf("%s: %d, want %d (%s)", what, got, want, b)
		}
	}
	msg := map[string]string{"text": "hello"}
	expect("source publishes", 201, "POST", "/api/v1/ingest", bearer(src), msg)
	expect("source reads messages", 401, "GET", "/api/v1/messages", bearer(src), nil)
	expect("source opens stream", 401, "GET", "/api/v1/events/stream", bearer(src), nil)
	expect("source as admin", 401, "GET", "/api/v1/admin/integrations", bearer(src), nil)
	expect("device publishes", 401, "POST", "/api/v1/ingest", bearer(dv.Token), msg)
	expect("device as admin", 401, "GET", "/api/v1/admin/devices", bearer(dv.Token), nil)
	expect("device reads", 200, "GET", "/api/v1/messages", bearer(dv.Token), nil)
	expect("admin cookie publishes", 401, "POST", "/api/v1/ingest", adm, msg)

	_, body, _ = call(t, "POST", c.url+"/api/v1/admin/integrations/"+intID+"/rotate", adm, nil)
	var rot struct{ Credential string }
	json.Unmarshal(body, &rot)
	expect("rotated-away credential", 401, "POST", "/api/v1/ingest", bearer(src), msg)
	expect("new credential", 201, "POST", "/api/v1/ingest", bearer(rot.Credential), msg)
	expect("revoke device", 204, "DELETE", "/api/v1/admin/devices/"+dv.Device.ID, adm, nil)
	expect("revoked device reads", 401, "GET", "/api/v1/messages", bearer(dv.Token), nil)

	// Responses after rotation never carry a plaintext credential.
	for _, path := range []string{"/api/v1/admin/integrations", "/api/v1/admin/integrations/" + intID, "/api/v1/messages"} {
		status, b, _ := call(t, "GET", c.url+path, adm, nil)
		if status != 200 {
			t.Fatalf("GET %s = %d %s; an error body proves nothing about leaked credentials", path, status, b)
		}
		for _, secret := range []string{src, rot.Credential, dv.Token, pt.Token} {
			if bytes.Contains(b, []byte(secret)) || bytes.Contains(b, []byte(bare(secret))) {
				t.Errorf("GET %s returned a plaintext credential", path)
			}
		}
	}
	// The database and WAL are scanned while the server still has them open.
	// Both files must be read and hold data: with WAL mode the fresh writes live in
	// the -wal file, so a missing or empty one would make the scan vacuous.
	var all []byte
	for _, p := range []string{db, db + "-wal"} {
		b, err := os.ReadFile(p)
		if err != nil {
			t.Fatalf("cannot read %s: %v", filepath.Base(p), err)
		}
		if len(b) == 0 {
			t.Fatalf("%s is empty, so scanning it proves nothing", filepath.Base(p))
		}
		all = append(all, b...)
	}
	for name, secret := range map[string]string{"original source": src, "rotated source": rot.Credential, "device": dv.Token, "pairing": pt.Token, "session": strings.TrimPrefix(adm["Cookie"], "recapito_session="), "admin password": password} {
		if bytes.Contains(all, []byte(secret)) || bytes.Contains(all, []byte(bare(secret))) {
			t.Errorf("%s credential is stored in plaintext in the live database or WAL", name)
		}
	}
}

// Intent: "connection limits" on the real listener: at the cap new connections wait, freed slots are reused,
// and shutdown still completes while the cap is reached.
func TestConnectionCapAndShutdown(t *testing.T) {
	db := filepath.Join(t.TempDir(), "r.db")
	c := startServer(t, db, "RECAPITO_MAX_CONNECTIONS=2")
	addr := strings.TrimPrefix(c.url, "http://")
	open := func() net.Conn {
		conn, err := net.Dial("tcp", addr)
		if err != nil {
			t.Fatal(err)
		}
		return conn
	}
	ask := func(timeout time.Duration) bool {
		cl := http.Client{Timeout: timeout, Transport: &http.Transport{DisableKeepAlives: true}}
		res, err := cl.Get(c.url + "/healthz")
		if err != nil {
			return false
		}
		res.Body.Close()
		return res.StatusCode == 200
	}
	c1, c2 := open(), open()
	defer c1.Close()
	defer c2.Close()
	time.Sleep(100 * time.Millisecond)
	if ask(500 * time.Millisecond) {
		t.Fatal("a third connection was served while two idle connections held the cap")
	}
	c1.Close()
	if !ask(3 * time.Second) {
		t.Fatal("a freed slot was not reused")
	}
	c3 := open()
	defer c3.Close()
	time.Sleep(100 * time.Millisecond)
	start := time.Now()
	c.cmd.Process.Signal(syscall.SIGTERM)
	done := make(chan error, 1)
	go func() { done <- c.cmd.Wait() }()
	select {
	case err := <-done:
		if err != nil {
			t.Fatalf("server exited with %v during shutdown, want exit status 0", err)
		}
	case <-time.After(9 * time.Second):
		t.Fatal("server did not exit within the shutdown deadline while the connection cap was reached")
	}
	if d := time.Since(start); d > 8*time.Second {
		t.Fatalf("shutdown took %v with the cap reached", d)
	}
}

// Intent: "no bodies or secrets in logs" on the real process, including its startup and shutdown output.
func TestLogsContainNoSecretsOrBodies(t *testing.T) {
	db := filepath.Join(t.TempDir(), "r.db")
	setPassword(t, db)
	c := startServer(t, db)
	adm := login(t, c)
	cred := newIntegration(t, c, adm)
	call(t, "POST", c.url+"/api/v1/ingest?token=QUERY-CANARY-4410", map[string]string{"Authorization": "Bearer " + cred}, map[string]string{"title": "BODY-CANARY-7731", "text": "BODY-CANARY-7731"})
	call(t, "POST", c.url+"/api/v1/ingest", map[string]string{"Authorization": "Bearer rcp_src_PATH-CANARY-9902"}, map[string]string{"text": "BODY-CANARY-7731"})
	call(t, "GET", c.url+"/hooks/slack/PATH-CANARY-9902", nil, nil)
	call(t, "POST", c.url+"/api/v1/admin/login", nil, map[string]string{"username": "admin", "password": "BODY-CANARY-7731"})
	c.cmd.Process.Signal(syscall.SIGTERM)
	c.cmd.Wait()
	logs := c.stderr.String()
	if !strings.Contains(logs, "listening") || !strings.Contains(logs, "route=") {
		t.Fatalf("expected startup and request log lines, got:\n%s", logs)
	}
	for _, s := range []string{cred, strings.TrimPrefix(cred, "rcp_src_"), adm["Cookie"], strings.TrimPrefix(adm["Cookie"], "recapito_session="), adm["X-CSRF-Token"], password, "BODY-CANARY-7731", "QUERY-CANARY-4410", "PATH-CANARY-9902"} {
		if strings.Contains(logs, s) {
			t.Errorf("server log contains %q", s)
		}
	}
}

// Intent: "health endpoint" and the connection limit on the real listener.
func TestHealthAndStartupFailures(t *testing.T) {
	db := filepath.Join(t.TempDir(), "r.db")
	c := startServer(t, db)
	status, body, _ := call(t, "GET", c.url+"/healthz", nil, nil)
	if status != 200 || strings.TrimSpace(string(body)) != `{"status":"ok"}` {
		t.Fatalf("healthz = %d %s", status, body)
	}
	c.kill()

	// A database from a newer binary stops the server instead of risking its data.
	bad := filepath.Join(t.TempDir(), "newer.db")
	setPassword(t, bad)
	cmd := exec.Command(os.Args[0], "serve")
	cmd.Env = append(os.Environ(), childEnv+"=1", "RECAPITO_DB="+bad, "RECAPITO_ADDR=127.0.0.1:0")
	// Poison: a version beyond what this binary knows.
	poison(t, bad)
	out, err := cmd.CombinedOutput()
	if err == nil || !strings.Contains(string(out), "newer") {
		t.Fatalf("server on newer schema: err=%v out=%s", err, out)
	}
}

// Intent: configuration errors name the variable and never start a half-configured server.
func TestBadConfigRefusesToStart(t *testing.T) {
	var out, errb bytes.Buffer
	// The timeout only matters if a bad value is wrongly accepted: the server would then run until stopped.
	ctx, cancel := context.WithTimeout(context.Background(), 3*time.Second)
	defer cancel()
	code := app.Run(ctx, []string{"serve"}, func(k string) string {
		if k == "RECAPITO_MAX_BODY_BYTES" {
			return "lots"
		}
		return ""
	}, strings.NewReader(""), &out, &errb)
	if code != 2 || !strings.Contains(errb.String(), "RECAPITO_MAX_BODY_BYTES") {
		t.Fatalf("code %d stderr %q", code, errb.String())
	}
	code = app.Run(context.Background(), []string{"set-admin-password", "admin"}, func(string) string { return "" }, strings.NewReader("short\n"), &out, &errb)
	if code == 0 {
		t.Fatal("a short admin password must be refused")
	}
}

// bare strips the "rcp_<class>_" prefix: the random part must not appear in storage either.
func bare(token string) string {
	if parts := strings.SplitN(token, "_", 3); strings.HasPrefix(token, "rcp_") && len(parts) == 3 {
		return parts[2]
	}
	return token
}

const stalledText = "STALLED-NEVER-COMPLETE-"

func isTimeout(err error) bool {
	var ne net.Error
	return errors.As(err, &ne) && ne.Timeout()
}
