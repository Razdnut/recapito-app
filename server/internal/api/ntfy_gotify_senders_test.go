package api_test

import (
	"encoding/base64"
	"encoding/json"
	"os"
	"path/filepath"
	"reflect"
	"strings"
	"testing"

	"recapito/server/internal/model"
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

// Intent: "prove the ntfy and Gotify receivers against the senders already in use" -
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

// Intent: the maintainer chose to accept icon, markdown and an actions list of only view
// entries, keep the text and note the unapplied options in metadata; any other action
// stays refused with 400.
func TestNtfyStoresViewActionsIconMarkdownAndRefusesOtherActions(t *testing.T) {
	e := newEnv(t, nil)
	a := e.login()
	_, cred := e.createIntegration(a, "Kuma", "ntfy")
	auth := ntfyAuthHdr(cred)["Authorization"]
	h := func(k, v string) map[string]string { return map[string]string{"Authorization": auth, k: v} }
	const viewNotice = "ntfy view actions were received and not applied"
	cases := []struct {
		what       string
		hdr        map[string]string
		path, body string
		want       int
		text       string // stored text, when accepted
		notice     string // stored fallback notice, "" for none
	}{
		{"json markdown", ntfyAuthHdr(cred), "/", `{"topic":"alerts","message":"**x**","markdown":true}`, 200, "**x**", "ntfy markdown were received and not applied"},
		{"json bad icon", ntfyAuthHdr(cred), "/", `{"topic":"alerts","message":"x","icon":"javascript:alert(1)"}`, 400, "", ""},
		{"json http action", ntfyAuthHdr(cred), "/", `{"topic":"alerts","message":"x","actions":[{"action":"view","label":"a","url":"https://e.com"},{"action":"http","label":"b","url":"https://e.com"}]}`, 400, "", ""},
		{"json broadcast", ntfyAuthHdr(cred), "/", `{"topic":"alerts","message":"x","actions":[{"action":"broadcast","label":"b"}]}`, 400, "", ""},
		{"json empty actions", ntfyAuthHdr(cred), "/", `{"topic":"alerts","message":"e1","actions":[ ]}`, 200, "e1", ""},
		{"json view action", ntfyAuthHdr(cred), "/", `{"topic":"alerts","message":"j1","actions":[{"action":"view","label":"a","url":"https://e.com"}]}`, 200, "j1", viewNotice},
		{"header view", h("Actions", "view, Open, https://e.com; view, Two, https://e.com/2"), "/alerts", "h1", 200, "h1", viewNotice},
		{"header keyed view", h("X-Actions", "action=view, label=Open, url=https://e.com"), "/alerts", "h2", 200, "h2", viewNotice},
		{"header keyed view, action last", h("Actions", "label=Open, url=https://e.com, action=view"), "/alerts", "h3", 200, "h3", viewNotice},
		{"header quoted semicolon", h("Actions", `view, "Open; now", "https://e.com/?a=1;b=2"`), "/alerts", "h4", 200, "h4", viewNotice},
		{"header json array", h("Actions", `[{"action":"view","label":"a","url":"https://e.com"}]`), "/alerts", "h5", 200, "h5", viewNotice},
		{"header empty json array", h("Actions", `[]`), "/alerts", "h6", 200, "h6", ""},
		{"header escaped quote", h("Actions", `view, "Say \"hi\"; now", https://e.com`), "/alerts", "h7", 200, "h7", viewNotice},
		{"header unquoted backslash before separator", h("Actions", `label=Back\, action=view, url=https://e.com`), "/alerts", "h9", 200, "h9", viewNotice},
		{"header unfinished quote", h("Actions", `view, "Open, https://e.com`), "/alerts", "x", 400, "", ""},
		{"header repeated kind, http last", h("Actions", "action=view, label=a, action=http, url=https://e.com"), "/alerts", "x", 400, "", ""},
		{"header repeated kind, view last", h("Actions", "action=http, label=a, action=view, url=https://e.com"), "/alerts", "h8", 200, "h8", viewNotice},
		{"header http", h("Actions", "view, Open, https://e.com; http, Go, https://e.com"), "/alerts", "x", 400, "", ""},
		{"header keyed http", h("Actions", "label=Go, action=http, url=https://e.com"), "/alerts", "x", 400, "", ""},
		{"header quoted http after semicolon", h("Actions", `view, "a;b", https://e.com; broadcast, c`), "/alerts", "x", 400, "", ""},
		{"header icon", h("Icon", "https://e.com/i.png"), "/alerts", "i1", 200, "i1", "ntfy icon were received and not applied"},
		{"header markdown", h("Markdown", "yes"), "/alerts", "m1", 200, "m1", "ntfy markdown were received and not applied"},
		{"header icon not http", h("Icon", "file:///etc/passwd"), "/alerts", "x", 400, "", ""},
	}
	stored := 0
	for _, c := range cases {
		r := e.send("POST", c.path, c.hdr, c.body)
		wantStatus(t, c.what, r, c.want)
		got := e.stored()
		if c.want == 400 {
			if len(got) != stored {
				t.Errorf("%s: refused request stored a message", c.what)
			}
			if strings.Contains(c.what, "action") && !strings.Contains(string(r.Body), "unsupported ntfy option: actions") {
				t.Errorf("%s: error %s does not name actions", c.what, r.Body)
			}
			continue
		}
		stored++
		if len(got) != stored {
			t.Fatalf("%s: %d messages stored, want %d", c.what, len(got), stored)
		}
		var m *model.Message
		for i := range got {
			if got[i].Text == c.text {
				m = &got[i]
			}
		}
		if m == nil {
			t.Errorf("%s: no stored message with text %q", c.what, c.text)
			continue
		}
		if n := strings.Join(m.Metadata.FallbackNotices, "|"); n != c.notice {
			t.Errorf("%s: notice %q, want %q", c.what, n, c.notice)
		}
	}
}
