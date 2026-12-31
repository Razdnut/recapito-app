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

	"recapito/server/internal/model"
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

// byText returns the one stored message with this text.
func (e *env) byText(text string) model.Message {
	e.t.Helper()
	var found []model.Message
	for _, m := range e.stored() {
		if m.Text == text {
			found = append(found, m)
		}
	}
	if len(found) != 1 {
		e.t.Fatalf("%d stored messages with text %.40q, want 1", len(found), text)
	}
	return found[0]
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

	// An option Recapito does not carry out never costs the alert: the text is stored and a notice names it.
	for name, notice := range map[string]string{
		"Attach": "attachment", "X-Attach": "attachment", "Delay": "delay", "X-Delay": "delay", "At": "delay", "In": "delay",
		"Email": "email", "X-Email": "email", "Call": "call", "Template": "template", "Cache": "cache", "Firebase": "firebase", "UnifiedPush": "unifiedpush",
	} {
		wantStatus(t, name, e.send("POST", "/alerts", h(map[string]string{name: "10m"}), "opt "+name), 200)
		if m := e.byText("opt " + name); len(m.Metadata.FallbackNotices) != 1 || !strings.HasPrefix(m.Metadata.FallbackNotices[0], "ntfy "+notice+" was") {
			t.Errorf("%s: notices %q", name, m.Metadata.FallbackNotices)
		}
	}
	wantStatus(t, "delay in query", e.send("POST", "/alerts?delay=tomorrow,+10am", ntfyAuthHdr(cred), "later"), 200)
	if n := e.byText("later").Metadata.FallbackNotices; len(n) != 1 || !strings.HasSuffix(n[0], "requested: tomorrow, 10am") {
		t.Errorf("delay notice %q does not show the requested time", n)
	}
	wantStatus(t, "email address", e.send("POST", "/alerts", h(map[string]string{"Email": "me@example.com"}), "mail"), 200)
	if n := strings.Join(e.byText("mail").Metadata.FallbackNotices, "|"); strings.Contains(n, "example.com") {
		t.Errorf("notice repeats the address: %q", n)
	}
	for what, c := range map[string]struct {
		hdr          map[string]string
		path, body   string
		text, notice string
	}{
		"conflicting priority": {map[string]string{"Priority": "2", "X-Priority": "5"}, "/alerts", "c1", "c1", "ntfy priority was sent more than once; the first value was used"},
		"javascript click":     {map[string]string{"Click": "javascript:alert(1)"}, "/alerts", "c2", "c2", "ntfy click link was dropped: only http and https links are kept"},
		"intent click":         {map[string]string{"Click": "intent://x#Intent;end"}, "/alerts", "c3", "c3", "ntfy click link was dropped: only http and https links are kept"},
		"message in both":      {nil, "/alerts?message=a", "c4", "c4", "ntfy message was sent both as an option and as the body; the body was used"},
		"too many tags":        {map[string]string{"Tags": strings.Repeat("a,", 30)}, "/alerts", "c5", "c5", "tags were cut to 20, of 64 characters each at most"},
		"long title":           {map[string]string{"Title": strings.Repeat("é", 300)}, "/alerts", "c6", "c6", "title was shortened to 250 characters"},
		"text file, message":   {map[string]string{"Filename": "out.log", "Message": "c11"}, "/alerts", "the log", "c11", ""},
		"bad attach address":   {map[string]string{"Attach": "file:///etc/passwd"}, "/alerts", "c12", "c12", "ntfy attachment was received and not applied"},
		"named text file":      {map[string]string{"Filename": "/tmp/out.log"}, "/alerts", "c7", "c7", ""},
		"file with message":    {map[string]string{"Filename": "a.jpg", "Message": "c8"}, "/alerts", "\xff\xd8", "c8", ""},
		"large file":           {map[string]string{"Filename": "b.jpg"}, "/alerts", strings.Repeat("\xff", 11<<20), "You received a file: b.jpg", "ntfy attachment was not stored (larger than 10 MiB): b.jpg"},
		"large unnamed file":   {map[string]string{"Message": "c9"}, "/alerts", strings.Repeat("\xff", 1<<20), "c9", ""},
		"latin-1 title":        {map[string]string{"Title": "Citt\xe0"}, "/alerts", "c10", "c10", ""},
	} {
		wantStatus(t, what, e.send("POST", c.path, h(c.hdr), c.body), 200)
		m := e.byText(c.text)
		if n := strings.Join(m.Metadata.FallbackNotices, "|"); n != c.notice {
			t.Errorf("%s: notices %q, want %q", what, n, c.notice)
		}
		if m.Metadata.ClickURL != "" || len(m.Metadata.Tags) > 20 || len([]rune(m.Title)) > 250 {
			t.Errorf("%s: stored %+v", what, m)
		}
	}
	if m := e.byText("c1"); m.Priority.Mapped != model.PriorityLow {
		t.Errorf("conflicting priority stored as %s, want the first, low", m.Priority.Mapped)
	}

	before := len(e.storedMessages(a))
	for what, c := range map[string]struct {
		hdr  map[string]string
		path string
		body string
		want int
	}{
		"priority 0":            {h(map[string]string{"Priority": "0"}), "/alerts", "x", 400},
		"priority 6":            {h(map[string]string{"Priority": "6"}), "/alerts", "x", 400},
		"priority word":         {h(map[string]string{"Priority": "medium"}), "/alerts", "x", 400},
		"empty":                 {h(nil), "/alerts", "", 400},
		"invalid utf-8":         {h(nil), "/alerts", "\xff\xfe", 400},
		"oversized":             {h(nil), "/alerts", strings.Repeat("a", 64<<10+10), 413},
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
	wantStatus(t, "options in JSON", e.send("POST", "/", hdr, `{"topic":"alerts","message":"kept","actions":[{"action":"http","label":"a","url":"https://e.com"}],"attach":"https://e.com/a.png","delay":"10m","call":"","filename":null}`), 200)
	if n := strings.Join(e.byText("kept").Metadata.FallbackNotices, "|"); n != "ntfy delay was not applied, delivered at once; requested: 10m|ntfy actions were received and not applied" {
		t.Errorf("JSON notices %q", n)
	}
	wantStatus(t, "not json", e.send("POST", "/", hdr, `hello`), 400)
	wantStatus(t, "priority 7", e.send("POST", "/", hdr, `{"topic":"alerts","message":"x","priority":7}`), 400)
	if n := len(e.storedMessages(a)); n != 2 {
		t.Errorf("stored %d, want 2", n)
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
	wantStatus(t, "multipart file", gotifyPost(e, "/message", map[string]string{"X-Gotify-Key": cred}, mw.FormDataContentType(), buf.String()), 200)

	wantStatus(t, "bad header, good query", gotifyPost(e, "/message?token="+cred, map[string]string{"X-Gotify-Key": "rcp_src_wrong"}, js, `{"message":"x"}`), 401)
	wantStatus(t, "bad query, good bearer", gotifyPost(e, "/message?token=rcp_src_wrong", map[string]string{"Authorization": "Bearer " + cred}, js, `{"message":"x"}`), 401)
	wantStatus(t, "no token", gotifyPost(e, "/message", nil, js, `{"message":"x"}`), 401)
	wantStatus(t, "ntfy credential", gotifyPost(e, "/message", map[string]string{"X-Gotify-Key": ntfyCred}, js, `{"message":"x"}`), 401)

	hdr := func() map[string]string { return map[string]string{"X-Gotify-Key": cred} }
	for what, c := range map[string]struct {
		ctype, body string
		want        int
	}{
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
	if len(msgs) != 6 {
		t.Fatalf("stored %d, want the 6 accepted", len(msgs))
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
		`{"message":"**x**","extras":{"client::display":{"contentType":"text/markdown"},"client::notification":{"click":{"url":"https://e.com"}}}}`), 200)
	m := e.storedMessages(a)[0]
	notices, _ := m["metadata"].(map[string]any)["fallback_notices"].([]any)
	if len(notices) != 1 {
		t.Errorf("metadata %v, want one fallback notice", m["metadata"])
	}
	if styles, _ := m["styles"].([]any); m["text"] != "x" || len(styles) != 1 {
		t.Errorf("markdown stored as %v %v", m["text"], m["styles"])
	}
	wantStatus(t, "markdown only", gotifyPost(e, "/message", map[string]string{"X-Gotify-Key": cred}, "application/json",
		`{"message":"only","extras":{"client::display":{"contentType":"text/markdown"}}}`), 200)
	if n := e.byText("only").Metadata.FallbackNotices; len(n) != 0 {
		t.Errorf("notices %v for markdown that was applied", n)
	}
}

// Intent: a priority Gotify itself would store, a file or a long title never cost the alert.
func TestGotifyKeepsAlertsWithDetailsItCannotShow(t *testing.T) {
	e := newEnv(t, nil)
	a := e.login()
	_, cred := e.createIntegration(a, "G", "gotify")
	hdr := map[string]string{"X-Gotify-Key": cred}
	post := func(body string) resp { return gotifyPost(e, "/message", hdr, "application/json", body) }
	r := post(`{"message":"high","priority":11}`)
	wantStatus(t, "priority 11", r, 200)
	if r.json(t)["priority"] != float64(11) {
		t.Errorf("answer %s does not repeat the sent priority", r.Body)
	}
	wantStatus(t, "priority -1", post(`{"message":"low","priority":-1}`), 200)
	wantStatus(t, "long title", post(`{"message":"title","title":"`+strings.Repeat("a", 300)+`"}`), 200)
	ct, body := multipartBody(t, map[string]string{"message": "file", "priority": "5"}, map[string]string{"image": strings.Repeat("\xff", 1<<20)})
	wantStatus(t, "file", gotifyPost(e, "/message", hdr, ct, body), 200)
	for text, want := range map[string]struct {
		mapped model.MappedPriority
		notice string
	}{
		"high":  {model.PriorityUrgent, "Gotify priority 11 is outside 0-10 and was treated as urgent"},
		"low":   {model.PriorityMin, "Gotify priority -1 is outside 0-10 and was treated as min"},
		"title": {model.PriorityMin, "title was shortened to 250 characters"},
		"file":  {model.PriorityDefault, ""},
	} {
		m := e.byText(text)
		if n := strings.Join(m.Metadata.FallbackNotices, "|"); m.Priority.Mapped != want.mapped || n != want.notice {
			t.Errorf("%s: priority %s, notices %q, want %+v", text, m.Priority.Mapped, n, want)
		}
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
