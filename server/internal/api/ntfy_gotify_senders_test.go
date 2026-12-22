package api_test

import (
	"encoding/base64"
	"encoding/json"
	"os"
	"path/filepath"
	"reflect"
	"strings"
	"testing"
)

// What each recorded ntfy or Gotify sender request must become once stored:
// title, start of the text, the sender's own priority value, Recapito's level,
// and the fallback notice it must carry ("" for none).
var ntfyGotifyExpectations = map[string]struct {
	title, textPrefix string
	native            int
	mapped            string
	notice            string
}{
	"kuma-ntfy-01":      {"Disk Down [Uptime-Kuma]", "Disk is down", 5, "urgent", ""},
	"kuma-ntfy-02":      {"Site Down [Uptime-Kuma]", "Disk is down", 5, "urgent", "ntfy view actions were received and not applied"},
	"kuma-ntfy-03":      {"Site Up [Uptime-Kuma]", "Disk is back", 4, "high", "ntfy view actions were received and not applied"},
	"kuma-ntfy-04":      {"Site Down [Uptime-Kuma]", "Disk is down", 5, "urgent", "ntfy icon, view actions were received and not applied"},
	"kuma-gotify-01":    {"Uptime-Kuma", "down", 8, "high", ""},
	"kuma-gotify-02":    {"Uptime-Kuma", "down", 3, "low", ""},
	"apprise-ntfy-02":   {"Backup finished", "Nightly backup completed", 3, "default", ""},
	"apprise-gotify-01": {"Backup finished", "Nightly backup completed", 5, "default", ""},
}

// Intent (SCR-75): "prove the ntfy and Gotify receivers against the senders already in use" -
// each request Uptime Kuma 2.5.13 and apprise 2.1.0 really sent is replayed; it is either stored
// with its title, text and priority, or answered with the status the fixture documents.
func TestRecordedNtfyAndGotifySenders(t *testing.T) {
	files, _ := filepath.Glob("../../testdata/fixtures/senders/*.json")
	n := 0
	for _, f := range files {
		raw, err := os.ReadFile(f)
		if err != nil {
			t.Fatal(err)
		}
		var fx senderFixture
		if err := json.Unmarshal(raw, &fx); err != nil {
			t.Fatalf("%s: %v", f, err)
		}
		proto, _ := fx.Meta["protocol"].(string)
		if proto != "ntfy" && proto != "gotify" {
			continue
		}
		n++
		name := strings.TrimSuffix(filepath.Base(f), ".json")
		t.Run(name, func(t *testing.T) {
			e := newEnv(t, nil)
			a := e.login()
			_, cred := e.createIntegration(a, name, proto)
			sub := func(s string) string {
				s = strings.ReplaceAll(s, "{secret}", cred)
				s = strings.ReplaceAll(s, "{basic:kuma}", base64.StdEncoding.EncodeToString([]byte("kuma:"+cred)))
				return strings.ReplaceAll(s, "{basic:user}", base64.StdEncoding.EncodeToString([]byte("user:"+cred)))
			}
			hdr := map[string]string{}
			for k, v := range fx.Request.Headers {
				hdr[k] = sub(v)
			}
			r := e.send(fx.Request.Method, sub(fx.Request.Path), hdr, fx.Request.Body)
			if r.Status != fx.Response.Status {
				t.Fatalf("answered %d %q, fixture documents %d", r.Status, r.Body, fx.Response.Status)
			}
			if fx.Response.Body != "" {
				var have, want any
				if json.Unmarshal(r.Body, &have) != nil || json.Unmarshal([]byte(fx.Response.Body), &want) != nil || !reflect.DeepEqual(have, want) {
					t.Errorf("answer body %q, fixture documents %q", r.Body, fx.Response.Body)
				}
			}
			got := e.stored()
			if fx.Response.Status >= 400 {
				if len(got) != 0 {
					t.Errorf("refused request stored %d messages", len(got))
				}
				return
			}
			if len(got) != 1 {
				t.Fatalf("stored %d messages, want 1", len(got))
			}
			want, ok := ntfyGotifyExpectations[name]
			if !ok {
				t.Fatalf("no expectation for stored fixture %s", name)
			}
			m := got[0]
			if m.Title != want.title || !strings.HasPrefix(m.Text, want.textPrefix) {
				t.Errorf("stored title %q text %q, want %q / %q...", m.Title, m.Text, want.title, want.textPrefix)
			}
			if v := m.Priority.Original.Value; v == nil || *v != want.native || string(m.Priority.Mapped) != want.mapped {
				t.Errorf("stored priority %+v, want native %d mapped %s", m.Priority, want.native, want.mapped)
			}
			notices := strings.Join(m.Metadata.FallbackNotices, "|")
			if notices != want.notice {
				t.Errorf("notices %q, want %q", notices, want.notice)
			}
		})
	}
	if n < 11 {
		t.Fatalf("found %d ntfy and Gotify sender fixtures, want at least 11", n)
	}
}

// Intent (SCR-75 captain answer "store"): icon, markdown and an actions list of only view
// entries are accepted and noted; any other action stays refused with 400.
func TestNtfyStoresViewActionsIconMarkdownAndRefusesOtherActions(t *testing.T) {
	e := newEnv(t, nil)
	a := e.login()
	_, cred := e.createIntegration(a, "Kuma", "ntfy")
	auth := ntfyAuthHdr(cred)["Authorization"]
	h := func(k, v string) map[string]string { return map[string]string{"Authorization": auth, k: v} }
	for what, c := range map[string]struct {
		hdr        map[string]string
		path, body string
		want       int
	}{
		"json markdown":        {ntfyAuthHdr(cred), "/", `{"topic":"alerts","message":"**x**","markdown":true}`, 200},
		"json bad icon":        {ntfyAuthHdr(cred), "/", `{"topic":"alerts","message":"x","icon":"javascript:alert(1)"}`, 400},
		"json http action":     {ntfyAuthHdr(cred), "/", `{"topic":"alerts","message":"x","actions":[{"action":"view","label":"a","url":"https://e.com"},{"action":"http","label":"b","url":"https://e.com"}]}`, 400},
		"json broadcast":       {ntfyAuthHdr(cred), "/", `{"topic":"alerts","message":"x","actions":[{"action":"broadcast","label":"b"}]}`, 400},
		"header view":          {h("Actions", "view, Open, https://e.com; view, Two, https://e.com/2"), "/alerts", "x", 200},
		"header keyed view":    {h("X-Actions", "action=view, label=Open, url=https://e.com"), "/alerts", "x", 200},
		"header http":          {h("Actions", "view, Open, https://e.com; http, Go, https://e.com"), "/alerts", "x", 400},
		"header icon":          {h("Icon", "https://e.com/i.png"), "/alerts", "x", 200},
		"header markdown":      {h("Markdown", "yes"), "/alerts", "x", 200},
		"header icon not http": {h("Icon", "file:///etc/passwd"), "/alerts", "x", 400},
	} {
		r := e.send("POST", c.path, c.hdr, c.body)
		wantStatus(t, what, r, c.want)
		if c.want == 400 && strings.Contains(what, "action") || what == "header http" {
			if !strings.Contains(string(r.Body), "unsupported ntfy option: actions") {
				t.Errorf("%s: error %s does not name actions", what, r.Body)
			}
		}
	}
	if n := len(e.stored()); n != 5 {
		t.Errorf("stored %d messages, want the 5 accepted requests", n)
	}
}
