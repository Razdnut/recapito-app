package api_test

import (
	"net/http"
	"strings"
	"testing"
)

func TestAppriseReadsWhatAppriseSends(t *testing.T) {
	e := newEnv(t, nil)
	a := e.login()
	_, key := e.createIntegration(a, "Tools", "apprise")

	cases := []struct {
		name, path, contentType, body string
		header                        map[string]string
		title, text, priority         string
		notice                        string
	}{
		{name: "client v2 json", path: "/notify", contentType: "application/json", header: map[string]string{"X-Apprise-Config-ID": key},
			body: `{"title":"Backup","body":"done","type":"success","version":"1"}`, title: "Backup", text: "done", priority: "default"},
		{name: "client v1 json", path: "/notify/" + key, contentType: "application/json",
			body: `{"title":"Disk","body":"**full**","type":"failure","format":"markdown"}`, title: "Disk", text: "full", priority: "urgent"},
		{name: "html page", path: "/notify/" + key, contentType: "text/html", body: `<p>Disk <b>full</b></p><script>x()</script>`, text: "Disk full", priority: "default"},
		{name: "form", path: "/notify/" + key + "/", contentType: "application/x-www-form-urlencoded",
			body: "body=hot&type=warning&urls=mailto%3A%2F%2Fu%3Apw%40host", text: "hot", priority: "high", notice: "urls were received and not used"},
		{name: "plain with headers", path: "/notify/" + key, contentType: "text/plain",
			header: map[string]string{"X-Apprise-Title": "Deploy", "X-Apprise-Type": "info"}, body: "a=b is deployed", title: "Deploy", text: "a=b is deployed", priority: "default"},
		{name: "query and attachment", path: "/notify/" + key + "?title=Q", contentType: "application/json",
			body: `{"attachments":[{"filename":"a","base64":"eA=="}]}`, title: "Q", text: "Attachments received and not stored.", priority: "default", notice: "not stored"},
		{name: "header wins", path: "/notify/wrong", contentType: "application/json", header: map[string]string{"X-Apprise-Config-ID": key},
			body: `{"body":"x"}`, text: "x", priority: "default"},
	}
	for _, c := range cases {
		res := e.do(req{method: http.MethodPost, path: c.path, raw: strings.NewReader(c.body), header: withType(c.header, c.contentType)})
		if res.Status != http.StatusOK {
			t.Fatalf("%s: status %d %s", c.name, res.Status, res.Body)
		}
		title, text, priority, _, notices := e.last()
		if title != c.title || text != c.text || priority != c.priority {
			t.Errorf("%s: got %q %q %q", c.name, title, text, priority)
		}
		if got := strings.Join(notices, ";"); (c.notice == "") != (got == "") || !strings.Contains(got, c.notice) || strings.Contains(got, "pw") {
			t.Errorf("%s: notices %q", c.name, got)
		}
	}

	ct, body := multipartBody(t, map[string]string{"title": "Log", "body": "see file"}, map[string]string{"file01": "data"})
	if res := e.hook("/notify/"+key, ct, body); res.Status != http.StatusOK {
		t.Fatalf("multipart: %d %s", res.Status, res.Body)
	}
	if _, text, _, _, notices := e.last(); text != "see file" || len(notices) != 1 {
		t.Errorf("multipart: %q %v", text, notices)
	}

	for name, c := range map[string]struct {
		path, body string
		status     int
	}{
		"empty":     {"/notify/" + key, `{}`, http.StatusBadRequest},
		"a list":    {"/notify/" + key, `[1]`, http.StatusBadRequest},
		"wrong key": {"/notify/rcp_src_nope", `{"body":"x"}`, http.StatusUnauthorized},
	} {
		if res := e.hook(c.path, "application/json", c.body); res.Status != c.status {
			t.Errorf("%s: status %d %s", name, res.Status, res.Body)
		}
	}
}

// An integration made before Apprise may use "notify" as its ntfy topic.
func TestNtfyTopicNamedNotifyStillWorks(t *testing.T) {
	e := newEnv(t, nil)
	a := e.login()
	made := e.do(a.req("POST", "/api/v1/admin/integrations", map[string]string{"name": "old", "protocol": "ntfy", "topic": "notify"}))
	cred, _ := made.json(t)["credential"].(string)
	res := e.do(req{method: http.MethodPost, path: "/notify", raw: strings.NewReader("still here"), header: map[string]string{"Authorization": "Bearer " + cred}})
	if res.Status != http.StatusOK {
		t.Fatalf("status %d %s", res.Status, res.Body)
	}
	if _, text, _, _, _ := e.last(); text != "still here" {
		t.Errorf("text %q", text)
	}
}

func withType(h map[string]string, contentType string) map[string]string {
	out := map[string]string{"Content-Type": contentType}
	for k, v := range h {
		out[k] = v
	}
	return out
}

// The payloads are the documented examples of each product.
func TestSlackReadsMattermostAndRocketChatExamples(t *testing.T) {
	e := newEnv(t, nil)
	a := e.login()
	_, key := e.createIntegration(a, "Chat", "slack")
	path := "/hooks/slack/" + key
	for _, c := range []struct{ name, contentType, body, text, link string }{
		{"mattermost", "application/json", `{"text":"Hello, this is some text\nThis is more text. :tada:"}`, "Hello, this is some text\nThis is more text. :tada:", ""},
		{"mattermost payload without type", "", `payload={"text":"Hello"}`, "Hello", ""},
		{"mattermost card", "application/json", `{"channel":"town-square","username":"bot","text":"We won","props":{"card":"Amount: 300"}}`, "We won\nAmount: 300", ""},
		{"rocket.chat", "application/json", `{"alias":"Gruggy","emoji":":smirk:","text":"Example message","attachments":[{"title":"Rocket.Chat","title_link":"https://rocket.chat","text":"Rocket.Chat, the best open source chat","image_url":"/images/integration-attachment-example.png","color":"#764FA5"}]}`, "", "https://rocket.chat"},
	} {
		res := e.do(req{method: http.MethodPost, path: path, raw: strings.NewReader(c.body), header: withType(nil, c.contentType)})
		if res.Status != http.StatusOK {
			t.Fatalf("%s: status %d %s", c.name, res.Status, res.Body)
		}
		title, text, _, link, _ := e.last()
		if c.name == "rocket.chat" {
			if title != "Example message" || !strings.Contains(text, "best open source chat") || link != c.link {
				t.Errorf("%s: got %q %q %q", c.name, title, text, link)
			}
		} else if text != c.text {
			t.Errorf("%s: got %q %q", c.name, title, text)
		}
	}
}
