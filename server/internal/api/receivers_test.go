package api_test

import (
	"bufio"
	"bytes"
	"context"
	"encoding/base64"
	"encoding/json"
	"io"
	"mime/multipart"
	"net/http"
	"os"
	"path/filepath"
	"sort"
	"strings"
	"testing"
	"time"
)

type fixture struct {
	Request struct {
		Method  string            `json:"method"`
		Path    string            `json:"path"`
		Headers map[string]string `json:"headers"`
		Body    string            `json:"body"`
	} `json:"request"`
	Response struct {
		Status int    `json:"status"`
		Body   string `json:"body"`
	} `json:"response"`
}

func loadFixtures(t *testing.T, dir string) (names []string, fx map[string]fixture) {
	t.Helper()
	paths, err := filepath.Glob(filepath.Join("..", "..", "testdata", "fixtures", dir, "*.json"))
	if err != nil || len(paths) == 0 {
		t.Fatalf("no fixtures in %s: %v", dir, err)
	}
	sort.Strings(paths)
	fx = map[string]fixture{}
	for _, p := range paths {
		raw, err := os.ReadFile(p)
		if err != nil {
			t.Fatal(err)
		}
		var f fixture
		if err := json.Unmarshal(raw, &f); err != nil {
			t.Fatalf("%s: %v", p, err)
		}
		names = append(names, filepath.Base(p))
		fx[filepath.Base(p)] = f
	}
	return
}

// send issues a raw request with chosen headers; the shared do helper only sets Bearer.
func (e *env) send(method, path string, hdr map[string]string, body string) resp {
	e.t.Helper()
	hr, err := http.NewRequest(method, e.ts.URL+path, strings.NewReader(body))
	if err != nil {
		e.t.Fatal(err)
	}
	for k, v := range hdr {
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

// replay sends a recorded request with the fixture's placeholder credential swapped for cred.
func (e *env) replay(f fixture, placeholder, cred string) resp {
	hdr := map[string]string{}
	for k, v := range f.Request.Headers {
		hdr[k] = strings.ReplaceAll(v, placeholder, cred)
	}
	return e.send(f.Request.Method, strings.ReplaceAll(f.Request.Path, placeholder, cred), hdr, f.Request.Body)
}

func jsonLines(t *testing.T, b []byte) []map[string]any {
	t.Helper()
	var out []map[string]any
	for _, l := range strings.Split(strings.TrimSpace(string(b)), "\n") {
		if l == "" {
			continue
		}
		var m map[string]any
		if err := json.Unmarshal([]byte(l), &m); err != nil {
			t.Fatalf("line %q is not JSON: %v", l, err)
		}
		out = append(out, m)
	}
	return out
}

// storedMessages reads what a paired phone would catch up on.
func (e *env) storedMessages(a admin) []map[string]any {
	e.t.Helper()
	_, dev := e.pairDevice(a, "Pixel")
	r := e.do(req{method: "GET", path: "/api/v1/messages", bearer: dev})
	wantStatus(e.t, "list messages", r, 200)
	var out []map[string]any
	for _, m := range r.json(e.t)["messages"].([]any) {
		out = append(out, m.(map[string]any))
	}
	return out
}

// Intent (SCR-22 piece 3): "tests replay piece 1 fixtures" - each recorded ntfy
// 2.38.4 request gets the recorded status and the recorded message fields.
func TestReplayNtfyFixtures(t *testing.T) {
	e := newEnv(t, nil)
	a := e.login()
	_, cred := e.createIntegration(a, "Kuma", "ntfy")
	names, fx := loadFixtures(t, "ntfy")
	const ph = "tk_fixture_ntfy_token"
	for _, n := range names {
		f := fx[n]
		got := e.replay(f, ph, cred)
		if got.Status != f.Response.Status {
			t.Errorf("%s: status %d, want %d (body %s)", n, got.Status, f.Response.Status, got.Body)
			continue
		}
		want := jsonLines(t, []byte(f.Response.Body))
		have := jsonLines(t, got.Body)
		if len(have) != len(want) {
			t.Errorf("%s: %d lines, want %d", n, len(have), len(want))
			continue
		}
		for i := range want {
			for k, wv := range want[i] {
				switch k {
				case "id", "time", "expires", "link":
					continue // vary per run, or point at ntfy's own docs
				}
				if gv, _ := json.Marshal(have[i][k]); string(gv) != mustJSON(wv) {
					t.Errorf("%s line %d: %s = %s, want %s", n, i, k, gv, mustJSON(wv))
				}
			}
			for k := range have[i] {
				if _, ok := want[i][k]; !ok && k != "id" && k != "time" && k != "expires" {
					t.Errorf("%s line %d: unexpected field %q", n, i, k)
				}
			}
		}
	}
}

func mustJSON(v any) string { b, _ := json.Marshal(v); return string(b) }

// Intent (SCR-22 piece 3): replay the recorded Gotify 3.2.0 requests and match
// status, error bodies and message fields; "Gotify-shaped answer".
func TestReplayGotifyFixtures(t *testing.T) {
	e := newEnv(t, nil)
	a := e.login()
	_, cred := e.createIntegration(a, "Backups", "gotify")
	names, fx := loadFixtures(t, "gotify")
	const ph = "A_fixture_gotify_token"
	var lastID float64
	for _, n := range names {
		f := fx[n]
		got := e.replay(f, ph, cred)
		if got.Status != f.Response.Status {
			t.Errorf("%s: status %d, want %d (body %s)", n, got.Status, f.Response.Status, got.Body)
			continue
		}
		var want, have map[string]any
		_ = json.Unmarshal([]byte(f.Response.Body), &want)
		if err := json.Unmarshal(got.Body, &have); err != nil {
			t.Errorf("%s: body %q: %v", n, got.Body, err)
			continue
		}
		if f.Response.Status != 200 {
			if mustJSON(have) != mustJSON(want) {
				t.Errorf("%s: error body %s, want %s", n, mustJSON(have), mustJSON(want))
			}
			continue
		}
		for _, k := range []string{"message", "title", "priority"} {
			if mustJSON(have[k]) != mustJSON(want[k]) {
				t.Errorf("%s: %s = %s, want %s", n, k, mustJSON(have[k]), mustJSON(want[k]))
			}
		}
		if id, _ := have["id"].(float64); id <= lastID {
			t.Errorf("%s: id %v does not increase after %v", n, have["id"], lastID)
		} else {
			lastID = id
		}
		if _, err := time.Parse(time.RFC3339Nano, have["date"].(string)); err != nil {
			t.Errorf("%s: date %v is not RFC 3339", n, have["date"])
		}
		if aid, _ := have["appid"].(float64); aid < 1 {
			t.Errorf("%s: appid %v", n, have["appid"])
		}
	}
	// Gotify's five accepted requests all reached storage once, mapped from the 0-10 scale.
	msgs := e.storedMessages(a)
	if len(msgs) != 5 {
		t.Fatalf("stored %d messages, want 5", len(msgs))
	}
	p := msgs[0]["priority"].(map[string]any)
	if p["mapped"] != "high" || p["lossy"] != true || p["original"].(map[string]any)["value"] != float64(7) {
		t.Errorf("priority 7 stored as %v, want lossy high with original 7", p)
	}
}

func ntfyAuthHdr(cred string) map[string]string {
	return map[string]string{"Authorization": "Bearer " + cred}
}

// Intent (SCR-22 piece 3): Bearer and Basic tokens for ntfy; a credential only
// works for its own integration's topic and protocol (edge case 9).
func TestNtfyAuthAndIsolation(t *testing.T) {
	e := newEnv(t, nil)
	a := e.login()
	idN, ntfyCred := e.createIntegration(a, "N", "ntfy")
	_, gotifyCred := e.createIntegration(a, "G", "gotify")

	wantStatus(t, "bearer", e.send("POST", "/alerts", ntfyAuthHdr(ntfyCred), "one"), 200)
	basic := base64.StdEncoding.EncodeToString([]byte("anyone:" + ntfyCred))
	wantStatus(t, "basic with token as password", e.send("PUT", "/alerts", map[string]string{"Authorization": "Basic " + basic}, "two"), 200)
	wantStatus(t, "no credential", e.send("POST", "/alerts", nil, "x"), 403)
	wantStatus(t, "wrong topic", e.send("POST", "/other", ntfyAuthHdr(ntfyCred), "x"), 403)
	wantStatus(t, "gotify credential on ntfy", e.send("POST", "/alerts", ntfyAuthHdr(gotifyCred), "x"), 403)
	wantStatus(t, "ntfy credential on gotify", e.send("POST", "/message", ntfyAuthHdr(ntfyCred), `{"message":"x"}`), 401)
	badBasic := base64.StdEncoding.EncodeToString([]byte("u:rcp_src_notarealcredential"))
	wantStatus(t, "unknown credential", e.send("POST", "/alerts", map[string]string{"Authorization": "Basic " + badBasic}, "x"), 403)

	// Rotation ends the old credential at once; disabling does too.
	r := e.do(a.req("POST", "/api/v1/admin/integrations/"+idN+"/rotate", nil))
	newCred := r.json(t)["credential"].(string)
	wantStatus(t, "rotated credential", e.send("POST", "/alerts", ntfyAuthHdr(ntfyCred), "x"), 403)
	wantStatus(t, "new credential", e.send("POST", "/alerts", ntfyAuthHdr(newCred), "x"), 200)
	off := false
	wantStatus(t, "disable", e.do(a.req("PATCH", "/api/v1/admin/integrations/"+idN, map[string]any{"enabled": off})), 200)
	wantStatus(t, "disabled integration", e.send("POST", "/alerts", ntfyAuthHdr(newCred), "x"), 403)

	if n := len(e.storedMessages(a)); n != 3 {
		t.Errorf("stored %d messages, want the 3 accepted ones", n)
	}
}

// Intent (SCR-22 piece 3): "title, priority, tags, click headers" with their
// aliases, and "clear errors for unsupported options" - never silently dropped.
func TestNtfyOptionsAndClearErrors(t *testing.T) {
	e := newEnv(t, nil)
	a := e.login()
	_, cred := e.createIntegration(a, "N", "ntfy")
	h := func(extra map[string]string) map[string]string {
		m := ntfyAuthHdr(cred)
		for k, v := range extra {
			m[k] = v
		}
		return m
	}

	r := e.send("POST", "/alerts", h(map[string]string{"T": "Disco", "P": "URGENT", "Ta": "warning, disk", "Click": "https://example.com/x"}), "Pieno")
	wantStatus(t, "short aliases", r, 200)
	got := r.json(t)
	if got["title"] != "Disco" || got["priority"] != float64(5) || got["click"] != "https://example.com/x" || mustJSON(got["tags"]) != `["warning","disk"]` {
		t.Errorf("answer %v", got)
	}
	r = e.send("POST", "/alerts?title=Q&priority=low&tags=a&click=https://example.com", ntfyAuthHdr(cred), "from query")
	wantStatus(t, "query options", r, 200)
	if r.json(t)["title"] != "Q" || r.json(t)["priority"] != float64(2) {
		t.Errorf("query answer %s", r.Body)
	}
	r = e.send("POST", "/alerts", h(map[string]string{"X-Title": "=?UTF-8?q?Stato_rete_=E2=9C=85?="}), "ok")
	if r.json(t)["title"] != "Stato rete ✅" {
		t.Errorf("RFC 2047 title: %s", r.Body)
	}
	r = e.send("POST", "/alerts", h(nil), "Fine ✅ 🚀 שלום")
	if r.json(t)["message"] != "Fine ✅ 🚀 שלום" {
		t.Errorf("unicode body: %s", r.Body)
	}

	before := len(e.storedMessages(a))
	for _, name := range []string{"Attach", "X-Attach", "Filename", "Delay", "X-Delay", "At", "In", "Actions", "X-Actions", "Email", "X-Email", "Call", "Markdown", "X-Markdown", "Icon", "Template", "Cache", "Firebase", "UnifiedPush"} {
		r := e.send("POST", "/alerts", h(map[string]string{name: "value"}), "hello")
		wantStatus(t, name, r, 400)
		if !strings.Contains(string(r.Body), strings.ToLower(name)) {
			t.Errorf("%s: error %s does not name the option", name, r.Body)
		}
	}
	r = e.send("POST", "/alerts?delay=10m", ntfyAuthHdr(cred), "hello")
	wantStatus(t, "unsupported option in query", r, 400)

	for what, c := range map[string]struct {
		hdr  map[string]string
		path string
		body string
		want int
	}{
		"priority 0":            {h(map[string]string{"Priority": "0"}), "/alerts", "x", 400},
		"priority 6":            {h(map[string]string{"Priority": "6"}), "/alerts", "x", 400},
		"priority word":         {h(map[string]string{"Priority": "medium"}), "/alerts", "x", 400},
		"conflicting priority":  {h(map[string]string{"Priority": "2", "X-Priority": "5"}), "/alerts", "x", 400},
		"javascript click":      {h(map[string]string{"Click": "javascript:alert(1)"}), "/alerts", "x", 400},
		"intent click":          {h(map[string]string{"Click": "intent://x#Intent;end"}), "/alerts", "x", 400},
		"empty":                 {h(nil), "/alerts", "", 400},
		"message in both":       {h(nil), "/alerts?message=a", "b", 400},
		"invalid utf-8":         {h(nil), "/alerts", "\xff\xfe", 400},
		"oversized":             {h(nil), "/alerts", strings.Repeat("a", 64<<10+10), 413},
		"too many tags":         {h(map[string]string{"Tags": strings.Repeat("a,", 30)}), "/alerts", "x", 400},
		"message header":        {h(map[string]string{"X-Message": "from header"}), "/alerts", "", 200},
		"title only":            {h(map[string]string{"Title": "only title"}), "/alerts", "", 200},
		"priority 1 alias":      {h(map[string]string{"Priority": "min"}), "/alerts", "x", 200},
		"same priority twice":   {h(map[string]string{"Priority": "high", "X-Priority": "HIGH"}), "/alerts", "x", 200},
		"reserved path as post": {h(nil), "/healthz", "x", 403},
	} {
		wantStatus(t, what, e.send("POST", c.path, c.hdr, c.body), c.want)
	}
	if n := len(e.storedMessages(a)); n != before+4 {
		t.Errorf("stored %d messages after the rejected requests, want %d: a rejected request must store nothing", n, before+4)
	}
	r = e.send("POST", "/alerts", h(map[string]string{"Priority": "9"}), "x")
	if r.json(t)["code"] != float64(40007) {
		t.Errorf("invalid priority code: %s", r.Body)
	}
}

// Intent: Uptime Kuma publishes to ntfy with JSON at the server root, in the
// captain's list of sending apps.
func TestNtfyJSONPublish(t *testing.T) {
	e := newEnv(t, nil)
	a := e.login()
	_, cred := e.createIntegration(a, "Kuma", "ntfy")
	hdr := ntfyAuthHdr(cred)
	r := e.send("POST", "/", hdr, `{"topic":"alerts","message":"Site down","title":"Kuma","priority":4,"tags":["rotating_light"],"click":"https://status.example.com"}`)
	wantStatus(t, "json publish", r, 200)
	got := r.json(t)
	if got["topic"] != "alerts" || got["priority"] != float64(4) || got["message"] != "Site down" || got["click"] != "https://status.example.com" {
		t.Errorf("answer %s", r.Body)
	}
	wantStatus(t, "other topic", e.send("POST", "/", hdr, `{"topic":"elsewhere","message":"x"}`), 403)
	wantStatus(t, "actions", e.send("POST", "/", hdr, `{"topic":"alerts","message":"x","actions":[{"action":"view","label":"a","url":"https://e.com"}]}`), 400)
	wantStatus(t, "attach", e.send("POST", "/", hdr, `{"topic":"alerts","message":"x","attach":"https://e.com/a.png"}`), 400)
	wantStatus(t, "not json", e.send("POST", "/", hdr, `hello`), 400)
	wantStatus(t, "priority 7", e.send("POST", "/", hdr, `{"topic":"alerts","message":"x","priority":7}`), 400)
	if n := len(e.storedMessages(a)); n != 1 {
		t.Errorf("stored %d, want 1", n)
	}
}

// Intent (SCR-22 piece 3): "JSON stream and since polling".
func TestNtfyPollSince(t *testing.T) {
	e := newEnv(t, nil)
	a := e.login()
	_, cred := e.createIntegration(a, "N", "ntfy")
	_, other := e.createIntegration(a, "O", "ntfy")
	var ids []string
	for _, m := range []string{"one", "two", "three"} {
		r := e.send("POST", "/alerts", ntfyAuthHdr(cred), m)
		ids = append(ids, r.json(t)["id"].(string))
		e.clk.Advance(30 * time.Minute)
	}
	e.send("POST", "/alerts", ntfyAuthHdr(other), "not mine") // a second integration on the same topic name

	poll := func(since string) []string {
		r := e.send("GET", "/alerts/json?poll=1&since="+since, ntfyAuthHdr(cred), "")
		wantStatus(t, "poll since="+since, r, 200)
		if ct := r.Header.Get("Content-Type"); !strings.HasPrefix(ct, "application/x-ndjson") {
			t.Errorf("content type %q", ct)
		}
		var out []string
		for _, m := range jsonLines(t, r.Body) {
			out = append(out, m["message"].(string))
		}
		return out
	}
	eq := func(what string, got []string, want ...string) {
		t.Helper()
		if strings.Join(got, ",") != strings.Join(want, ",") {
			t.Errorf("%s = %v, want %v", what, got, want)
		}
	}
	eq("all", poll("all"), "one", "two", "three")
	eq("default with poll", poll(""), "one", "two", "three")
	eq("after id", poll(ids[0]), "two", "three")
	eq("after last id", poll(ids[2]))
	eq("unknown id", poll("msg_000000000000000000000000"), "one", "two", "three")
	eq("latest", poll("latest"), "three")
	eq("45m", poll("45m"), "three")
	eq("2h", poll("2h"), "one", "two", "three")
	eq("1d", poll("1d"), "one", "two", "three")
	eq("timestamp", poll("1797800000"), "one", "two", "three") // before the test clock's 2026-12-21 08:00 UTC
	eq("timestamp after the last message", poll("1797845000"))
	wantStatus(t, "bad since", e.send("GET", "/alerts/json?poll=1&since=banana", ntfyAuthHdr(cred), ""), 400)
	wantStatus(t, "no credential", e.send("GET", "/alerts/json?poll=1&since=all", nil, ""), 403)
	wantStatus(t, "wrong topic", e.send("GET", "/secret/json?poll=1&since=all", ntfyAuthHdr(cred), ""), 403)
	_, dev := e.pairDevice(a, "Pixel")
	wantStatus(t, "device credential", e.send("GET", "/alerts/json?poll=1&since=all", ntfyAuthHdr(dev), ""), 403)
}

type lineReader struct {
	lines chan map[string]any
	done  chan struct{}
}

func (e *env) openNtfyStream(cred, query string) (*lineReader, func()) {
	e.t.Helper()
	ctx, cancel := context.WithCancel(context.Background())
	hr, _ := http.NewRequestWithContext(ctx, "GET", e.ts.URL+"/alerts/json"+query, nil)
	hr.Header.Set("Authorization", "Bearer "+cred)
	res, err := http.DefaultClient.Do(hr)
	if err != nil {
		cancel()
		e.t.Fatal(err)
	}
	if res.StatusCode != 200 {
		cancel()
		e.t.Fatalf("stream status %d", res.StatusCode)
	}
	lr := &lineReader{lines: make(chan map[string]any, 32), done: make(chan struct{})}
	go func() {
		defer close(lr.done)
		defer res.Body.Close()
		sc := bufio.NewScanner(res.Body)
		for sc.Scan() {
			var m map[string]any
			if json.Unmarshal(sc.Bytes(), &m) == nil {
				lr.lines <- m
			}
		}
	}()
	return lr, cancel
}

func (l *lineReader) next(t *testing.T) map[string]any {
	t.Helper()
	select {
	case m := <-l.lines:
		return m
	case <-time.After(5 * time.Second):
		t.Fatal("no stream line within 5s")
		return nil
	}
}

// Intent (SCR-22 piece 3): "JSON stream" - open event, replay from since, live
// messages of this integration only, and the stream ends when its credential is rotated.
func TestNtfyJSONStream(t *testing.T) {
	e := newEnv(t, nil)
	a := e.login()
	idN, cred := e.createIntegration(a, "N", "ntfy")
	_, other := e.createIntegration(a, "O", "ntfy")
	e.send("POST", "/alerts", ntfyAuthHdr(cred), "old")

	lr, cancel := e.openNtfyStream(cred, "?since=all")
	defer cancel()
	if m := lr.next(t); m["event"] != "open" || m["topic"] != "alerts" {
		t.Fatalf("first line %v, want the open event", m)
	}
	if m := lr.next(t); m["message"] != "old" {
		t.Fatalf("replayed line %v, want old", m)
	}
	e.send("POST", "/alerts", ntfyAuthHdr(other), "other integration")
	e.send("POST", "/alerts", map[string]string{"Authorization": "Bearer " + cred, "Title": "Live"}, "fresh")
	if m := lr.next(t); m["message"] != "fresh" || m["title"] != "Live" || m["event"] != "message" {
		t.Fatalf("live line %v, want fresh and not the other integration's message", m)
	}

	wantStatus(t, "rotate", e.do(a.req("POST", "/api/v1/admin/integrations/"+idN+"/rotate", nil)), 200)
	select {
	case <-lr.done:
	case <-time.After(5 * time.Second):
		t.Fatal("stream still open 5s after the credential was rotated")
	}

	// Without since a new stream starts at "now": no replay.
	_, newCred := e.createIntegration(a, "N2", "ntfy")
	e.send("POST", "/alerts", ntfyAuthHdr(newCred), "before connect")
	lr2, cancel2 := e.openNtfyStream(newCred, "")
	defer cancel2()
	if m := lr2.next(t); m["event"] != "open" {
		t.Fatalf("first line %v", m)
	}
	e.send("POST", "/alerts", ntfyAuthHdr(newCred), "after connect")
	if m := lr2.next(t); m["message"] != "after connect" {
		t.Fatalf("got %v, want only the message sent after connecting", m)
	}
}

func gotifyPost(e *env, path string, hdr map[string]string, ctype, body string) resp {
	if hdr == nil {
		hdr = map[string]string{}
	}
	hdr["Content-Type"] = ctype
	return e.send("POST", path, hdr, body)
}

// Intent (SCR-22 piece 3): Gotify token by header, query or Bearer; JSON and
// form bodies (urlencoded and multipart, as curl -F sends); never fall back
// from a bad credential to a good one (edge case 12).
func TestGotifyAuthAndBodies(t *testing.T) {
	e := newEnv(t, nil)
	a := e.login()
	_, cred := e.createIntegration(a, "Backups", "gotify")
	_, ntfyCred := e.createIntegration(a, "N", "ntfy")
	const js = "application/json"

	wantStatus(t, "header", gotifyPost(e, "/message", map[string]string{"X-Gotify-Key": cred}, js, `{"message":"a"}`), 200)
	wantStatus(t, "query", gotifyPost(e, "/message?token="+cred, nil, js, `{"message":"b"}`), 200)
	wantStatus(t, "bearer", gotifyPost(e, "/message", map[string]string{"Authorization": "Bearer " + cred}, js, `{"message":"c"}`), 200)
	wantStatus(t, "urlencoded with charset", gotifyPost(e, "/message", map[string]string{"X-Gotify-Key": cred}, "application/x-www-form-urlencoded; charset=utf-8", "title=T&message=d&priority=5"), 200)

	var buf bytes.Buffer
	mw := multipart.NewWriter(&buf)
	_ = mw.WriteField("title", "curl -F")
	_ = mw.WriteField("message", "e")
	_ = mw.WriteField("priority", "8")
	_ = mw.Close()
	r := gotifyPost(e, "/message?token="+cred, nil, mw.FormDataContentType(), buf.String())
	wantStatus(t, "multipart", r, 200)
	if r.json(t)["title"] != "curl -F" || r.json(t)["priority"] != float64(8) {
		t.Errorf("multipart answer %s", r.Body)
	}

	buf.Reset()
	mw = multipart.NewWriter(&buf)
	_ = mw.WriteField("message", "with file")
	fw, _ := mw.CreateFormFile("attachment", "a.txt")
	_, _ = fw.Write([]byte("data"))
	_ = mw.Close()
	wantStatus(t, "multipart file", gotifyPost(e, "/message", map[string]string{"X-Gotify-Key": cred}, mw.FormDataContentType(), buf.String()), 400)

	wantStatus(t, "bad header, good query", gotifyPost(e, "/message?token="+cred, map[string]string{"X-Gotify-Key": "rcp_src_wrong"}, js, `{"message":"x"}`), 401)
	wantStatus(t, "bad query, good bearer", gotifyPost(e, "/message?token=rcp_src_wrong", map[string]string{"Authorization": "Bearer " + cred}, js, `{"message":"x"}`), 401)
	wantStatus(t, "no token", gotifyPost(e, "/message", nil, js, `{"message":"x"}`), 401)
	wantStatus(t, "ntfy credential", gotifyPost(e, "/message", map[string]string{"X-Gotify-Key": ntfyCred}, js, `{"message":"x"}`), 401)

	hdr := func() map[string]string { return map[string]string{"X-Gotify-Key": cred} }
	for what, c := range map[string]struct {
		ctype, body string
		want        int
	}{
		"priority 11":     {js, `{"message":"x","priority":11}`, 400},
		"priority -1":     {js, `{"message":"x","priority":-1}`, 400},
		"priority string": {js, `{"message":"x","priority":"high"}`, 400},
		"form priority":   {"application/x-www-form-urlencoded", "message=x&priority=high", 400},
		"empty message":   {js, `{"title":"t","message":"  "}`, 400},
		"bad json":        {js, `{"message":`, 400},
		"xml":             {"application/xml", `<m/>`, 415},
		"too large":       {js, `{"message":"` + strings.Repeat("a", 64<<10) + `"}`, 413},
	} {
		wantStatus(t, what, gotifyPost(e, "/message", hdr(), c.ctype, c.body), c.want)
	}

	// The query token is a secret: the request log holds the route pattern only (edge case 10).
	if strings.Contains(e.logs.String(), cred) {
		t.Error("request log contains a source credential")
	}

	msgs := e.storedMessages(a)
	if len(msgs) != 5 {
		t.Fatalf("stored %d, want the 5 accepted", len(msgs))
	}
	// No title: Gotify clients show the application name, so the stored title is the integration's name.
	if msgs[0]["title"] != "Backups" {
		t.Errorf("untitled message stored with title %v, want the integration name", msgs[0]["title"])
	}
	if src := msgs[0]["source"].(map[string]any); src["protocol"] != "gotify" {
		t.Errorf("source %v", src)
	}
}

// Intent: Gotify "extras" are accepted but not applied; the message says so
// instead of dropping them silently.
func TestGotifyExtrasAreNoted(t *testing.T) {
	e := newEnv(t, nil)
	a := e.login()
	_, cred := e.createIntegration(a, "G", "gotify")
	wantStatus(t, "extras", gotifyPost(e, "/message", map[string]string{"X-Gotify-Key": cred}, "application/json",
		`{"message":"x","extras":{"client::display":{"contentType":"text/markdown"}}}`), 200)
	m := e.storedMessages(a)[0]
	notices, _ := m["metadata"].(map[string]any)["fallback_notices"].([]any)
	if len(notices) != 1 {
		t.Errorf("metadata %v, want one fallback notice", m["metadata"])
	}
}

// Intent: ntfy topics cannot take names the single host serves itself (edge case 18).
func TestNtfyTopicNamesAreValidated(t *testing.T) {
	e := newEnv(t, nil)
	a := e.login()
	for topic, want := range map[string]int{"alerts": 201, "my-topic_2": 201, "api": 400, "Hooks": 400, "message": 400, "healthz": 400, "assets": 400, "": 400, "a/b": 400, "a b": 400, "ü": 400, strings.Repeat("a", 65): 400} {
		wantStatus(t, "topic "+topic, e.do(a.req("POST", "/api/v1/admin/integrations", map[string]string{"name": "n", "protocol": "ntfy", "topic": topic})), want)
	}
}
