package api_test

import (
	"context"
	"strings"
	"testing"
	"time"

	"recapito/server/internal/store"
)

func (e *env) webhook(a admin) (id, path string) {
	e.t.Helper()
	id, cred := e.createIntegration(a, "Alerts", "webhook")
	return id, "/hooks/webhook/" + cred
}

func (e *env) post(path, contentType, body string) resp {
	e.t.Helper()
	return e.do(req{method: "POST", path: path, raw: strings.NewReader(body), header: map[string]string{"Content-Type": contentType}})
}

func (e *env) last() (title, text, priority, link string, notices []string) {
	e.t.Helper()
	p, err := e.st.List(context.Background(), store.MessageFilter{Limit: 200})
	if err != nil || len(p.Messages) == 0 {
		e.t.Fatalf("no message stored: %v", err)
	}
	m := p.Messages[len(p.Messages)-1]
	return m.Title, m.Text, string(m.Priority.Mapped), m.Metadata.ClickURL, m.Metadata.FallbackNotices
}

// Intent: the generic webhook takes JSON, forms and text, and picks title and text itself.
func TestWebhookReadsWhatItIsSent(t *testing.T) {
	e := newEnv(t, nil)
	_, path := e.webhook(e.login())
	for _, c := range []struct{ name, contentType, body, title, text string }{
		{"json", "application/json", `{"title":"Down","message":"db is down"}`, "Down", "db is down"},
		{"other names", "application/vnd.x+json", `{"subject":"S","body":"B"}`, "S", "B"},
		{"form", "application/x-www-form-urlencoded", "title=F&text=from+a+form", "F", "from a form"},
		{"curl -d json", "application/x-www-form-urlencoded", `{"message":"a=b"}`, "", "a=b"},
		{"curl -d sentence", "application/x-www-form-urlencoded", "disk usage = 91%", "", "disk usage = 91%"},
		{"text", "text/plain", "Backup finished\nwith 0 errors", "", "Backup finished\nwith 0 errors"},
		{"no fields", "application/json", `{"host":"nas","up":false}`, "", "{\n  \"host\": \"nas\",\n  \"up\": false\n}"},
		{"large number", "application/json", `{"message":12345678901234567890}`, "", "12345678901234567890"},
	} {
		wantStatus(t, c.name, e.post(path, c.contentType, c.body), 200)
		title, text, priority, _, notices := e.last()
		if title != c.title || text != c.text || priority != "default" || len(notices) != 0 {
			t.Errorf("%s: title %q text %q priority %s notices %v", c.name, title, text, priority, notices)
		}
	}
	wantStatus(t, "broken json", e.post(path, "application/json", `{"message":`), 200)
	if _, text, _, _, notices := e.last(); text != `{"message":` || len(notices) != 1 {
		t.Errorf("broken JSON: %q %v", text, notices)
	}
	wantStatus(t, "empty", e.post(path, "application/json", "  "), 400)
	wantStatus(t, "too large", e.post(path, "text/plain", strings.Repeat("x", 70<<10)), 413)
}

// Intent: the admin picks fields from the last payload; a missing one never loses the alert.
func TestWebhookMappingAndSample(t *testing.T) {
	e := newEnv(t, nil)
	a := e.login()
	id, path := e.webhook(a)
	admin := "/api/v1/admin/integrations/" + id
	wantStatus(t, "no sample yet", e.do(a.req("GET", admin+"/sample", nil)), 404)

	alert := `{"status":"firing","commonLabels":{"alertname":"DiskFull","severity":"critical"},"externalURL":"https://am.example.com","alerts":[{"labels":{"instance":"nas"}}]}`
	wantStatus(t, "first", e.post(path, "application/json", alert), 200)
	r := e.do(a.req("GET", admin+"/sample", nil))
	wantStatus(t, "sample", r, 200)
	got := r.json(t)
	if got["body"] != alert {
		t.Errorf("sample body = %v", got["body"])
	}
	var paths []string
	for _, f := range got["fields"].([]any) {
		paths = append(paths, f.(map[string]any)["path"].(string))
	}
	if want := "alerts.0.labels.instance commonLabels.alertname commonLabels.severity externalURL status"; strings.Join(paths, " ") != want {
		t.Errorf("fields = %v", paths)
	}

	mapping := map[string]string{"title": "commonAnnotations.summary|commonLabels.alertname", "text": "alerts.0.labels.instance", "priority": "commonLabels.severity", "link": "externalURL"}
	wantStatus(t, "mapping without CSRF", e.do(req{method: "PUT", path: admin + "/mapping", cookie: a.cookie, body: mapping}), 403)
	wantStatus(t, "mapping", e.do(a.req("PUT", admin+"/mapping", mapping)), 200)
	wantStatus(t, "mapped", e.post(path, "application/json", alert), 200)
	title, text, priority, link, notices := e.last()
	if title != "DiskFull" || text != "nas" || priority != "urgent" || link != "https://am.example.com" || len(notices) != 0 {
		t.Errorf("mapped: %q %q %s %q %v", title, text, priority, link, notices)
	}

	wantStatus(t, "other shape", e.post(path, "application/json", `{"message":"plain","commonLabels":{"severity":"odd"},"externalURL":"javascript:1"}`), 200)
	title, text, priority, link, notices = e.last()
	if title != "" || text != "plain" || priority != "default" || link != "" || len(notices) != 4 {
		t.Errorf("other shape: %q %q %s %q %v", title, text, priority, link, notices)
	}

	other, _ := e.createIntegration(a, "N", "slack")
	wantStatus(t, "mapping on another protocol", e.do(a.req("PUT", "/api/v1/admin/integrations/"+other+"/mapping", mapping)), 404)
	wantStatus(t, "long path", e.do(a.req("PUT", admin+"/mapping", map[string]string{"title": strings.Repeat("a", 201)})), 400)
}

// Intent: the last payload is for the admin only and lasts no longer than a message.
func TestWebhookSampleIsPrivateAndExpires(t *testing.T) {
	e := newEnv(t, nil)
	a := e.login()
	id, path := e.webhook(a)
	sample := "/api/v1/admin/integrations/" + id + "/sample"
	_, dev := e.pairDevice(a, "Pixel")

	wantStatus(t, "send", e.post(path, "text/plain", "secret"), 200)
	wantStatus(t, "anonymous", e.do(req{method: "GET", path: sample}), 401)
	wantStatus(t, "device", e.do(req{method: "GET", path: sample, bearer: dev}), 401)
	wantStatus(t, "admin", e.do(a.req("GET", sample, nil)), 200)

	wantStatus(t, "clear", e.do(a.req("DELETE", "/api/v1/admin/messages", nil)), 204)
	wantStatus(t, "after clear", e.do(a.req("GET", sample, nil)), 404)

	wantStatus(t, "send again", e.post(path, "text/plain", "secret"), 200)
	wantStatus(t, "retention", e.do(a.req("PATCH", "/api/v1/admin/settings", map[string]int{"retention_hours": 1})), 200)
	e.clk.Advance(2 * time.Hour)
	if _, err := e.st.Prune(context.Background()); err != nil {
		t.Fatal(err)
	}
	if _, err := e.st.Sample(context.Background(), id); err == nil {
		t.Error("sample outlived retention")
	}
}
