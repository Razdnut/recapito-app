package prototype_test

import (
	"bytes"
	"encoding/json"
	"io"
	"mime/multipart"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"sort"
	"strings"
	"testing"
	"time"

	"recapito/server/internal/model"
	"recapito/server/internal/prototype"
)

type recordedFixture struct {
	Request struct {
		Method  string            `json:"method"`
		Path    string            `json:"path"`
		Headers map[string]string `json:"headers"`
		Body    string            `json:"body"`
	} `json:"request"`
	Response struct {
		Status  int               `json:"status"`
		Headers map[string]string `json:"headers"`
		Body    string            `json:"body"`
		JSON    map[string]any    `json:"json"`
	} `json:"response"`
	Meta struct {
		Server      string `json:"server"`
		Image       string `json:"image"`
		Description string `json:"description"`
	} `json:"meta"`
}

func loadFixtures(t *testing.T, subdir string) []struct {
	name string
	data recordedFixture
} {
	t.Helper()
	dir := filepath.Join("..", "..", "testdata", "fixtures", subdir)
	entries, err := os.ReadDir(dir)
	if err != nil {
		t.Fatalf("read fixtures dir %s: %v", dir, err)
	}
	sort.Slice(entries, func(i, j int) bool { return entries[i].Name() < entries[j].Name() })
	var out []struct {
		name string
		data recordedFixture
	}
	for _, e := range entries {
		if e.IsDir() || !strings.HasSuffix(e.Name(), ".json") {
			continue
		}
		raw, err := os.ReadFile(filepath.Join(dir, e.Name()))
		if err != nil {
			t.Fatalf("read fixture %s: %v", e.Name(), err)
		}
		var fx recordedFixture
		if err := json.Unmarshal(raw, &fx); err != nil {
			t.Fatalf("parse fixture %s: %v", e.Name(), err)
		}
		out = append(out, struct {
			name string
			data recordedFixture
		}{name: e.Name(), data: fx})
	}
	if len(out) == 0 {
		t.Fatalf("no fixtures found in %s", dir)
	}
	return out
}

func newTestServer() (*prototype.Server, *httptest.Server) {
	fixed := time.Date(2026, 12, 21, 9, 0, 0, 0, time.UTC)
	srv := prototype.New(prototype.Config{
		NtfyToken:     "tk_fixture_ntfy_token",
		NtfyTopic:     "alerts",
		GotifyToken:   "A_fixture_gotify_token",
		DiscordSecret: "discord_secret_123",
		SlackSecret:   "slack_secret_456",
		Now:           func() time.Time { return fixed },
	})
	return srv, httptest.NewServer(srv.Handler())
}

// Intent: Piece 1 requires recorded ntfy 2.38.4 fixtures replayed against the
// receive prototype to verify HTTP status codes, response shapes, and internal translation.
func TestReplayNtfyFixtures(t *testing.T) {
	srv, ts := newTestServer()
	defer ts.Close()

	fixtures := loadFixtures(t, "ntfy")
	for _, fx := range fixtures {
		t.Run(fx.name, func(t *testing.T) {
			req, err := http.NewRequest(fx.data.Request.Method, ts.URL+fx.data.Request.Path, strings.NewReader(fx.data.Request.Body))
			if err != nil {
				t.Fatalf("build request: %v", err)
			}
			for k, v := range fx.data.Request.Headers {
				req.Header.Set(k, v)
			}

			resp, err := ts.Client().Do(req)
			if err != nil {
				t.Fatalf("do request: %v", err)
			}
			defer resp.Body.Close()
			bodyBytes, _ := io.ReadAll(resp.Body)

			if resp.StatusCode != fx.data.Response.Status {
				t.Fatalf("status = %d, want %d (body: %s)", resp.StatusCode, fx.data.Response.Status, string(bodyBytes))
			}

			if fx.data.Response.JSON != nil && resp.StatusCode == http.StatusOK {
				var got map[string]any
				if err := json.Unmarshal(bodyBytes, &got); err != nil {
					t.Fatalf("decode json response: %v (raw: %s)", err, string(bodyBytes))
				}
				for _, key := range []string{"event", "topic", "message", "title", "priority", "click"} {
					if wantVal, ok := fx.data.Response.JSON[key]; ok {
						if got[key] != wantVal {
							t.Errorf("response[%q] = %#v, want %#v", key, got[key], wantVal)
						}
					}
				}
			}

			if strings.Contains(fx.data.Request.Path, "/json") && resp.StatusCode == http.StatusOK {
				lines := strings.Split(strings.TrimSpace(string(bodyBytes)), "\n")
				wantLines := strings.Split(strings.TrimSpace(fx.data.Response.Body), "\n")
				if len(lines) != len(wantLines) {
					t.Fatalf("ndjson line count = %d, want %d", len(lines), len(wantLines))
				}
			}
		})
	}

	msgs := srv.Messages()
	if len(msgs) != 3 {
		t.Fatalf("stored ntfy messages = %d, want 3", len(msgs))
	}
	if msgs[1].Priority.Mapped != model.PriorityHigh || msgs[1].Title != "Disk usage warning" {
		t.Errorf("second ntfy message translated unexpectedly: %+v", msgs[1])
	}
	if msgs[2].Priority.Mapped != model.PriorityUrgent || msgs[2].Metadata.ClickURL != "https://status.example.com/db" {
		t.Errorf("third ntfy message translated unexpectedly: %+v", msgs[2])
	}
}

// Intent: Piece 1 requires recorded Gotify 3.2.0 fixtures replayed against the
// receive prototype to verify auth methods, JSON/form parsing, priority mapping, and response shape.
func TestReplayGotifyFixtures(t *testing.T) {
	srv, ts := newTestServer()
	defer ts.Close()

	fixtures := loadFixtures(t, "gotify")
	for _, fx := range fixtures {
		t.Run(fx.name, func(t *testing.T) {
			req, err := http.NewRequest(fx.data.Request.Method, ts.URL+fx.data.Request.Path, strings.NewReader(fx.data.Request.Body))
			if err != nil {
				t.Fatalf("build request: %v", err)
			}
			for k, v := range fx.data.Request.Headers {
				req.Header.Set(k, v)
			}

			resp, err := ts.Client().Do(req)
			if err != nil {
				t.Fatalf("do request: %v", err)
			}
			defer resp.Body.Close()
			bodyBytes, _ := io.ReadAll(resp.Body)

			if resp.StatusCode != fx.data.Response.Status {
				t.Fatalf("status = %d, want %d (body: %s)", resp.StatusCode, fx.data.Response.Status, string(bodyBytes))
			}

			if fx.data.Response.JSON != nil && resp.StatusCode == http.StatusOK {
				var got map[string]any
				if err := json.Unmarshal(bodyBytes, &got); err != nil {
					t.Fatalf("decode json response: %v", err)
				}
				for _, key := range []string{"message", "title", "priority"} {
					if wantVal, ok := fx.data.Response.JSON[key]; ok {
						if got[key] != wantVal {
							t.Errorf("response[%q] = %#v, want %#v", key, got[key], wantVal)
						}
					}
				}
				if got["id"] == nil || got["date"] == nil {
					t.Errorf("expected id and date in Gotify response, got: %+v", got)
				}
			}
		})
	}

	msgs := srv.Messages()
	if len(msgs) != 5 {
		t.Fatalf("stored gotify messages = %d, want 5", len(msgs))
	}
	if !msgs[0].Priority.Lossy || msgs[0].Priority.Mapped != model.PriorityHigh || *msgs[0].Priority.Original.Value != 7 {
		t.Errorf("first gotify message priority = %+v, want lossy high (original 7)", msgs[0].Priority)
	}
	if msgs[1].Priority.Mapped != model.PriorityMin || *msgs[1].Priority.Original.Value != 0 {
		t.Errorf("omitted gotify priority = %+v, want min (original 0)", msgs[1].Priority)
	}
	if msgs[2].Priority.Mapped != model.PriorityUrgent || *msgs[2].Priority.Original.Value != 9 {
		t.Errorf("form bearer gotify priority = %+v, want urgent (original 9)", msgs[2].Priority)
	}
}

// Intent: Piece 1 receive prototype must reject unsupported ntfy options,
// unsafe click URLs, and oversized bodies explicitly instead of silently dropping them.
func TestNtfyEdgeCases(t *testing.T) {
	_, ts := newTestServer()
	defer ts.Close()

	for _, hdr := range []string{"Attach", "Delay", "Actions", "Markdown"} {
		req, _ := http.NewRequest(http.MethodPost, ts.URL+"/alerts", strings.NewReader("hello"))
		req.Header.Set("Authorization", "Bearer tk_fixture_ntfy_token")
		req.Header.Set(hdr, "some-value")
		resp, err := ts.Client().Do(req)
		if err != nil {
			t.Fatalf("request with %s: %v", hdr, err)
		}
		resp.Body.Close()
		if resp.StatusCode != http.StatusBadRequest {
			t.Errorf("unsupported header %s status = %d, want 400", hdr, resp.StatusCode)
		}
	}

	req, _ := http.NewRequest(http.MethodPost, ts.URL+"/alerts", strings.NewReader("hello"))
	req.Header.Set("Authorization", "Bearer tk_fixture_ntfy_token")
	req.Header.Set("Click", "javascript:alert(1)")
	resp, err := ts.Client().Do(req)
	if err != nil {
		t.Fatalf("javascript click request: %v", err)
	}
	resp.Body.Close()
	if resp.StatusCode != http.StatusBadRequest {
		t.Errorf("javascript click status = %d, want 400", resp.StatusCode)
	}

	oversized := strings.Repeat("a", int(prototype.DefaultMaxBodyBytes)+10)
	reqBig, _ := http.NewRequest(http.MethodPost, ts.URL+"/alerts", strings.NewReader(oversized))
	reqBig.Header.Set("Authorization", "Bearer tk_fixture_ntfy_token")
	respBig, err := ts.Client().Do(reqBig)
	if err != nil {
		t.Fatalf("oversized request: %v", err)
	}
	respBig.Body.Close()
	if respBig.StatusCode != http.StatusRequestEntityTooLarge {
		t.Errorf("oversized status = %d, want 413", respBig.StatusCode)
	}
}

// Intent: Piece 1 receive prototype supports Discord JSON/multipart payload_json,
// 204 vs 200 ?wait=true, embeds subset, and explicit rejection of unsupported features.
func TestDiscordPrototypeAndEdgeCases(t *testing.T) {
	srv, ts := newTestServer()
	defer ts.Close()

	// 204 default
	resp, err := ts.Client().Post(
		ts.URL+"/hooks/discord/discord_secret_123",
		"application/json",
		strings.NewReader(`{"content":"Service restored","embeds":[{"title":"API","description":"200 OK","url":"https://status.example.com"}]}`),
	)
	if err != nil {
		t.Fatalf("discord post: %v", err)
	}
	resp.Body.Close()
	if resp.StatusCode != http.StatusNoContent {
		t.Fatalf("discord default status = %d, want 204", resp.StatusCode)
	}

	// 200 with ?wait=true and multipart payload_json
	var buf bytes.Buffer
	mw := multipart.NewWriter(&buf)
	_ = mw.WriteField("payload_json", `{"content":"Multipart alert"}`)
	_ = mw.Close()

	respWait, err := ts.Client().Post(
		ts.URL+"/hooks/discord/discord_secret_123?wait=true",
		mw.FormDataContentType(),
		&buf,
	)
	if err != nil {
		t.Fatalf("discord multipart post: %v", err)
	}
	defer respWait.Body.Close()
	if respWait.StatusCode != http.StatusOK {
		t.Fatalf("discord wait=true status = %d, want 200", respWait.StatusCode)
	}
	var waitOut map[string]any
	if err := json.NewDecoder(respWait.Body).Decode(&waitOut); err != nil {
		t.Fatalf("decode wait response: %v", err)
	}
	if waitOut["id"] == "" {
		t.Errorf("expected non-empty id on ?wait=true response, got %+v", waitOut)
	}

	// Unsupported components rejected
	respComp, err := ts.Client().Post(
		ts.URL+"/hooks/discord/discord_secret_123",
		"application/json",
		strings.NewReader(`{"content":"Click me","components":[{"type":1}]}`),
	)
	if err != nil {
		t.Fatalf("discord components post: %v", err)
	}
	respComp.Body.Close()
	if respComp.StatusCode != http.StatusBadRequest {
		t.Errorf("discord components status = %d, want 400", respComp.StatusCode)
	}

	if len(srv.Messages()) != 2 {
		t.Fatalf("stored discord messages = %d, want 2", len(srv.Messages()))
	}
	if srv.Messages()[0].Priority.Original.Scale != model.ScaleNone || srv.Messages()[0].Priority.Mapped != model.PriorityDefault {
		t.Errorf("discord priority = %+v, want scale=none mapped=default", srv.Messages()[0].Priority)
	}
}

// Intent: Piece 1 receive prototype supports Slack text/blocks, readable fallback
// notices for unknown block types, 200 ok, Slack-style errors, and cursor catch-up.
func TestSlackPrototypeAndCursorCatchUp(t *testing.T) {
	srv, ts := newTestServer()
	defer ts.Close()

	payload := `{
		"blocks": [
			{"type": "header", "text": {"type": "plain_text", "text": "Grafana Alert"}},
			{"type": "section", "text": {"type": "mrkdwn", "text": "High memory usage on node-1"}},
			{"type": "actions", "elements": []}
		]
	}`
	resp, err := ts.Client().Post(ts.URL+"/hooks/slack/slack_secret_456", "application/json", strings.NewReader(payload))
	if err != nil {
		t.Fatalf("slack post: %v", err)
	}
	bodyBytes, _ := io.ReadAll(resp.Body)
	resp.Body.Close()
	if resp.StatusCode != http.StatusOK || string(bodyBytes) != "ok" {
		t.Fatalf("slack response = (%d, %q), want (200, \"ok\")", resp.StatusCode, string(bodyBytes))
	}

	// Empty payload -> 400 no_text
	respEmpty, err := ts.Client().Post(ts.URL+"/hooks/slack/slack_secret_456", "application/json", strings.NewReader(`{}`))
	if err != nil {
		t.Fatalf("slack empty post: %v", err)
	}
	emptyBody, _ := io.ReadAll(respEmpty.Body)
	respEmpty.Body.Close()
	if respEmpty.StatusCode != http.StatusBadRequest || string(emptyBody) != "no_text" {
		t.Fatalf("slack empty response = (%d, %q), want (400, \"no_text\")", respEmpty.StatusCode, string(emptyBody))
	}

	msgs := srv.Messages()
	if len(msgs) != 1 {
		t.Fatalf("stored slack messages = %d, want 1", len(msgs))
	}
	if msgs[0].Title != "Grafana Alert" || len(msgs[0].Metadata.FallbackNotices) != 1 {
		t.Errorf("slack message translation unexpected: %+v", msgs[0])
	}

	// Verify cursor catch-up endpoint
	respList, err := ts.Client().Get(ts.URL + "/api/v1/messages?after_cursor=0")
	if err != nil {
		t.Fatalf("list messages: %v", err)
	}
	defer respList.Body.Close()
	var listOut struct {
		Messages   []model.Message `json:"messages"`
		NextCursor int64           `json:"next_cursor"`
	}
	if err := json.NewDecoder(respList.Body).Decode(&listOut); err != nil {
		t.Fatalf("decode list: %v", err)
	}
	if len(listOut.Messages) != 1 || listOut.NextCursor != 1 {
		t.Fatalf("cursor catch-up = (%d msgs, next=%d), want (1, 1)", len(listOut.Messages), listOut.NextCursor)
	}
}
