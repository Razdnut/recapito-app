package api_test

import (
	"net/http"
	"strings"
	"testing"

	"recapito/server/internal/api"
)

func TestTelegramSendMessage(t *testing.T) {
	e := newEnv(t, nil)
	a := e.login()
	_, token := e.createIntegration(a, "Alerts", "telegram")
	send := "/bot" + token + "/sendMessage"

	cases := []struct {
		name, method, path, contentType, body string
		text, priority, link, notice          string
	}{
		{name: "alertmanager default", path: send, contentType: "application/json",
			body: `{"chat_id":"1","text":"Alerts Firing:\na &lt; b","parse_mode":"HTML","disable_web_page_preview":"true"}`, text: "Alerts Firing:\na < b", priority: "default"},
		{name: "html", path: send, contentType: "application/json",
			body: `{"chat_id":1,"text":"<b>Down</b> <a href=\"https://e.com/x\">log</a> 2<3","parse_mode":"HTML"}`, text: "Down log 2<3", priority: "default", link: "https://e.com/x"},
		{name: "markdown escapes only", path: send, contentType: "application/json",
			body: `{"chat_id":1,"text":"v1\\.2 done\\!","parse_mode":"MarkdownV2","disable_notification":true}`, text: "v1.2 done!", priority: "low"},
		{name: "form with buttons", path: send, contentType: "application/x-www-form-urlencoded",
			body: `chat_id=@me&text=a%26b&reply_markup=%7B%7D`, text: "a&b", priority: "default", notice: "buttons"},
		{name: "query", method: http.MethodGet, path: send + "?chat_id=1&text=from+curl", text: "from curl", priority: "default"},
		{name: "photo by address", path: "/bot" + token + "/sendPhoto", contentType: "application/json",
			body: `{"chat_id":1,"photo":"https://e.com/a.png"}`, text: "Files received: a.png", priority: "default"},
		{name: "photo by Telegram id", path: "/bot" + token + "/sendPhoto", contentType: "application/json",
			body: `{"chat_id":1,"photo":"AgACAgQAAx"}`, text: "Files received: photo", priority: "default", notice: "not stored"},
	}
	for _, c := range cases {
		if c.method == "" {
			c.method = http.MethodPost
		}
		res := e.do(req{method: c.method, path: c.path, raw: strings.NewReader(c.body), header: withType(nil, c.contentType)})
		if res.Status != http.StatusOK || res.json(t)["ok"] != true {
			t.Fatalf("%s: %d %s", c.name, res.Status, res.Body)
		}
		title, text, priority, link, notices := e.last()
		if title != "" || text != c.text || priority != c.priority || link != c.link {
			t.Errorf("%s: got %q %q %q %q", c.name, title, text, priority, link)
		}
		if got := strings.Join(notices, ";"); (c.notice == "") != (got == "") || !strings.Contains(got, c.notice) {
			t.Errorf("%s: notices %q", c.name, got)
		}
	}

	ct, body := multipartBody(t, map[string]string{"chat_id": "1", "caption": "backup"}, map[string]string{"document": "data"})
	if res := e.hook("/bot"+token+"/sendDocument", ct, body); res.Status != http.StatusOK {
		t.Fatalf("multipart: %d %s", res.Status, res.Body)
	}
	if _, text, _, _, notices := e.last(); text != "backup" || len(notices) != 0 {
		t.Errorf("multipart: %q %v", text, notices)
	}

	if res := e.do(req{method: http.MethodGet, path: "/bot" + token + "/getMe"}); res.Status != http.StatusOK {
		t.Errorf("getMe: %d %s", res.Status, res.Body)
	}
	for name, c := range map[string]struct {
		path, body string
		status     int
	}{
		"empty":          {send, `{"chat_id":1}`, http.StatusBadRequest},
		"wrong token":    {"/botrcp_src_nope/sendMessage", `{"text":"x"}`, http.StatusUnauthorized},
		"unknown method": {"/bot" + token + "/getUpdates", `{}`, http.StatusNotFound},
		"not a bot path": {"/something/else", `{"text":"x"}`, http.StatusNotFound},
	} {
		res := e.hook(c.path, "application/json", c.body)
		if res.Status != c.status {
			t.Errorf("%s: %d %s", name, res.Status, res.Body)
		}
	}
}

// The Bot API pattern matches any two segments, so the admin app's own
// two-segment addresses must still reach it.
func TestTelegramPatternLeavesTheAdminAppAlone(t *testing.T) {
	e := newEnv(t, func(c *api.Config) {
		c.Web = http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) { w.Write([]byte("app")) })
	})
	for _, path := range []string{"/assets/index.js", "/integrations/int_1", "/bot/x"} {
		if res := e.do(req{method: http.MethodGet, path: path}); res.Status != http.StatusOK || string(res.Body) != "app" {
			t.Errorf("%s: %d %s", path, res.Status, res.Body)
		}
	}
}
