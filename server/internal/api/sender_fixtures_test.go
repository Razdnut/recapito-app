package api_test

import (
	"encoding/json"
	"net/url"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

type senderFixture struct {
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
	Meta map[string]any `json:"meta"`
}

// What each recorded sender's message must become, read from the stored messages
// the recording run produced: title, and the start of the text.
var senderExpectations = map[string]struct{ title, textPrefix string }{
	"curl-discord-json-01":        {"nightly", "backup finished"},
	"curl-discord-multipart-01":   {"From curl", "multipart"},
	"curl-discord-unsupported-01": {"", "x"},
	"curl-slack-text-01":          {"", "slack from curl"},
	"flaky-curl-discord-03":       {"", "after retries"},
	"flaky-curl-slack-03":         {"", "slack after retries"},
	"grafana-discord-01":          {"[FIRING:1] CPU high discord (e2e discord critical)", "**Firing**"},
	"grafana-slack-01":            {"[FIRING:1] CPU high slack (e2e slack critical)", "**Firing**"},
	"kuma-discord-02":             {"❌ Your service Closed port went down. ❌", "Service Name: Closed port"},
	"kuma-slack-01":               {"Closed port", "*Message*\n[Closed port] [🔴 Down]"},
	"ha-discord-01":               {"Home Assistant", "Front door opened at 08:15 ✅"},
	"ha-slack-01":                 {"", "Washer finished"},
}

// answeredNow lists recordings whose answer changed on purpose since they were
// made: Recapito then refused files and components, and now keeps the text.
var answeredNow = map[string]int{"curl-discord-unsupported-01": 204}

// Intent: "tests send from Uptime Kuma, Grafana, Home Assistant and curl scripts" - replay what those senders
// really posted (recorded by scripts/e2e-senders.sh) and require the answer the sender got then and the stored result.
func TestRecordedSenderRequestsAreAnsweredAsRecorded(t *testing.T) {
	files, _ := filepath.Glob("../../testdata/fixtures/senders/*.json")
	if len(files) == 0 {
		t.Fatal("no sender fixtures found; run scripts/e2e-senders.sh")
	}
	for _, f := range files {
		name := strings.TrimSuffix(filepath.Base(f), ".json")
		raw, err := os.ReadFile(f)
		if err != nil {
			t.Fatal(err)
		}
		var fx senderFixture
		if err := json.Unmarshal(raw, &fx); err != nil {
			t.Fatalf("%s: %v", name, err)
		}
		if fx.Meta["injected_fault"] == true {
			continue // the recorder's own 503, never reached the server
		}
		switch p, _ := fx.Meta["protocol"].(string); p {
		case "ntfy", "gotify":
			continue // TestRecordedNtfyAndGotifySenders
		case "", "discord", "slack":
		default:
			t.Errorf("%s: no replay handles protocol %q", name, p)
			continue
		}
		t.Run(name, func(t *testing.T) {
			e := newEnv(t, nil)
			a := e.login()
			proto := "discord"
			if strings.HasPrefix(fx.Request.Path, "/hooks/slack/") {
				proto = "slack"
			}
			_, cred := e.createIntegration(a, name, proto)
			u, _ := url.Parse(strings.Replace(fx.Request.Path, "{secret}", cred, 1))
			if fx.Request.Method != "POST" {
				t.Skip("recorded request is not a POST")
			}
			r := e.hook(u.RequestURI(), fx.Request.Headers["Content-Type"], fx.Request.Body)
			if now, ok := answeredNow[name]; ok {
				fx.Response.Status = now
			}
			if r.Status != fx.Response.Status {
				t.Fatalf("answered %d %q, recorded answer was %d %q", r.Status, r.Body, fx.Response.Status, fx.Response.Body)
			}
			if proto == "slack" && string(r.Body) != fx.Response.Body {
				t.Errorf("slack body %q, recorded %q", r.Body, fx.Response.Body)
			}
			if fx.Response.Status >= 400 {
				if n := len(e.stored()); n != 0 {
					t.Errorf("refused request stored %d messages", n)
				}
				return
			}
			got := e.stored()
			if len(got) != 1 {
				t.Fatalf("stored %d messages, want 1", len(got))
			}
			if want, ok := senderExpectations[name]; ok {
				if got[0].Title != want.title || !strings.HasPrefix(got[0].Text, want.textPrefix) {
					t.Errorf("stored title %q text %q, want title %q text starting %q", got[0].Title, got[0].Text, want.title, want.textPrefix)
				}
			}
		})
	}
}
