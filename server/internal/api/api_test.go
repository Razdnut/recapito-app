package api_test

import (
	"bufio"
	"bytes"
	"context"
	"database/sql"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"log/slog"
	"net"
	"net/http"
	"net/http/httptest"
	"path/filepath"
	"slices"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"recapito/server/internal/api"
	"recapito/server/internal/hub"
	"recapito/server/internal/secret"
	"recapito/server/internal/store"

	_ "modernc.org/sqlite"
)

type clock struct {
	mu sync.Mutex
	t  time.Time
}

func (c *clock) Now() time.Time {
	c.mu.Lock()
	defer c.mu.Unlock()
	return c.t
}
func (c *clock) Advance(d time.Duration) {
	c.mu.Lock()
	c.t = c.t.Add(d)
	c.mu.Unlock()
}

const adminPassword = "correct horse battery staple"

type env struct {
	t    *testing.T
	st   *store.Store
	path string // the database file
	ts   *httptest.Server
	clk  *clock
	logs *bytes.Buffer
	hub  *hub.Hub
}

func newEnv(t *testing.T, tweak func(*api.Config)) *env {
	t.Helper()
	clk := &clock{t: time.Date(2026, 12, 21, 8, 0, 0, 0, time.UTC)}
	path := filepath.Join(t.TempDir(), "r.db")
	st, err := store.Open(path, store.WithClock(clk.Now))
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { st.Close() })
	hash, _ := secret.HashPassword(adminPassword)
	if err := st.SetAdmin(context.Background(), "admin", hash); err != nil {
		t.Fatal(err)
	}
	logs := &bytes.Buffer{}
	cfg := api.DefaultConfig()
	cfg.Now = clk.Now
	cfg.Logger = slog.New(slog.NewTextHandler(&lockedWriter{w: logs}, nil))
	cfg.SecureCookies = false // httptest serves plain HTTP; Secure is asserted separately
	cfg.IPRatePerMin, cfg.IPBurst = 100000, 100000
	cfg.SourceRatePerMin, cfg.SourceBurst = 100000, 100000
	cfg.AuthFailPerMin, cfg.AuthFailBurst = 100000, 100000
	cfg.LoginPerMin, cfg.LoginBurst = 100000, 100000
	cfg.ReaderRatePerMin, cfg.ReaderBurst = 100000, 100000
	cfg.SecurityAlerts = false // so that tests count only their own messages
	if tweak != nil {
		tweak(&cfg)
	}
	h := hub.New()
	srv, err := api.New(st, h, cfg)
	if err != nil {
		t.Fatal(err)
	}
	ts := httptest.NewServer(srv.Handler())
	t.Cleanup(ts.Close)
	return &env{t: t, st: st, path: path, ts: ts, clk: clk, logs: logs, hub: h}
}

type lockedWriter struct {
	mu sync.Mutex
	w  io.Writer
}

func (l *lockedWriter) Write(p []byte) (int, error) {
	l.mu.Lock()
	defer l.mu.Unlock()
	return l.w.Write(p)
}

type resp struct {
	Status int
	Header http.Header
	Body   []byte
}

func (r resp) json(t *testing.T) map[string]any {
	t.Helper()
	var m map[string]any
	if err := json.Unmarshal(r.Body, &m); err != nil {
		t.Fatalf("body %q is not JSON: %v", r.Body, err)
	}
	return m
}

type req struct {
	method, path string
	body         any
	bearer       string
	cookie       string
	csrf         string
	header       map[string]string
	raw          io.Reader
}

func (e *env) do(r req) resp {
	e.t.Helper()
	var body io.Reader = r.raw
	if r.body != nil {
		b, _ := json.Marshal(r.body)
		body = bytes.NewReader(b)
	}
	hr, _ := http.NewRequest(r.method, e.ts.URL+r.path, body)
	if r.bearer != "" {
		hr.Header.Set("Authorization", "Bearer "+r.bearer)
	}
	if r.cookie != "" {
		hr.AddCookie(&http.Cookie{Name: "recapito_session", Value: r.cookie})
	}
	if r.csrf != "" {
		hr.Header.Set("X-CSRF-Token", r.csrf)
	}
	for k, v := range r.header {
		hr.Header.Set(k, v)
	}
	res, err := http.DefaultClient.Do(hr)
	if err != nil {
		e.t.Fatal(err)
	}
	defer res.Body.Close()
	b, _ := io.ReadAll(res.Body)
	return resp{Status: res.StatusCode, Header: res.Header, Body: b}
}

type admin struct{ cookie, csrf string }

func (e *env) login() admin {
	e.t.Helper()
	r := e.do(req{method: "POST", path: "/api/v1/admin/login", body: map[string]string{"username": "admin", "password": adminPassword}})
	if r.Status != 200 {
		e.t.Fatalf("login = %d %s", r.Status, r.Body)
	}
	var cookie string
	for _, c := range r.Header.Values("Set-Cookie") {
		if strings.HasPrefix(c, "recapito_session=") {
			cookie = strings.TrimPrefix(strings.SplitN(c, ";", 2)[0], "recapito_session=")
		}
	}
	return admin{cookie: cookie, csrf: r.json(e.t)["csrf_token"].(string)}
}

func (a admin) req(method, path string, body any) req {
	return req{method: method, path: path, body: body, cookie: a.cookie, csrf: a.csrf}
}

func (e *env) createIntegration(a admin, name, protocol string) (id, cred string) {
	e.t.Helper()
	r := e.do(a.req("POST", "/api/v1/admin/integrations", map[string]string{"name": name, "protocol": protocol, "topic": "alerts"}))
	if r.Status != 201 {
		e.t.Fatalf("create integration = %d %s", r.Status, r.Body)
	}
	m := r.json(e.t)
	return m["integration"].(map[string]any)["id"].(string), m["credential"].(string)
}

func (e *env) pairDevice(a admin, name string) (id, token string) {
	e.t.Helper()
	pt := e.do(a.req("POST", "/api/v1/admin/devices/pairing-token", nil))
	if pt.Status != 201 {
		e.t.Fatalf("pairing token = %d %s", pt.Status, pt.Body)
	}
	r := e.do(req{method: "POST", path: "/api/v1/devices/pair", body: map[string]string{
		"pairing_token": pt.json(e.t)["pairing_token"].(string), "device_name": name, "platform": "android"}})
	if r.Status != 201 {
		e.t.Fatalf("pair = %d %s", r.Status, r.Body)
	}
	m := r.json(e.t)
	return m["device"].(map[string]any)["id"].(string), m["device_token"].(string)
}

func (e *env) ingest(cred, title, text string) resp {
	return e.do(req{method: "POST", path: "/api/v1/ingest", bearer: cred, body: map[string]string{"title": title, "text": text}})
}

func wantStatus(t *testing.T, what string, r resp, want int) {
	t.Helper()
	if r.Status != want {
		t.Errorf("%s: status %d, want %d (body %s)", what, r.Status, want, r.Body)
	}
}

// Intent: a phone creates integrations only while the admin allows that phone, and gains nothing else by it.
func TestPhoneCreatesIntegrationsOnlyWhenAllowed(t *testing.T) {
	e := newEnv(t, nil)
	a := e.login()
	id, dev := e.pairDevice(a, "Pixel")
	_, other := e.pairDevice(a, "Tablet")
	create := func(tok, topic string) resp {
		return e.do(req{method: "POST", path: "/api/v1/device/integrations", bearer: tok, body: map[string]string{"name": "Kuma", "protocol": "ntfy", "topic": topic}})
	}
	allow := func(v any) resp {
		return e.do(a.req("PATCH", "/api/v1/admin/devices/"+id, map[string]any{"can_create_integrations": v}))
	}
	allowed := func(tok string) any {
		return e.do(req{method: "GET", path: "/api/v1/device/me", bearer: tok}).json(t)["device"].(map[string]any)["can_create_integrations"]
	}

	wantStatus(t, "a new phone", create(dev, "alerts"), 403)
	if got := allowed(dev); got != false {
		t.Errorf("a new phone is told %v, want false", got)
	}
	wantStatus(t, "a phone allowing itself", e.do(req{method: "PATCH", path: "/api/v1/admin/devices/" + id, bearer: dev, body: map[string]bool{"can_create_integrations": true}}), 401)
	wantStatus(t, "allow without the CSRF token", e.do(req{method: "PATCH", path: "/api/v1/admin/devices/" + id, cookie: a.cookie, body: map[string]bool{"can_create_integrations": true}}), 403)
	wantStatus(t, "allow without a value", allow(nil), 400)
	wantStatus(t, "allow an unknown phone", e.do(a.req("PATCH", "/api/v1/admin/devices/dev_none", map[string]bool{"can_create_integrations": true})), 404)
	wantStatus(t, "allow", allow(true), 200)
	if got := allowed(dev); got != true {
		t.Errorf("an allowed phone is told %v, want true", got)
	}

	r := create(dev, "alerts")
	wantStatus(t, "an allowed phone", r, 201)
	cred, _ := r.json(t)["credential"].(string)
	wantStatus(t, "publishing with the new credential", e.ingest(cred, "t", "x"), 201)
	wantStatus(t, "a topic the server keeps for itself", create(dev, "api"), 400)
	wantStatus(t, "another phone", create(other, "alerts"), 403)
	wantStatus(t, "a source credential", create(cred, "alerts"), 401)
	wantStatus(t, "the allowed phone on the admin list", e.do(req{method: "GET", path: "/api/v1/admin/integrations", bearer: dev}), 401)
	wantStatus(t, "the allowed phone publishing", e.ingest(dev, "t", "x"), 401)

	wantStatus(t, "stop allowing", allow(false), 200)
	wantStatus(t, "a phone no longer allowed", create(dev, "alerts"), 403)
	wantStatus(t, "allow again", allow(true), 200)
	wantStatus(t, "revoke", e.do(a.req("DELETE", "/api/v1/admin/devices/"+id, nil)), 204)
	wantStatus(t, "a revoked phone", create(dev, "alerts"), 401)
	wantStatus(t, "allow a revoked phone", allow(true), 404)
}

// Intent: a deleted integration goes from the phones too: its messages leave the server, an open stream hears of it
// in order, and a phone that was away learns from the ready frame which integrations still exist.
func TestDeletedIntegrationLeavesThePhones(t *testing.T) {
	e := newEnv(t, nil)
	a := e.login()
	gone, src := e.createIntegration(a, "Test", "gotify")
	kept, other := e.createIntegration(a, "Kuma", "gotify")
	_, dev := e.pairDevice(a, "Pixel")
	ready := func() (sseReader, []string) {
		s, closeS, _ := e.openStream(req{path: "/api/v1/events/stream", bearer: dev})
		t.Cleanup(closeS)
		ev, data, err := s.within(3 * time.Second)
		var r struct {
			IntegrationIDs []string `json:"integration_ids"`
		}
		if json.Unmarshal([]byte(data), &r); ev != "ready" || err != nil || r.IntegrationIDs == nil {
			t.Fatalf("first frame = %q %s, %v", ev, data, err)
		}
		return s, r.IntegrationIDs
	}
	s, ids := ready()
	if len(ids) != 2 || !slices.Contains(ids, gone) || !slices.Contains(ids, kept) {
		t.Fatalf("ready names %v, want both integrations", ids)
	}
	wantStatus(t, "publish", e.ingest(src, "", "before"), 201)
	wantStatus(t, "publish", e.ingest(other, "", "other"), 201)
	wantStatus(t, "delete", e.do(a.req("DELETE", "/api/v1/admin/integrations/"+gone, nil)), 204)
	for _, want := range []string{"message", "message", "integration_deleted"} {
		ev, data, err := s.within(3 * time.Second)
		if ev != want || err != nil {
			t.Fatalf("frame = %q %s, %v; want %s", ev, data, err, want)
		}
		if ev == "integration_deleted" && !strings.Contains(data, `"integration_id":"`+gone+`"`) {
			t.Fatalf("integration_deleted = %s", data)
		}
	}
	if left := e.stored(); len(left) != 1 || left[0].Source.IntegrationID != kept {
		t.Fatalf("messages left = %+v, want only those of the other integration", left)
	}
	wantStatus(t, "delete the last one", e.do(a.req("DELETE", "/api/v1/admin/integrations/"+kept, nil)), 204)
	_, ids = ready()
	if len(ids) != 0 {
		t.Fatalf("ready names %v, want none", ids)
	}
}

// Intent: a phone deletes an integration only when the admin allows that phone to manage them.
func TestPhoneDeletesIntegrationsOnlyWhenAllowed(t *testing.T) {
	e := newEnv(t, nil)
	a := e.login()
	id, src := e.createIntegration(a, "Kuma", "gotify")
	devID, dev := e.pairDevice(a, "Pixel")
	del := func(tok, id string) resp {
		return e.do(req{method: "DELETE", path: "/api/v1/device/integrations?id=" + id, bearer: tok})
	}
	wantStatus(t, "a phone not allowed", del(dev, id), 403)
	wantStatus(t, "a source credential", del(src, id), 401)
	wantStatus(t, "publishing after the refusals", e.ingest(src, "", "x"), 201)
	wantStatus(t, "allow", e.do(a.req("PATCH", "/api/v1/admin/devices/"+devID, map[string]bool{"can_create_integrations": true})), 200)
	wantStatus(t, "no id", del(dev, ""), 404)
	wantStatus(t, "an allowed phone", del(dev, id), 204)
	wantStatus(t, "a second time", del(dev, id), 404)
	wantStatus(t, "publishing to the deleted integration", e.ingest(src, "", "x"), 401)
	if left := e.stored(); len(left) != 0 {
		t.Fatalf("messages left = %+v", left)
	}
}

// Intent: "random write-only source credentials; separate revocable phone credentials" - no credential class works as another.
func TestCredentialIsolation(t *testing.T) {
	e := newEnv(t, nil)
	a := e.login()
	_, src := e.createIntegration(a, "Kuma", "ntfy")
	devID, dev := e.pairDevice(a, "Pixel")
	if r := e.ingest(src, "t", "hello"); r.Status != 201 {
		t.Fatalf("source publish = %d %s", r.Status, r.Body)
	}

	// A source credential only writes.
	for _, p := range []struct{ m, path string }{
		{"GET", "/api/v1/messages"}, {"GET", "/api/v1/device/me"}, {"DELETE", "/api/v1/device/me"}, {"GET", "/api/v1/events/stream"},
	} {
		wantStatus(t, "source credential on "+p.m+" "+p.path, e.do(req{method: p.m, path: p.path, bearer: src}), 401)
	}
	wantStatus(t, "source credential as admin", e.do(req{method: "GET", path: "/api/v1/admin/integrations", bearer: src}), 401)

	// A device credential only reads.
	wantStatus(t, "device credential publishing", e.ingest(dev, "t", "x"), 401)
	wantStatus(t, "device credential as admin", e.do(req{method: "GET", path: "/api/v1/admin/devices", bearer: dev}), 401)
	wantStatus(t, "device credential as admin mutation", e.do(req{method: "POST", path: "/api/v1/admin/integrations", bearer: dev, body: map[string]string{"name": "x", "protocol": "ntfy"}}), 401)
	wantStatus(t, "device credential reads", e.do(req{method: "GET", path: "/api/v1/messages", bearer: dev}), 200)

	// An admin session cannot publish as a source or pose as a device.
	wantStatus(t, "admin cookie publishing", e.do(req{method: "POST", path: "/api/v1/ingest", cookie: a.cookie, csrf: a.csrf, body: map[string]string{"text": "x"}}), 401)
	wantStatus(t, "admin cookie on device/me", e.do(req{method: "GET", path: "/api/v1/device/me", cookie: a.cookie}), 401)

	// A pairing token is not a device credential.
	pt := e.do(a.req("POST", "/api/v1/admin/devices/pairing-token", nil)).json(t)["pairing_token"].(string)
	wantStatus(t, "pairing token as device", e.do(req{method: "GET", path: "/api/v1/messages", bearer: pt}), 401)
	wantStatus(t, "source credential as pairing token", e.do(req{method: "POST", path: "/api/v1/devices/pair", body: map[string]string{"pairing_token": src, "device_name": "x"}}), 401)

	// Malformed and absent credentials.
	wantStatus(t, "no credential", e.do(req{method: "POST", path: "/api/v1/ingest", body: map[string]string{"text": "x"}}), 401)
	wantStatus(t, "garbage credential", e.ingest("rcp_src_nope", "t", "x"), 401)

	// Revoking one phone leaves another phone and the source untouched.
	_, dev2 := e.pairDevice(a, "Tablet")
	wantStatus(t, "revoke device", e.do(a.req("DELETE", "/api/v1/admin/devices/"+devID, nil)), 204)
	wantStatus(t, "revoked device reads", e.do(req{method: "GET", path: "/api/v1/messages", bearer: dev}), 401)
	wantStatus(t, "other device still reads", e.do(req{method: "GET", path: "/api/v1/messages", bearer: dev2}), 200)
	wantStatus(t, "source still publishes", e.ingest(src, "t", "again"), 201)

	// A device can revoke only itself.
	wantStatus(t, "self revoke", e.do(req{method: "DELETE", path: "/api/v1/device/me", bearer: dev2}), 204)
	wantStatus(t, "after self revoke", e.do(req{method: "GET", path: "/api/v1/device/me", bearer: dev2}), 401)
}

// Intent: "hashed write-only source credentials shown once" and rotation.
func TestCredentialShownOnceAndRotated(t *testing.T) {
	e := newEnv(t, nil)
	a := e.login()
	id, cred := e.createIntegration(a, "Kuma", "gotify")
	for _, path := range []string{"/api/v1/admin/integrations", "/api/v1/admin/integrations/" + id} {
		r := e.do(a.req("GET", path, nil))
		if bytes.Contains(r.Body, []byte(cred)) || bytes.Contains(r.Body, []byte(strings.TrimPrefix(cred, "rcp_src_"))) {
			t.Errorf("GET %s returned the plaintext credential", path)
		}
	}
	rot := e.do(a.req("POST", "/api/v1/admin/integrations/"+id+"/rotate", nil))
	wantStatus(t, "rotate", rot, 200)
	newCred := rot.json(t)["credential"].(string)
	if newCred == cred {
		t.Fatal("rotation returned the same credential")
	}
	wantStatus(t, "old credential after rotation", e.ingest(cred, "t", "x"), 401)
	wantStatus(t, "new credential", e.ingest(newCred, "t", "x"), 201)
	// A disabled integration refuses its valid credential.
	wantStatus(t, "disable", e.do(a.req("PATCH", "/api/v1/admin/integrations/"+id, map[string]any{"enabled": false})), 200)
	wantStatus(t, "disabled integration", e.ingest(newCred, "t", "x"), 403)
	wantStatus(t, "delete", e.do(a.req("DELETE", "/api/v1/admin/integrations/"+id, nil)), 204)
	wantStatus(t, "deleted integration", e.ingest(newCred, "t", "x"), 401)
}

// Intent: "admin HttpOnly sessions with CSRF".
func TestAdminSessionCookieAndCSRF(t *testing.T) {
	e := newEnv(t, func(c *api.Config) { c.SecureCookies, c.Version = true, "9.8.7" })
	r := e.do(req{method: "POST", path: "/api/v1/admin/login", body: map[string]string{"username": "admin", "password": adminPassword}})
	wantStatus(t, "login", r, 200)
	cookie := r.Header.Get("Set-Cookie")
	for _, attr := range []string{"HttpOnly", "Secure", "SameSite=Lax", "Path=/"} {
		if !strings.Contains(cookie, attr) {
			t.Errorf("Set-Cookie %q lacks %s", cookie, attr)
		}
	}
	if strings.Contains(string(r.Body), strings.TrimPrefix(strings.SplitN(cookie, ";", 2)[0], "recapito_session=")) {
		t.Error("login body leaks the session cookie value")
	}
	a := admin{cookie: strings.TrimPrefix(strings.SplitN(cookie, ";", 2)[0], "recapito_session="), csrf: r.json(t)["csrf_token"].(string)}
	if v := r.json(t)["server_version"]; v != "9.8.7" {
		t.Errorf("login server_version = %v, want 9.8.7", v)
	}

	create := map[string]string{"name": "Kuma", "protocol": "ntfy", "topic": "alerts"}
	wantStatus(t, "mutation without CSRF", e.do(req{method: "POST", path: "/api/v1/admin/integrations", cookie: a.cookie, body: create}), 403)
	wantStatus(t, "mutation with wrong CSRF", e.do(req{method: "POST", path: "/api/v1/admin/integrations", cookie: a.cookie, csrf: "nope", body: create}), 403)
	wantStatus(t, "mutation with CSRF", e.do(a.req("POST", "/api/v1/admin/integrations", create)), 201)
	wantStatus(t, "read without CSRF", e.do(req{method: "GET", path: "/api/v1/admin/integrations", cookie: a.cookie}), 200)
	wantStatus(t, "session endpoint", e.do(req{method: "GET", path: "/api/v1/admin/session", cookie: a.cookie}), 200)
	if v := e.do(req{method: "GET", path: "/api/v1/admin/session", cookie: a.cookie}).json(t)["server_version"]; v != "9.8.7" {
		t.Errorf("session server_version = %v, want 9.8.7", v)
	}
	wantStatus(t, "no cookie", e.do(req{method: "GET", path: "/api/v1/admin/integrations"}), 401)
	wantStatus(t, "settings patch without CSRF", e.do(req{method: "PATCH", path: "/api/v1/admin/settings", cookie: a.cookie, body: map[string]int{"retention_hours": 1}}), 403)

	wantStatus(t, "logout without CSRF", e.do(req{method: "POST", path: "/api/v1/admin/logout", cookie: a.cookie}), 403)
	wantStatus(t, "logout", e.do(a.req("POST", "/api/v1/admin/logout", nil)), 204)
	wantStatus(t, "cookie replay after logout", e.do(req{method: "GET", path: "/api/v1/admin/integrations", cookie: a.cookie}), 401)

	wantStatus(t, "wrong password", e.do(req{method: "POST", path: "/api/v1/admin/login", body: map[string]string{"username": "admin", "password": "wrong wrong wrong"}}), 401)
	wantStatus(t, "unknown user", e.do(req{method: "POST", path: "/api/v1/admin/login", body: map[string]string{"username": "nobody", "password": adminPassword}}), 401)
}

func TestAdminSessionExpires(t *testing.T) {
	e := newEnv(t, nil)
	a := e.login()
	e.clk.Advance(25 * time.Hour)
	wantStatus(t, "expired session", e.do(req{method: "GET", path: "/api/v1/admin/session", cookie: a.cookie}), 401)
}

// Intent: brute-force protection for admin login ("rate limits").
func TestLoginBruteForceIsThrottled(t *testing.T) {
	e := newEnv(t, func(c *api.Config) { c.LoginPerMin, c.LoginBurst = 1, 3 })
	bad := map[string]string{"username": "admin", "password": "wrong wrong wrong"}
	for i := 0; i < 3; i++ {
		wantStatus(t, "bad login", e.do(req{method: "POST", path: "/api/v1/admin/login", body: bad}), 401)
	}
	r := e.do(req{method: "POST", path: "/api/v1/admin/login", body: bad})
	wantStatus(t, "4th bad login", r, 429)
	if r.Header.Get("Retry-After") == "" {
		t.Error("429 lacks Retry-After")
	}
}

// Intent: "size limits".
func TestBodySizeLimit(t *testing.T) {
	e := newEnv(t, func(c *api.Config) { c.MaxBodyBytes = 1024 })
	a := e.login()
	_, src := e.createIntegration(a, "Kuma", "ntfy")
	wantStatus(t, "within limit", e.ingest(src, "t", strings.Repeat("a", 500)), 201)
	wantStatus(t, "over limit", e.ingest(src, "t", strings.Repeat("a", 2000)), 413)
	// Chunked bodies have no Content-Length, so the reader must enforce the cap.
	body := io.MultiReader(strings.NewReader(`{"text":"`), strings.NewReader(strings.Repeat("a", 5000)), strings.NewReader(`"}`))
	hr, _ := http.NewRequest("POST", e.ts.URL+"/api/v1/ingest", io.NopCloser(body))
	hr.Header.Set("Authorization", "Bearer "+src)
	res, err := http.DefaultClient.Do(hr)
	if err != nil {
		t.Fatal(err)
	}
	res.Body.Close()
	if res.StatusCode != 413 {
		t.Errorf("chunked oversize = %d, want 413", res.StatusCode)
	}
	p, _ := e.st.List(context.Background(), store.MessageFilter{})
	if len(p.Messages) != 1 {
		t.Errorf("stored %d messages, want only the one within the limit", len(p.Messages))
	}
}

// Intent: "rate limits" - per credential, with Retry-After; another credential is unaffected.
func TestSourceRateLimit(t *testing.T) {
	e := newEnv(t, func(c *api.Config) { c.SourceRatePerMin, c.SourceBurst = 60, 3 })
	a := e.login()
	_, s1 := e.createIntegration(a, "One", "ntfy")
	_, s2 := e.createIntegration(a, "Two", "gotify")
	for i := 0; i < 3; i++ {
		wantStatus(t, "within burst", e.ingest(s1, "t", "x"), 201)
	}
	r := e.ingest(s1, "t", "x")
	wantStatus(t, "over burst", r, 429)
	if r.Header.Get("Retry-After") == "" {
		t.Error("429 lacks Retry-After")
	}
	wantStatus(t, "other credential", e.ingest(s2, "t", "x"), 201)
	e.clk.Advance(2 * time.Second)
	wantStatus(t, "after refill", e.ingest(s1, "t", "x"), 201)
}

func TestPerAddressRateLimit(t *testing.T) {
	e := newEnv(t, func(c *api.Config) { c.IPRatePerMin, c.IPBurst = 60, 5 })
	var last resp
	for i := 0; i < 6; i++ {
		last = e.do(req{method: "GET", path: "/api/v1/admin/session"})
	}
	wantStatus(t, "6th request in burst of 5", last, 429)
	wantStatus(t, "health is exempt", e.do(req{method: "GET", path: "/healthz"}), 200)
}

// Intent: "message saved before answering" at the store boundary: the answer carries a cursor that is already listed.
func TestAnswerImpliesStored(t *testing.T) {
	e := newEnv(t, nil)
	a := e.login()
	_, src := e.createIntegration(a, "Kuma", "ntfy")
	r := e.ingest(src, "Disk", "90% full")
	wantStatus(t, "ingest", r, 201)
	id := r.json(t)["id"].(string)
	p, _ := e.st.List(context.Background(), store.MessageFilter{})
	if len(p.Messages) != 1 || p.Messages[0].ID != id || p.Messages[0].Text != "90% full" {
		t.Fatalf("stored = %+v, want the acknowledged message %s", p.Messages, id)
	}
	wantStatus(t, "empty message", e.do(req{method: "POST", path: "/api/v1/ingest", bearer: src, body: map[string]string{}}), 400)
	wantStatus(t, "bad priority", e.do(req{method: "POST", path: "/api/v1/ingest", bearer: src, body: map[string]any{"text": "x", "priority": 9}}), 400)
}

// Intent: "health endpoint" - ok without auth, degraded when storage fails.
func TestHealth(t *testing.T) {
	e := newEnv(t, nil)
	wantHealth(t, "healthz", e.do(req{method: "GET", path: "/healthz"}), 200, `{"status":"ok"}`)
	e.st.Close()
	wantHealth(t, "healthz with closed storage", e.do(req{method: "GET", path: "/healthz"}), 503, `{"status":"degraded"}`)
}

// Intent: /healthz answers degraded while the database is locked, as docs/private-api.md says;
// the release check found it answering ok (docs/release-report.md).
func TestHealthDegradedWhileAnotherProcessHoldsTheWriteLock(t *testing.T) {
	e := newEnv(t, nil)
	raw, err := sql.Open("sqlite", "file:"+e.path)
	if err != nil {
		t.Fatal(err)
	}
	defer raw.Close()
	conn, err := raw.Conn(context.Background())
	if err != nil {
		t.Fatal(err)
	}
	defer conn.Close()
	if _, err := conn.ExecContext(context.Background(), "BEGIN IMMEDIATE"); err != nil {
		t.Fatal(err)
	}
	wantHealth(t, "while another connection holds the write lock", e.do(req{method: "GET", path: "/healthz"}), 503, `{"status":"degraded"}`)
	if _, err := conn.ExecContext(context.Background(), "ROLLBACK"); err != nil {
		t.Fatal(err)
	}
	wantHealth(t, "after the lock is released", e.do(req{method: "GET", path: "/healthz"}), 200, `{"status":"ok"}`)
}

// Intent: /healthz answers degraded while the volume is full, as docs/private-api.md says;
// full means less free space than the largest message the server accepts needs.
func TestHealthDegradedWhenTheVolumeCannotHoldTheLargestMessage(t *testing.T) {
	// No test machine's volume has room for a message of 2^60 bytes, so its real free space reads as full.
	e := newEnv(t, func(c *api.Config) { c.MaxBodyBytes = 1 << 60 })
	wantHealth(t, "volume smaller than the body limit needs", e.do(req{method: "GET", path: "/healthz"}), 503, `{"status":"degraded"}`)
}

// Intent: /healthz answers ok outside those conditions: the server's own writes never read as a locked database.
func TestHealthStaysOkWhileTheServerWrites(t *testing.T) {
	e := newEnv(t, nil)
	a := e.login()
	_, src := e.createIntegration(a, "Kuma", "ntfy")
	const writers, perWriter = 4, 50
	var wg sync.WaitGroup
	var acked atomic.Int64
	for w := range writers {
		wg.Go(func() {
			for i := range perWriter {
				hr, _ := http.NewRequest("POST", e.ts.URL+"/api/v1/ingest", strings.NewReader(fmt.Sprintf(`{"text":"w%d-%d"}`, w, i)))
				hr.Header.Set("Authorization", "Bearer "+src)
				if res, err := http.DefaultClient.Do(hr); err == nil {
					if res.StatusCode == 201 {
						acked.Add(1)
					}
					res.Body.Close()
				}
			}
		})
	}
	done := make(chan struct{})
	go func() { wg.Wait(); close(done) }()
	checks := 0
	for writing := true; writing; {
		select {
		case <-done:
			writing = false
		default:
			checks++
			wantHealth(t, fmt.Sprintf("health check %d during writes", checks), e.do(req{method: "GET", path: "/healthz"}), 200, `{"status":"ok"}`)
		}
	}
	if n := acked.Load(); n != writers*perWriter {
		t.Errorf("%d of %d messages acknowledged", n, writers*perWriter)
	}
	if checks < 10 {
		t.Errorf("only %d health checks ran during the writes, too few to overlap them", checks)
	}
}

func wantHealth(t *testing.T, what string, r resp, status int, body string) {
	t.Helper()
	wantStatus(t, what, r, status)
	if got := string(bytes.TrimSpace(r.Body)); got != body {
		t.Errorf("%s: body %s, want %s", what, got, body)
	}
}

// Intent: "no bodies or secrets in logs" - every request path logs route and status only.
func TestLogsContainNoSecretsOrBodies(t *testing.T) {
	e := newEnv(t, func(c *api.Config) { c.MaxBodyBytes = 2048 })
	a := e.login()
	_, src := e.createIntegration(a, "Kuma", "ntfy")
	_, dev := e.pairDevice(a, "Pixel")
	secrets := []string{src, dev, a.cookie, a.csrf, adminPassword, "BODY-CANARY-7731", "QUERY-CANARY-4410", "PATH-CANARY-9902"}
	e.do(req{method: "POST", path: "/api/v1/ingest?token=QUERY-CANARY-4410", bearer: src, body: map[string]string{"title": "BODY-CANARY-7731", "text": "BODY-CANARY-7731"}})
	e.do(req{method: "POST", path: "/api/v1/ingest", bearer: src, body: map[string]string{"text": strings.Repeat("BODY-CANARY-7731", 400)}})
	e.do(req{method: "POST", path: "/api/v1/ingest", bearer: "rcp_src_" + "PATH-CANARY-9902", body: map[string]string{"text": "BODY-CANARY-7731"}})
	e.do(req{method: "POST", path: "/api/v1/ingest", bearer: src, raw: strings.NewReader("{BODY-CANARY-7731")})
	e.do(req{method: "GET", path: "/hooks/discord/PATH-CANARY-9902?wait=QUERY-CANARY-4410"})
	e.do(req{method: "GET", path: "/api/v1/messages?q=QUERY-CANARY-4410", bearer: dev})
	e.do(req{method: "POST", path: "/api/v1/admin/login", body: map[string]string{"username": "admin", "password": "BODY-CANARY-7731"}})
	logs := e.logs.String()
	if !strings.Contains(logs, "route=") {
		t.Fatalf("expected request log lines, got %q", logs)
	}
	for _, s := range secrets {
		if strings.Contains(logs, s) {
			t.Errorf("log output contains %q", s)
		}
	}
}

// Intent: "connection limits" and the private API's stream resume and revocation behavior.
func TestEventStream(t *testing.T) {
	e := newEnv(t, func(c *api.Config) { c.MaxStreamsPerClient = 2; c.HeartbeatInterval = 50 * time.Millisecond })
	a := e.login()
	_, src := e.createIntegration(a, "Kuma", "ntfy")
	devID, dev := e.pairDevice(a, "Pixel")
	for _, txt := range []string{"one", "two", "three"} {
		wantStatus(t, "seed", e.ingest(src, "", txt), 201)
	}

	open := func(query string) (*bufio.Reader, func(), int) {
		hr, _ := http.NewRequest("GET", e.ts.URL+"/api/v1/events/stream"+query, nil)
		hr.Header.Set("Authorization", "Bearer "+dev)
		res, err := http.DefaultClient.Do(hr)
		if err != nil {
			t.Fatal(err)
		}
		return bufio.NewReader(res.Body), func() { res.Body.Close() }, res.StatusCode
	}
	// readFrame returns the next event name and data, skipping nothing.
	readFrame := func(r *bufio.Reader) (event, data string) {
		for {
			line, err := r.ReadString('\n')
			if err != nil {
				t.Fatalf("stream ended: %v", err)
			}
			line = strings.TrimRight(line, "\n")
			switch {
			case strings.HasPrefix(line, "event: "):
				event = strings.TrimPrefix(line, "event: ")
			case strings.HasPrefix(line, "data: "):
				data = strings.TrimPrefix(line, "data: ")
			case line == "" && event != "":
				return
			}
		}
	}

	r1, close1, st := open("?after_cursor=1")
	defer close1()
	if st != 200 {
		t.Fatalf("stream status %d", st)
	}
	if ev, _ := readFrame(r1); ev != "ready" {
		t.Fatalf("first frame = %s, want ready", ev)
	}
	for _, want := range []string{"two", "three"} {
		ev, data := readFrame(r1)
		var m struct{ Text string }
		json.Unmarshal([]byte(data), &m)
		if ev != "message" || m.Text != want {
			t.Fatalf("replay frame = %s %s, want message %q", ev, data, want)
		}
	}
	wantStatus(t, "live", e.ingest(src, "", "four"), 201)
	for {
		ev, data := readFrame(r1)
		if ev == "heartbeat" {
			continue
		}
		var m struct{ Text string }
		json.Unmarshal([]byte(data), &m)
		if ev != "message" || m.Text != "four" {
			t.Fatalf("live frame = %s %s", ev, data)
		}
		break
	}

	// Connection limit: two per device are allowed, a third is refused.
	_, close2, st2 := open("")
	defer close2()
	if st2 != 200 {
		t.Fatalf("second stream = %d", st2)
	}
	_, close3, st3 := open("")
	defer close3()
	if st3 != 429 {
		t.Fatalf("third stream = %d, want 429", st3)
	}

	// Revocation closes open streams promptly.
	wantStatus(t, "revoke", e.do(a.req("DELETE", "/api/v1/admin/devices/"+devID, nil)), 204)
	done := make(chan struct{})
	go func() {
		defer close(done)
		for {
			if _, err := r1.ReadString('\n'); err != nil {
				return
			}
		}
	}()
	select {
	case <-done:
	case <-time.After(3 * time.Second):
		t.Fatal("stream stayed open after the device was revoked")
	}
	_, closeAgain, stAgain := open("")
	defer closeAgain()
	if stAgain != 401 {
		t.Fatalf("reconnect after revoke = %d, want 401", stAgain)
	}
}

// Intent: private API 5.3 - gap_detected when the client's cursor predates retained messages.
func TestListMessagesGapAndFilters(t *testing.T) {
	e := newEnv(t, nil)
	a := e.login()
	_, ntfy := e.createIntegration(a, "N", "ntfy")
	_, slack := e.createIntegration(a, "S", "slack")
	_, dev := e.pairDevice(a, "Pixel")
	e.ingest(ntfy, "", "n1")
	e.clk.Advance(8 * 24 * time.Hour)
	e.ingest(slack, "", "s1")
	e.ingest(ntfy, "", "n2")
	if n, err := e.st.Prune(context.Background()); err != nil || n != 1 {
		t.Fatalf("prune = %d, %v", n, err)
	}
	r := e.do(req{method: "GET", path: "/api/v1/messages?after_cursor=0", bearer: dev}).json(t)
	if r["gap_detected"] != false {
		t.Errorf("after_cursor=0 must not report a gap")
	}
	e.st.ClearMessages(context.Background())
	e.ingest(ntfy, "", "n3")
	r = e.do(req{method: "GET", path: "/api/v1/messages?after_cursor=1", bearer: dev}).json(t)
	if r["gap_detected"] != true {
		t.Errorf("expected gap_detected for a cursor older than the retained range: %v", r)
	}
	r = e.do(req{method: "GET", path: "/api/v1/messages?protocol=slack", bearer: dev}).json(t)
	if n := len(r["messages"].([]any)); n != 0 {
		t.Errorf("protocol filter returned %d messages after clear", n)
	}
	wantStatus(t, "bad cursor", e.do(req{method: "GET", path: "/api/v1/messages?after_cursor=-1", bearer: dev}), 400)
	wantStatus(t, "both cursors", e.do(req{method: "GET", path: "/api/v1/messages?after_cursor=1&before_cursor=5", bearer: dev}), 400)
}

// Intent: admin settings and manual delete from the private API 6.4.
func TestAdminSettingsAndManualDelete(t *testing.T) {
	e := newEnv(t, nil)
	a := e.login()
	_, src := e.createIntegration(a, "Kuma", "ntfy")
	r := e.do(a.req("GET", "/api/v1/admin/settings", nil)).json(t)
	if r["retention_hours"] != float64(168) {
		t.Errorf("default retention_hours = %v, want 168", r["retention_hours"])
	}
	wantStatus(t, "retention 0", e.do(a.req("PATCH", "/api/v1/admin/settings", map[string]int{"retention_hours": 0})), 400)
	wantStatus(t, "storage too small", e.do(a.req("PATCH", "/api/v1/admin/settings", map[string]int{"max_storage_bytes": 10})), 400)
	wantStatus(t, "retention 48", e.do(a.req("PATCH", "/api/v1/admin/settings", map[string]int{"retention_hours": 48})), 200)
	id := e.ingest(src, "", "gone").json(t)["id"].(string)
	e.ingest(src, "", "kept")
	wantStatus(t, "delete one", e.do(a.req("DELETE", "/api/v1/admin/messages/"+id, nil)), 204)
	wantStatus(t, "delete missing", e.do(a.req("DELETE", "/api/v1/admin/messages/"+id, nil)), 404)
	p, _ := e.st.List(context.Background(), store.MessageFilter{})
	if len(p.Messages) != 1 || p.Messages[0].Text != "kept" {
		t.Fatalf("after delete: %+v", p.Messages)
	}
	wantStatus(t, "clear", e.do(a.req("DELETE", "/api/v1/admin/messages", nil)), 204)
	if p, _ = e.st.List(context.Background(), store.MessageFilter{}); len(p.Messages) != 0 {
		t.Fatalf("clear left %d messages", len(p.Messages))
	}
	wantStatus(t, "test message for unknown integration", e.do(a.req("POST", "/api/v1/admin/integrations/missing/test", nil)), 404)
	intID, _ := e.createIntegration(a, "Probe", "slack")
	wantStatus(t, "test message", e.do(a.req("POST", "/api/v1/admin/integrations/"+intID+"/test", nil)), 201)
	p, _ = e.st.List(context.Background(), store.MessageFilter{IntegrationID: intID})
	if len(p.Messages) != 1 || p.Messages[0].Metadata.Extras["test"] != "true" {
		t.Fatalf("test message not stored as a test: %+v", p.Messages)
	}
}

// Intent: private API 5.3 - following next_cursor from after_cursor=0 visits every message exactly once, in order.
func TestCatchUpPagingVisitsEachMessageOnce(t *testing.T) {
	e := newEnv(t, nil)
	a := e.login()
	_, src := e.createIntegration(a, "Kuma", "ntfy")
	_, dev := e.pairDevice(a, "Pixel")
	for i := 0; i < 7; i++ {
		wantStatus(t, "seed", e.ingest(src, "", fmt.Sprintf("m%d", i)), 201)
	}
	var seen []string
	var after int64
	for pages := 0; pages < 10; pages++ {
		r := e.do(req{method: "GET", path: fmt.Sprintf("/api/v1/messages?after_cursor=%d&limit=3", after), bearer: dev}).json(t)
		for _, m := range r["messages"].([]any) {
			seen = append(seen, m.(map[string]any)["text"].(string))
		}
		if r["has_more"] != true {
			break
		}
		after = int64(r["next_cursor"].(float64))
	}
	if got := strings.Join(seen, ","); got != "m0,m1,m2,m3,m4,m5,m6" {
		t.Fatalf("paged messages = %s", got)
	}
}

// Intent: two integrations publish side by side; each message is attributed to the integration whose credential sent it.
func TestMessagesAttributedToTheirOwnIntegration(t *testing.T) {
	e := newEnv(t, nil)
	a := e.login()
	idA, credA := e.createIntegration(a, "Alpha", "ntfy")
	idB, credB := e.createIntegration(a, "Beta", "slack")
	e.ingest(credA, "", "from alpha")
	e.ingest(credB, "", "from beta")
	e.ingest(credA, "", "alpha again")
	for id, want := range map[string][]string{idA: {"from alpha", "alpha again"}, idB: {"from beta"}} {
		r := e.do(a.req("GET", "/api/v1/messages?integration_id="+id, nil)).json(t)
		var got []string
		for _, m := range r["messages"].([]any) {
			mm := m.(map[string]any)
			if mm["source"].(map[string]any)["integration_id"] != id {
				t.Errorf("message %v attributed to %v, want %s", mm["text"], mm["source"], id)
			}
			got = append(got, mm["text"].(string))
		}
		if strings.Join(got, "|") != strings.Join(want, "|") {
			t.Errorf("integration %s messages = %v, want %v", id, got, want)
		}
	}
}

// Intent: "size limits" cover the whole request: trailing data and chunked bodies are rejected on every JSON endpoint.
func TestWholeBodyIsBoundedAndSingleDocument(t *testing.T) {
	e := newEnv(t, func(c *api.Config) { c.MaxBodyBytes = 1024 })
	a := e.login()
	_, src := e.createIntegration(a, "Kuma", "ntfy")
	post := func(path, auth string, body io.Reader, cookie bool) int {
		hr, _ := http.NewRequest("POST", e.ts.URL+path, body)
		if auth != "" {
			hr.Header.Set("Authorization", "Bearer "+auth)
		}
		if cookie {
			hr.AddCookie(&http.Cookie{Name: "recapito_session", Value: a.cookie})
			hr.Header.Set("X-CSRF-Token", a.csrf)
		}
		res, err := http.DefaultClient.Do(hr)
		if err != nil {
			t.Fatal(err)
		}
		res.Body.Close()
		return res.StatusCode
	}
	chunk := func(s string) io.Reader { return io.NopCloser(strings.NewReader(s)) } // no Content-Length: chunked
	if got := post("/api/v1/ingest", src, chunk(`{"text":"ok"} {"text":"second"}`), false); got != 400 {
		t.Errorf("ingest with trailing document = %d, want 400", got)
	}
	if got := post("/api/v1/ingest", src, chunk(`{"text":"ok"}`+strings.Repeat(" ", 5000)), false); got != 413 {
		t.Errorf("ingest with padding past the limit after the first value = %d, want 413", got)
	}
	if got := post("/api/v1/admin/login", "", chunk(`{"username":"admin","password":"x"}`+strings.Repeat(" ", 20000)), false); got != 413 {
		t.Errorf("login padded past the admin body limit = %d, want 413", got)
	}
	if got := post("/api/v1/admin/integrations", "", chunk(`{"name":"N","protocol":"ntfy"} junk`), true); got != 400 {
		t.Errorf("integration create with trailing junk = %d, want 400", got)
	}
}

// Intent: login is admitted before password verification, so every attempt, not just failures, spends the budget.
func TestLoginAttemptsAreBudgetedBeforeVerification(t *testing.T) {
	e := newEnv(t, func(c *api.Config) { c.LoginPerMin, c.LoginBurst = 1, 2 })
	good := map[string]string{"username": "admin", "password": adminPassword}
	wantStatus(t, "attempt 1", e.do(req{method: "POST", path: "/api/v1/admin/login", body: good}), 200)
	wantStatus(t, "attempt 2", e.do(req{method: "POST", path: "/api/v1/admin/login", body: good}), 200)
	r := e.do(req{method: "POST", path: "/api/v1/admin/login", body: good})
	wantStatus(t, "attempt 3 with the right password", r, 429)
	if r.Header.Get("Retry-After") == "" {
		t.Error("429 lacks Retry-After")
	}
}

// Intent: per-credential budgets cover authenticated reads, and the source budget is independent of the reader budget.
func TestReaderCredentialBudgetsAreIndependent(t *testing.T) {
	e := newEnv(t, func(c *api.Config) {
		c.ReaderRatePerMin, c.ReaderBurst = 1, 3
		c.SourceRatePerMin, c.SourceBurst = 1, 3
	})
	a := e.login()
	_, src := e.createIntegration(a, "Kuma", "ntfy")
	e.clk.Advance(time.Hour) // refill every budget the setup spent
	_, dev := e.pairDevice(a, "Pixel")
	e.clk.Advance(time.Hour)
	for i := 0; i < 3; i++ {
		wantStatus(t, "device status within budget", e.do(req{method: "GET", path: "/api/v1/device/me", bearer: dev}), 200)
	}
	r := e.do(req{method: "GET", path: "/api/v1/device/me", bearer: dev})
	wantStatus(t, "device status over budget", r, 429)
	if r.Header.Get("Retry-After") == "" {
		t.Error("429 lacks Retry-After")
	}
	wantStatus(t, "device messages over budget", e.do(req{method: "GET", path: "/api/v1/messages", bearer: dev}), 429)
	for i := 0; i < 3; i++ {
		wantStatus(t, "source publish unaffected by reader budget", e.ingest(src, "", "x"), 201)
	}
	wantStatus(t, "source over its own budget", e.ingest(src, "", "x"), 429)
	for i := 0; i < 3; i++ {
		wantStatus(t, "admin read within budget", e.do(req{method: "GET", path: "/api/v1/admin/settings", cookie: a.cookie}), 200)
	}
	wantStatus(t, "admin read over budget", e.do(req{method: "GET", path: "/api/v1/admin/settings", cookie: a.cookie}), 429)
	other := e.login() // a second session of the same admin has its own budget
	wantStatus(t, "second admin session", e.do(req{method: "GET", path: "/api/v1/admin/settings", cookie: other.cookie}), 200)
}

type sseReader struct {
	t *testing.T
	r *bufio.Reader
}

func (s sseReader) frame() (event, data string, err error) {
	for {
		line, err := s.r.ReadString('\n')
		if err != nil {
			return "", "", err
		}
		line = strings.TrimRight(line, "\n")
		switch {
		case strings.HasPrefix(line, "event: "):
			event = strings.TrimPrefix(line, "event: ")
		case strings.HasPrefix(line, "data: "):
			data = strings.TrimPrefix(line, "data: ")
		case line == "" && event != "":
			return event, data, nil
		}
	}
}

func (e *env) openStream(auth req) (sseReader, func(), int) {
	e.t.Helper()
	hr, _ := http.NewRequest("GET", e.ts.URL+auth.path, nil)
	if auth.bearer != "" {
		hr.Header.Set("Authorization", "Bearer "+auth.bearer)
	}
	if auth.cookie != "" {
		hr.AddCookie(&http.Cookie{Name: "recapito_session", Value: auth.cookie})
	}
	res, err := http.DefaultClient.Do(hr)
	if err != nil {
		e.t.Fatal(err)
	}
	return sseReader{e.t, bufio.NewReader(res.Body)}, func() { res.Body.Close() }, res.StatusCode
}

// within reads the next frame but gives up after d, so a missing event or a stream
// that should have closed fails the test at once instead of at the global timeout.
func (s sseReader) within(d time.Duration) (event, data string, err error) {
	type result struct {
		event, data string
		err         error
	}
	ch := make(chan result, 1)
	go func() {
		ev, da, err := s.frame()
		ch <- result{ev, da, err}
	}()
	select {
	case r := <-ch:
		return r.event, r.data, r.err
	case <-time.After(d):
		return "", "", errTimeout
	}
}

var errTimeout = errors.New("timed out waiting for a stream frame")

// waitClosed reports whether the stream ends within d, ignoring any frames still in flight.
func waitClosed(s sseReader, d time.Duration) bool {
	done := make(chan struct{})
	go func() {
		defer close(done)
		for {
			if _, _, err := s.frame(); err != nil {
				return
			}
		}
	}()
	select {
	case <-done:
		return true
	case <-time.After(d):
		return false
	}
}

// Intent: ended admin sessions and revoked devices get no more frames, even when the revocation did not go through the hub.
func TestStreamsStopAtRevocation(t *testing.T) {
	e := newEnv(t, func(c *api.Config) { c.HeartbeatInterval = time.Hour })
	a := e.login()
	_, src := e.createIntegration(a, "Kuma", "ntfy")
	_, dev := e.pairDevice(a, "Pixel")

	// Admin stream, then logout: the next event must not be delivered and the stream closes.
	as, closeA, st := e.openStream(req{path: "/api/v1/events/stream", cookie: a.cookie})
	defer closeA()
	if st != 200 {
		t.Fatalf("admin stream = %d", st)
	}
	if ev, _, _ := as.frame(); ev != "ready" {
		t.Fatalf("first admin frame = %q", ev)
	}
	wantStatus(t, "logout", e.do(a.req("POST", "/api/v1/admin/logout", nil)), 204)
	wantStatus(t, "publish after logout", e.ingest(src, "", "secret news"), 201)
	for {
		ev, data, err := as.within(3 * time.Second)
		if err == errTimeout {
			t.Fatal("admin stream stayed open after logout")
		}
		if err != nil {
			break
		}
		if ev == "message" {
			t.Fatalf("admin stream delivered %s after logout", data)
		}
	}

	// Device stream, revoked directly in storage (no hub disconnect): the next event ends it undelivered.
	ds, closeD, st := e.openStream(req{path: "/api/v1/events/stream", bearer: dev})
	defer closeD()
	if st != 200 {
		t.Fatalf("device stream = %d", st)
	}
	ds.frame()
	devs, _ := e.st.Devices(context.Background())
	if err := e.st.RevokeDevice(context.Background(), devs[0].ID); err != nil {
		t.Fatal(err)
	}
	wantStatus(t, "publish after revoke", e.ingest(src, "", "more secret news"), 201)
	for {
		ev, data, err := ds.within(3 * time.Second)
		if err == errTimeout {
			t.Fatal("device stream stayed open after revocation")
		}
		if err != nil {
			break
		}
		if ev == "message" {
			t.Fatalf("device stream delivered %s after revocation", data)
		}
	}

	// A device revoked before connecting is refused, and replay is not served either.
	_, _, st = e.openStream(req{path: "/api/v1/events/stream?after_cursor=0", bearer: dev})
	if st != 401 {
		t.Fatalf("revoked device stream = %d, want 401", st)
	}
}

// Intent: the stream's "at-least-once" order guarantee: concurrent publishers never make a lower cursor arrive after a higher one.
// This is a load check of the guarantee; the commit-order lock it protects has no deterministic reproducer, so removing the lock is not caught here.
func TestStreamKeepsCursorOrderUnderConcurrentPublishers(t *testing.T) {
	e := newEnv(t, nil)
	a := e.login()
	_, src := e.createIntegration(a, "Kuma", "ntfy")
	_, dev := e.pairDevice(a, "Pixel")
	s, closeS, _ := e.openStream(req{path: "/api/v1/events/stream", bearer: dev})
	defer closeS()
	s.within(3 * time.Second)
	const n = 50
	var wg sync.WaitGroup
	for i := 0; i < n; i++ {
		wg.Add(1)
		go func(i int) {
			defer wg.Done()
			e.ingest(src, "", fmt.Sprintf("m%d", i))
		}(i)
	}
	var cursors []int64
	for len(cursors) < n {
		ev, data, err := s.within(5 * time.Second)
		if err != nil {
			t.Fatalf("stream gave %d of %d messages: %v", len(cursors), n, err)
		}
		if ev != "message" {
			continue
		}
		var m struct{ Cursor int64 }
		json.Unmarshal([]byte(data), &m)
		cursors = append(cursors, m.Cursor)
	}
	wg.Wait()
	for i := 1; i < len(cursors); i++ {
		if cursors[i] != cursors[i-1]+1 {
			t.Fatalf("stream cursors out of order or skipped: %v", cursors)
		}
	}
}

// Intent: "message saved before answering" when SQLite cannot commit: a retryable 503 with no stored message, never a 2xx.
func TestStorageThatCannotCommitAnswers503(t *testing.T) {
	path := filepath.Join(t.TempDir(), "r.db")
	clk := &clock{t: time.Date(2026, 12, 21, 8, 0, 0, 0, time.UTC)}
	st, err := store.Open(path, store.WithClock(clk.Now), store.WithBusyTimeout(50*time.Millisecond))
	if err != nil {
		t.Fatal(err)
	}
	defer st.Close()
	hash, _ := secret.HashPassword(adminPassword)
	st.SetAdmin(context.Background(), "admin", hash)
	cfg := api.DefaultConfig()
	cfg.Now, cfg.SecureCookies = clk.Now, false
	cfg.LoginPerMin, cfg.LoginBurst, cfg.SecurityAlerts = 1000, 1000, false
	srv, _ := api.New(st, hub.New(), cfg)
	ts := httptest.NewServer(srv.Handler())
	defer ts.Close()
	e := &env{t: t, st: st, ts: ts, clk: clk}
	a := e.login()
	id, src := e.createIntegration(a, "Kuma", "ntfy")

	// A second connection holds the write lock, as a stuck backup or another process would.
	raw, err := sql.Open("sqlite", "file:"+path)
	if err != nil {
		t.Fatal(err)
	}
	defer raw.Close()
	conn, _ := raw.Conn(context.Background())
	defer conn.Close()
	if _, err := conn.ExecContext(context.Background(), "BEGIN IMMEDIATE"); err != nil {
		t.Fatal(err)
	}
	r := e.ingest(src, "", "must not be acknowledged")
	wantStatus(t, "ingest while storage is locked", r, 503)
	if r.Header.Get("Retry-After") == "" {
		t.Error("503 lacks Retry-After")
	}
	if bytes.Contains(r.Body, []byte("SQLITE")) || bytes.Contains(r.Body, []byte("database")) {
		t.Errorf("503 body exposes storage details: %s", r.Body)
	}
	wantStatus(t, "admin test message while locked", e.do(a.req("POST", "/api/v1/admin/integrations/"+id+"/test", nil)), 503)
	conn.ExecContext(context.Background(), "ROLLBACK")
	if p, _ := st.List(context.Background(), store.MessageFilter{}); len(p.Messages) != 0 {
		t.Fatalf("a refused message was stored: %+v", p.Messages)
	}
	wantStatus(t, "ingest after the lock is released", e.ingest(src, "", "now fine"), 201)
}

// Intent: the one-time pairing result is read in the same transaction as the pairing.
func TestPairingReturnsLatestCursor(t *testing.T) {
	e := newEnv(t, nil)
	a := e.login()
	_, src := e.createIntegration(a, "Kuma", "ntfy")
	e.ingest(src, "", "a")
	e.ingest(src, "", "b")
	pt := e.do(a.req("POST", "/api/v1/admin/devices/pairing-token", nil)).json(t)["pairing_token"].(string)
	r := e.do(req{method: "POST", path: "/api/v1/devices/pair", body: map[string]string{"pairing_token": pt, "device_name": "Pixel"}}).json(t)
	if r["latest_cursor"] != float64(2) {
		t.Fatalf("latest_cursor = %v, want 2", r["latest_cursor"])
	}
}

// Intent: only password hashing holds a verification slot; a client that sends its body slowly cannot lock out valid logins.
func TestSlowLoginBodyDoesNotHoldVerificationSlot(t *testing.T) {
	e := newEnv(t, func(c *api.Config) { c.MaxVerifications = 1 })
	conn, err := net.Dial("tcp", strings.TrimPrefix(e.ts.URL, "http://"))
	if err != nil {
		t.Fatal(err)
	}
	defer conn.Close()
	fmt.Fprintf(conn, "POST /api/v1/admin/login HTTP/1.1\r\nHost: x\r\nContent-Type: application/json\r\nContent-Length: 200\r\n\r\n{\"username\":")
	time.Sleep(100 * time.Millisecond) // the handler is now waiting for the rest of the body
	wantStatus(t, "login while another client sends slowly", e.do(req{method: "POST", path: "/api/v1/admin/login",
		body: map[string]string{"username": "admin", "password": adminPassword}}), 200)
}

// Intent: a clear announced between messages is delivered between them, in commit order.
func TestStreamDeliversClearInOrder(t *testing.T) {
	e := newEnv(t, nil)
	a := e.login()
	_, src := e.createIntegration(a, "Kuma", "ntfy")
	s, closeS, _ := e.openStream(req{path: "/api/v1/events/stream", cookie: a.cookie})
	defer closeS()
	s.within(3 * time.Second)
	e.ingest(src, "", "before")
	wantStatus(t, "clear", e.do(a.req("DELETE", "/api/v1/admin/messages", nil)), 204)
	e.ingest(src, "", "after")
	var got []string
	for len(got) < 3 {
		ev, data, err := s.within(3 * time.Second)
		if err != nil {
			t.Fatalf("frames so far %v: %v", got, err)
		}
		if ev == "message" {
			var m struct{ Text string }
			json.Unmarshal([]byte(data), &m)
			ev += ":" + m.Text
		}
		got = append(got, ev)
	}
	if strings.Join(got, ",") != "message:before,messages_cleared,message:after" {
		t.Fatalf("frames = %v", got)
	}
}

// Intent: the phone derives its silence timeout from the server's heartbeat setting, so the ready frame
// must carry the configured interval in whole seconds.
func TestReadyFrameAdvertisesTheConfiguredHeartbeat(t *testing.T) {
	e := newEnv(t, func(c *api.Config) { c.HeartbeatInterval = 90 * time.Second })
	a := e.login()
	_, dev := e.pairDevice(a, "Pixel")
	ds, closeD, st := e.openStream(req{path: "/api/v1/events/stream", bearer: dev})
	defer closeD()
	if st != 200 {
		t.Fatalf("device stream = %d", st)
	}
	ev, data, err := ds.frame()
	if ev != "ready" || err != nil {
		t.Fatalf("first frame = %q, %v", ev, err)
	}
	var ready struct {
		HeartbeatSeconds int `json:"heartbeat_seconds"`
	}
	if err := json.Unmarshal([]byte(data), &ready); err != nil || ready.HeartbeatSeconds != 90 {
		t.Fatalf("ready = %s, want heartbeat_seconds 90", data)
	}
}
