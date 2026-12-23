package api_test

import (
	"bytes"
	"context"
	"database/sql"
	"mime/multipart"
	"net/http"
	"net/http/httptest"
	"net/textproto"
	"path/filepath"
	"slices"
	"strings"
	"testing"
	"time"

	"recapito/server/internal/api"
	"recapito/server/internal/hub"
	"recapito/server/internal/model"
	"recapito/server/internal/secret"
	"recapito/server/internal/store"
)

func (e *env) hook(path, contentType string, body string) resp {
	e.t.Helper()
	hr, _ := http.NewRequest("POST", e.ts.URL+path, strings.NewReader(body))
	if contentType != "" {
		hr.Header.Set("Content-Type", contentType)
	}
	res, err := http.DefaultClient.Do(hr)
	if err != nil {
		e.t.Fatal(err)
	}
	defer res.Body.Close()
	var buf bytes.Buffer
	buf.ReadFrom(res.Body)
	return resp{Status: res.StatusCode, Header: res.Header, Body: buf.Bytes()}
}

func (e *env) stored() []model.Message {
	e.t.Helper()
	p, err := e.st.List(context.Background(), store.MessageFilter{})
	if err != nil {
		e.t.Fatal(err)
	}
	return p.Messages
}

func multipartBody(t *testing.T, fields map[string]string, files map[string]string) (string, string) {
	t.Helper()
	var buf bytes.Buffer
	mw := multipart.NewWriter(&buf)
	for k, v := range fields {
		mw.WriteField(k, v)
	}
	for name, content := range files {
		h := textproto.MIMEHeader{}
		h.Set("Content-Disposition", `form-data; name="`+name+`"; filename="a.txt"`)
		h.Set("Content-Type", "text/plain")
		pw, _ := mw.CreatePart(h)
		pw.Write([]byte(content))
	}
	mw.Close()
	return mw.FormDataContentType(), buf.String()
}

// Intent: "Discord JSON ... content ... 204" - a sender posting to the secret path gets 204 and the message is stored.
func TestDiscordJSONContentIsStoredAndAnswers204(t *testing.T) {
	e := newEnv(t, nil)
	a := e.login()
	id, cred := e.createIntegration(a, "Kuma", "discord")
	r := e.hook("/hooks/discord/"+cred, "application/json", `{"content":"Disk 91% full on nas ✅","username":"Uptime Kuma"}`)
	wantStatus(t, "discord post", r, 204)
	if len(r.Body) != 0 {
		t.Errorf("204 carried a body: %q", r.Body)
	}
	got := e.stored()
	if len(got) != 1 {
		t.Fatalf("stored %d messages, want 1", len(got))
	}
	m := got[0]
	if m.Text != "Disk 91% full on nas ✅" || m.Title != "Uptime Kuma" || m.Source.IntegrationID != id || m.Source.Protocol != model.ProtocolDiscord {
		t.Errorf("stored message = %+v", m)
	}
	if m.Priority.Mapped != model.PriorityDefault {
		t.Errorf("priority = %+v, want default", m.Priority)
	}
}

// Intent: "204 or 200 with message id on ?wait=true".
func TestDiscordWaitTrueAnswers200WithStoredMessageID(t *testing.T) {
	e := newEnv(t, nil)
	a := e.login()
	_, cred := e.createIntegration(a, "Grafana", "discord")
	r := e.hook("/hooks/discord/"+cred+"?wait=true", "application/json", `{"content":"hello"}`)
	wantStatus(t, "wait=true", r, 200)
	m := r.json(t)
	if m["id"] != e.stored()[0].ID || m["content"] != "hello" {
		t.Errorf("answer %v does not match stored message %+v", m, e.stored()[0])
	}
	wantStatus(t, "wait=false", e.hook("/hooks/discord/"+cred+"?wait=false", "application/json", `{"content":"again"}`), 204)
}

// Intent: "Discord JSON or payload_json" - multipart bodies carry the same payload.
func TestDiscordMultipartPayloadJSON(t *testing.T) {
	e := newEnv(t, nil)
	a := e.login()
	_, cred := e.createIntegration(a, "Script", "discord")
	ct, body := multipartBody(t, map[string]string{"payload_json": `{"content":"from multipart","embeds":[{"title":"T","description":"D"}]}`}, nil)
	wantStatus(t, "multipart", e.hook("/hooks/discord/"+cred, ct, body), 204)
	m := e.stored()[0]
	if m.Text != "from multipart" || m.Title != "T" || len(m.Metadata.Embeds) != 1 {
		t.Errorf("stored = %+v", m)
	}
	ct, body = multipartBody(t, map[string]string{"content": "x"}, nil)
	wantStatus(t, "multipart without payload_json", e.hook("/hooks/discord/"+cred, ct, body), 400)
}

// Intent: an alert is never lost because of a file, component or poll - the text is stored and notices name what is missing.
func TestDiscordUnsupportedFeaturesKeepTheText(t *testing.T) {
	e := newEnv(t, nil)
	a := e.login()
	_, cred := e.createIntegration(a, "Script", "discord")
	ct, body := multipartBody(t,
		map[string]string{"payload_json": `{"content":"x","components":[{"type":1}],"poll":{"question":{"text":"q"}}}`},
		map[string]string{"files[0]": "data"})
	r := e.hook("/hooks/discord/"+cred, ct, body)
	wantStatus(t, "unsupported features", r, 204)
	m := e.stored()[0]
	want := "discord features received and not shown: components, poll|discord files were not stored: a.txt"
	if got := strings.Join(m.Metadata.FallbackNotices, "|"); m.Text != "x" || got != want {
		t.Errorf("text %q, notices %q, want %q", m.Text, got, want)
	}
}

// Intent: an alert with a screenshot far over the text limit still arrives, and one with nothing but a file or a poll says so.
func TestDiscordFilesAreDiscardedWhileReading(t *testing.T) {
	e := newEnv(t, nil)
	a := e.login()
	_, cred := e.createIntegration(a, "Script", "discord")
	path := "/hooks/discord/" + cred
	last := func() model.Message {
		t.Helper()
		all, best := e.stored(), model.Message{}
		for _, m := range all {
			if m.Cursor > best.Cursor {
				best = m
			}
		}
		return best
	}
	ct, body := multipartBody(t, map[string]string{"payload_json": `{"content":"camera alert"}`}, map[string]string{"files[0]": strings.Repeat("\xff", 3<<20)})
	wantStatus(t, "3 MiB file", e.hook(path, ct, body), 204)
	if m := last(); m.Text != "camera alert" {
		t.Errorf("text = %q", m.Text)
	}
	ct, body = multipartBody(t, nil, map[string]string{"files[0]": "data"})
	wantStatus(t, "file only", e.hook(path, ct, body), 204)
	if m := last(); m.Text != "Files received and not stored: a.txt" {
		t.Errorf("file-only text = %q", m.Text)
	}
	wantStatus(t, "poll only", e.hook(path, "application/json", `{"poll":{"question":{"text":"Reboot now?"}}}`), 204)
	if m := last(); m.Text != "Reboot now?" {
		t.Errorf("poll text = %q", m.Text)
	}
	n := len(e.stored())
	wantStatus(t, "components only", e.hook(path, "application/json", `{"components":[{"type":1}]}`), 400)
	ct, body = multipartBody(t, map[string]string{"payload_json": `{"content":"` + strings.Repeat("a", 70000) + `"}`}, nil)
	wantStatus(t, "text over the limit in multipart", e.hook(path, ct, body), 413)
	ct, body = multipartBody(t, map[string]string{"payload_json": `{"content":"x"}`}, map[string]string{"files[0]": strings.Repeat("a", 25<<20)})
	wantStatus(t, "request over the file limit", e.hook(path, ct, body), 413)
	wantStatus(t, "cut multipart", e.hook(path, "multipart/form-data; boundary=x", "--x\r\nContent-Disposition: form-data; name=\"files[0]\"; filename=\"a\"\r\n\r\nda"), 400)
	if len(e.stored()) != n {
		t.Error("a refused message was stored")
	}
}

// Intent: "content plus embeds subset" - an Uptime Kuma style embed-only message keeps title, fields and a readable body.
func TestDiscordEmbedSubsetFromUptimeKumaShape(t *testing.T) {
	e := newEnv(t, nil)
	a := e.login()
	_, cred := e.createIntegration(a, "Kuma", "discord")
	payload := `{"username":"Uptime Kuma","embeds":[{"title":"❌ Web is down","color":16711680,"url":"https://kuma.example.org/dashboard/3",
	  "fields":[{"name":"Service Name","value":"Web","inline":true},{"name":"Error","value":"timeout of 48000ms exceeded"}],
	  "footer":{"text":"x"},"timestamp":"2026-12-21T08:00:00Z"}]}`
	wantStatus(t, "kuma embed", e.hook("/hooks/discord/"+cred, "application/json", payload), 204)
	m := e.stored()[0]
	if m.Title != "❌ Web is down" || m.Text != "Service Name: Web\nError: timeout of 48000ms exceeded" {
		t.Errorf("title/text = %q / %q", m.Title, m.Text)
	}
	if len(m.Metadata.Embeds) != 1 || m.Metadata.Embeds[0].Color == nil || *m.Metadata.Embeds[0].Color != 16711680 || len(m.Metadata.Embeds[0].Fields) != 2 {
		t.Errorf("embeds = %+v", m.Metadata.Embeds)
	}
	if m.Metadata.ClickURL != "https://kuma.example.org/dashboard/3" {
		t.Errorf("click url = %q", m.Metadata.ClickURL)
	}
	if len(m.Metadata.FallbackNotices) != 1 || !strings.Contains(m.Metadata.FallbackNotices[0], "footer") {
		t.Errorf("notices = %v, want one naming the footer", m.Metadata.FallbackNotices)
	}
}

// Intent: empty messages and unsafe links are refused with Discord's error shape (edge-case list 1, 5).
func TestDiscordRefusals(t *testing.T) {
	e := newEnv(t, nil)
	a := e.login()
	_, cred := e.createIntegration(a, "Script", "discord")
	path := "/hooks/discord/" + cred
	cases := []struct {
		name, ct, body string
		status         int
		code           float64
	}{
		{"empty", "application/json", `{}`, 400, 50006},
		{"color-only embed", "application/json", `{"embeds":[{"color":1}]}`, 400, 50006},
		{"javascript url", "application/json", `{"embeds":[{"title":"t","url":"javascript:alert(1)"}]}`, 400, 50035},
		{"content too long", "application/json", `{"content":"` + strings.Repeat("é", 2001) + `"}`, 400, 50035},
		{"content at the limit", "application/json", `{"content":"` + strings.Repeat("é", 2000) + `"}`, 204, 0},
		{"too many embeds", "application/json", `{"embeds":[` + strings.TrimSuffix(strings.Repeat(`{"title":"t"},`, 11), ",") + `]}`, 400, 50035},
		{"not json", "application/json", `nope`, 400, 50109},
		{"not an object", "application/json", `[1]`, 400, 50109},
		{"wrong type", "text/plain", `hi`, 415, 50109},
	}
	for _, c := range cases {
		r := e.hook(path, c.ct, c.body)
		if r.Status != c.status {
			t.Errorf("%s: status %d, want %d (%s)", c.name, r.Status, c.status, r.Body)
			continue
		}
		if c.code != 0 && r.json(t)["code"] != c.code {
			t.Errorf("%s: code %v, want %v", c.name, r.json(t)["code"], c.code)
		}
	}
	wantStatus(t, "thread_id", e.hook(path+"?thread_id=1", "application/json", `{"content":"x"}`), 204)
	big := `{"content":"` + strings.Repeat("a", 70000) + `"}`
	wantStatus(t, "oversized body", e.hook(path, "application/json", big), 413)
}

// Intent: "per-integration secret path" - a secret works only on its own integration's protocol, and revoking stops it at once.
func TestHookSecretIsolationAndRevocation(t *testing.T) {
	e := newEnv(t, nil)
	a := e.login()
	dID, dCred := e.createIntegration(a, "D", "discord")
	_, sCred := e.createIntegration(a, "S", "slack")
	_, nCred := e.createIntegration(a, "N", "ntfy")

	wantStatus(t, "slack secret on discord path", e.hook("/hooks/discord/"+sCred, "application/json", `{"content":"x"}`), 401)
	wantStatus(t, "discord secret on slack path", e.hook("/hooks/slack/"+dCred, "application/json", `{"text":"x"}`), 403)
	wantStatus(t, "ntfy secret on discord path", e.hook("/hooks/discord/"+nCred, "application/json", `{"content":"x"}`), 401)
	wantStatus(t, "unknown secret", e.hook("/hooks/discord/rcp_src_unknown", "application/json", `{"content":"x"}`), 401)
	wantStatus(t, "device-class secret", e.hook("/hooks/discord/rcp_dev_x", "application/json", `{"content":"x"}`), 401)
	if r := e.hook("/hooks/discord/"+sCred, "application/json", `{"content":"x"}`); r.json(t)["code"] != float64(50027) {
		t.Errorf("wrong-secret answer %s lacks Discord's invalid-token code", r.Body)
	}
	if string(e.hook("/hooks/slack/nope", "application/json", `{"text":"x"}`).Body) != "invalid_token" {
		t.Error("unknown Slack secret did not answer invalid_token")
	}
	wantStatus(t, "get on hook", e.do(req{method: "GET", path: "/hooks/discord/" + dCred}), 405)
	if len(e.stored()) != 0 {
		t.Fatal("a refused request stored a message")
	}

	wantStatus(t, "valid", e.hook("/hooks/discord/"+dCred, "application/json", `{"content":"1"}`), 204)
	rot := e.do(a.req("POST", "/api/v1/admin/integrations/"+dID+"/rotate", nil)).json(t)
	wantStatus(t, "old secret after rotation", e.hook("/hooks/discord/"+dCred, "application/json", `{"content":"2"}`), 401)
	wantStatus(t, "new secret", e.hook("/hooks/discord/"+rot["credential"].(string), "application/json", `{"content":"3"}`), 204)

	e.do(a.req("PATCH", "/api/v1/admin/integrations/"+dID, map[string]any{"enabled": false}))
	wantStatus(t, "disabled integration", e.hook("/hooks/discord/"+rot["credential"].(string), "application/json", `{"content":"4"}`), 403)
	if n := len(e.stored()); n != 2 {
		t.Errorf("stored %d messages, want 2", n)
	}
}

// Intent: "secret path segments masked" in logs - neither the secret nor the body reaches the log, even for errors.
func TestHookSecretAndBodyNeverLogged(t *testing.T) {
	e := newEnv(t, nil)
	a := e.login()
	_, d := e.createIntegration(a, "D", "discord")
	_, s := e.createIntegration(a, "S", "slack")
	e.hook("/hooks/discord/"+d+"?wait=true", "application/json", `{"content":"body-marker-d"}`)
	e.hook("/hooks/slack/"+s, "application/json", `{"text":"body-marker-s"}`)
	e.hook("/hooks/slack/"+d+"x", "application/json", `{"text":"body-marker-bad"}`)
	e.hook("/hooks/discord/"+d, "application/json", `{`)
	logs := e.logs.String()
	for _, secretText := range []string{d, s, strings.TrimPrefix(d, secret.PrefixSource), "body-marker"} {
		if strings.Contains(logs, secretText) {
			t.Errorf("log contains %q:\n%s", secretText, logs)
		}
	}
	if !strings.Contains(logs, "/hooks/discord/{secret}") {
		t.Errorf("log lacks the masked route:\n%s", logs)
	}
}

// Intent: admin shows the address once with the secret path ("address and credential shown once with Copy").
func TestCreateWebhookIntegrationReturnsSecretURL(t *testing.T) {
	e := newEnv(t, nil)
	a := e.login()
	for _, proto := range []string{"discord", "slack"} {
		r := e.do(a.req("POST", "/api/v1/admin/integrations", map[string]string{"name": proto, "protocol": proto}))
		m := r.json(t)
		want := e.ts.URL + "/hooks/" + proto + "/" + m["credential"].(string)
		if m["webhook_url"] != want {
			t.Errorf("%s webhook_url = %v, want %s", proto, m["webhook_url"], want)
		}
		if !strings.Contains(m["example"].(string), want) {
			t.Errorf("%s example does not use the webhook URL: %v", proto, m["example"])
		}
		got := e.hook(strings.TrimPrefix(want, e.ts.URL), "application/json", `{"content":"x","text":"x"}`)
		if got.Status != 204 && got.Status != 200 {
			t.Errorf("%s: the returned URL answered %d", proto, got.Status)
		}
	}
	r := e.do(a.req("POST", "/api/v1/admin/integrations", map[string]string{"name": "n", "protocol": "ntfy"}))
	if _, has := r.json(t)["webhook_url"]; has {
		t.Error("a ntfy integration was given a webhook URL")
	}
	if r := e.do(a.req("GET", "/api/v1/admin/integrations", nil)); bytes.Contains(r.Body, []byte("/hooks/")) {
		t.Errorf("listing exposes webhook URLs: %s", r.Body)
	}
}

// Intent: "Slack text" answers "200 ok" and the message is stored with the Slack protocol.
func TestSlackTextAnswersOK(t *testing.T) {
	e := newEnv(t, nil)
	a := e.login()
	id, cred := e.createIntegration(a, "Ha", "slack")
	r := e.hook("/hooks/slack/"+cred, "application/json", `{"text":"Door left open 🚪","channel":"#alerts","username":"ha"}`)
	wantStatus(t, "slack text", r, 200)
	if string(r.Body) != "ok" || !strings.HasPrefix(r.Header.Get("Content-Type"), "text/plain") {
		t.Errorf("answer = %q (%s), want plain-text ok", r.Body, r.Header.Get("Content-Type"))
	}
	m := e.stored()[0]
	if m.Text != "Door left open 🚪" || m.Source.IntegrationID != id || m.Source.Protocol != model.ProtocolSlack || m.Title != "" {
		t.Errorf("stored = %+v", m)
	}
	ct := "application/x-www-form-urlencoded"
	wantStatus(t, "form payload", e.hook("/hooks/slack/"+cred, ct, "payload=%7B%22text%22%3A%22legacy%20form%22%7D"), 200)
	if e.stored()[1].Text != "legacy form" {
		t.Errorf("form payload stored as %+v", e.stored()[1])
	}
}

// Intent: "block subset with fallback" - Uptime Kuma 2.x puts its blocks inside an attachment: header becomes the title, sections and fields the body, a button its label.
func TestSlackBlocksFromUptimeKumaShape(t *testing.T) {
	e := newEnv(t, nil)
	a := e.login()
	_, cred := e.createIntegration(a, "Kuma", "slack")
	payload := `{"text":"Uptime Kuma Alert: Web","attachments":[{"color":"#e01e5a","blocks":[
	 {"type":"header","text":{"type":"plain_text","text":"Uptime Kuma Alert"}},
	 {"type":"section","fields":[{"type":"mrkdwn","text":"*Message*\nWeb is down"},{"type":"mrkdwn","text":"*Time*\n2026-12-21 08:00"}]},
	 {"type":"divider"},
	 {"type":"context","elements":[{"type":"mrkdwn","text":"sent by kuma"}]},
	 {"type":"actions","elements":[{"type":"button","text":{"type":"plain_text","text":"Visit Uptime Kuma"},"url":"https://kuma.example.org"}]},
	 {"type":"image","image_url":"https://example.org/a.png","alt_text":"graph"}]}]}`
	wantStatus(t, "blocks", e.hook("/hooks/slack/"+cred, "application/json", payload), 200)
	m := e.stored()[0]
	if m.Title != "Uptime Kuma Alert" {
		t.Errorf("title = %q", m.Title)
	}
	want := "Message\nWeb is down\nTime\n2026-12-21 08:00\nsent by kuma\nVisit Uptime Kuma\ngraph"
	if m.Text != want {
		t.Errorf("text = %q, want %q", m.Text, want)
	}
	wantN := []string{"unsupported slack block type: actions", "unsupported slack block type: image"}
	if strings.Join(m.Metadata.FallbackNotices, "|") != strings.Join(wantN, "|") {
		t.Errorf("notices = %v, want %v", m.Metadata.FallbackNotices, wantN)
	}
}

// Intent: unknown blocks "do not drop silently" (edge-case 8): a placeholder and a notice when a block carries no text.
func TestSlackUnknownBlockWithoutTextGetsPlaceholder(t *testing.T) {
	e := newEnv(t, nil)
	a := e.login()
	_, cred := e.createIntegration(a, "S", "slack")
	wantStatus(t, "post", e.hook("/hooks/slack/"+cred, "application/json", `{"text":"hi","blocks":[{"type":"input"},{"nope":1}]}`), 200)
	m := e.stored()[0]
	if m.Title != "hi" || m.Text != "[unsupported block: input]" {
		t.Errorf("title/text = %q / %q", m.Title, m.Text)
	}
	if len(m.Metadata.FallbackNotices) != 2 {
		t.Errorf("notices = %v", m.Metadata.FallbackNotices)
	}
}

// Intent: Grafana's Slack contact point sends legacy attachments; they must stay readable.
func TestSlackLegacyAttachmentsFromGrafanaShape(t *testing.T) {
	e := newEnv(t, nil)
	a := e.login()
	_, cred := e.createIntegration(a, "Grafana", "slack")
	payload := `{"channel":"#alerts","username":"Grafana","text":"[FIRING:1] High CPU","attachments":[{"title":"[FIRING:1] High CPU","title_link":"https://g.example.org/alerting","text":"**Firing**\nValue: B=93","fallback":"[FIRING:1] High CPU","color":"#D63232","footer":"Grafana v12","ts":1766304000}]}`
	wantStatus(t, "grafana", e.hook("/hooks/slack/"+cred, "application/json", payload), 200)
	m := e.stored()[0]
	if m.Title != "[FIRING:1] High CPU" || m.Text != "Firing\nValue: B=93" || len(m.Styles) != 1 {
		t.Errorf("title/text = %q / %q", m.Title, m.Text)
	}
}

// Intent: "ok/error answers" - Slack's error words with matching statuses and nothing stored.
func TestSlackErrorAnswers(t *testing.T) {
	e := newEnv(t, nil)
	a := e.login()
	_, cred := e.createIntegration(a, "S", "slack")
	path := "/hooks/slack/" + cred
	cases := []struct {
		name, ct, body string
		status         int
		word           string
	}{
		{"no text", "application/json", `{"channel":"#a"}`, 400, "no_text"},
		{"blank text", "application/json", `{"text":"   ","blocks":[{"type":"divider"}]}`, 400, "no_text"},
		{"not json", "application/json", `hello`, 400, "invalid_payload"},
		{"form without payload", "application/x-www-form-urlencoded", `a=b`, 400, "invalid_payload"},
		{"too many blocks", "application/json", `{"blocks":[` + strings.TrimSuffix(strings.Repeat(`{"type":"divider"},`, 51), ",") + `]}`, 400, "invalid_payload"},
		{"too large", "application/json", `{"text":"` + strings.Repeat("a", 70000) + `"}`, 413, "payload_too_large"},
		{"text over message limit", "application/json", `{"text":"` + strings.Repeat("a", 33000) + `"}`, 400, "invalid_payload"},
	}
	for _, c := range cases {
		r := e.hook(path, c.ct, c.body)
		if r.Status != c.status || string(r.Body) != c.word {
			t.Errorf("%s: %d %q, want %d %q", c.name, r.Status, r.Body, c.status, c.word)
		}
	}
	if len(e.stored()) != 0 {
		t.Error("a refused message was stored")
	}
}

// Intent: "retries included" - a sender that retries after a refusal ends with exactly one stored message and never an acknowledged loss.
func TestHookRetriesAfterStorageLockAndRateLimit(t *testing.T) {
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
	cfg.SourceRatePerMin, cfg.SourceBurst = 60, 3
	srv, _ := api.New(st, hub.New(), cfg)
	ts := httptest.NewServer(srv.Handler())
	t.Cleanup(ts.Close)
	e := &env{t: t, st: st, ts: ts, clk: clk}
	a := e.login()
	_, dCred := e.createIntegration(a, "D", "discord")
	_, sCred := e.createIntegration(a, "S", "slack")

	raw, _ := sql.Open("sqlite", "file:"+path)
	defer raw.Close()
	conn, _ := raw.Conn(context.Background())
	defer conn.Close()
	conn.ExecContext(context.Background(), "BEGIN IMMEDIATE")
	r := e.hook("/hooks/discord/"+dCred, "application/json", `{"content":"retry me"}`)
	wantStatus(t, "discord while locked", r, 503)
	if r.Header.Get("Retry-After") == "" || r.json(t)["message"] == nil {
		t.Errorf("503 lacks Retry-After or Discord-shaped body: %v %s", r.Header, r.Body)
	}
	r = e.hook("/hooks/slack/"+sCred, "application/json", `{"text":"retry me too"}`)
	wantStatus(t, "slack while locked", r, 503)
	if r.Header.Get("Retry-After") == "" || strings.Contains(string(r.Body), " ") {
		t.Errorf("Slack 503 should be one plain word with Retry-After: %v %q", r.Header, r.Body)
	}
	conn.ExecContext(context.Background(), "ROLLBACK")
	if len(e.stored()) != 0 {
		t.Fatal("a refused message was stored")
	}
	wantStatus(t, "discord retry", e.hook("/hooks/discord/"+dCred, "application/json", `{"content":"retry me"}`), 204)
	wantStatus(t, "slack retry", e.hook("/hooks/slack/"+sCred, "application/json", `{"text":"retry me too"}`), 200)
	if n := len(e.stored()); n != 2 {
		t.Fatalf("stored %d messages after retries, want 2", n)
	}

	// Refused attempts and retries spend the same per-integration budget; the fourth request is limited.
	wantStatus(t, "second post", e.hook("/hooks/discord/"+dCred, "application/json", `{"content":"b"}`), 204)
	r = e.hook("/hooks/discord/"+dCred, "application/json", `{"content":"c"}`)
	wantStatus(t, "fourth post", r, 429)
	if r.Header.Get("Retry-After") == "" || r.json(t)["retry_after"] == nil {
		t.Errorf("429 lacks Retry-After or retry_after: %v %s", r.Header, r.Body)
	}
	r = e.hook("/hooks/slack/"+sCred, "application/json", `{"text":"b"}`)
	r = e.hook("/hooks/slack/"+sCred, "application/json", `{"text":"c"}`)
	if r.Status != 429 || string(r.Body) != "rate_limited" {
		t.Errorf("slack limited answer = %d %q", r.Status, r.Body)
	}
	clk.Advance(2 * time.Second)
	wantStatus(t, "retry after waiting", e.hook("/hooks/discord/"+dCred, "application/json", `{"content":"c"}`), 204)
	count := 0
	for _, m := range e.stored() {
		if m.Text == "c" {
			count++
		}
	}
	if count != 1 {
		t.Errorf("message c stored %d times, want 1", count)
	}
}

// Intent: Komodo's alerts, which prompted this, arrive with Slack's marks: the
// words are stored clean, the styles beside them, and a plain_text block is untouched.
func TestSlackMarksBecomeStyles(t *testing.T) {
	e := newEnv(t, nil)
	a := e.login()
	_, cred := e.createIntegration(a, "Komodo", "slack")
	payload := `{"text":"*OK* ✅","blocks":[
	 {"type":"section","text":{"type":"mrkdwn","text":"🟢 *vencloud* (Germania) is now *connected*"}},
	 {"type":"section","text":{"type":"plain_text","text":"*as is* &amp; <b>x</b>"}}]}`
	wantStatus(t, "komodo", e.hook("/hooks/slack/"+cred, "application/json", payload), 200)
	m := e.stored()[0]
	if m.Title != "OK ✅" || m.Text != "🟢 vencloud (Germania) is now connected\n*as is* & <b>x</b>" {
		t.Errorf("title/text = %q / %q", m.Title, m.Text)
	}
	// The emoji counts as two, as in JavaScript and Kotlin strings.
	want := []model.TextStyle{{Style: "bold", Start: 3, End: 11}, {Style: "bold", Start: 30, End: 39}}
	if !slices.Equal(m.Styles, want) {
		t.Errorf("styles = %+v, want %+v", m.Styles, want)
	}
}
