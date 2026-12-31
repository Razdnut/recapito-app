package api_test

import (
	"context"
	"fmt"
	"net/netip"
	"runtime"
	"strings"
	"testing"
	"time"

	"recapito/server/internal/api"
	"recapito/server/internal/model"
	"recapito/server/internal/store"
)

func nested(depth int) string { return strings.Repeat("[", depth) + "1" + strings.Repeat("]", depth) }

// Intent: a small, deeply nested body cannot make the server build gigabytes of
// text. The alert still arrives, as text, where the format allows it.
func TestNestedBodyCostsLittleMemory(t *testing.T) {
	e := newEnv(t, nil)
	a := e.login()
	for _, tc := range []struct {
		protocol, path, body string
		want                 int
	}{
		{"webhook", "/hooks/webhook/%s", `{"message":` + nested(9000) + `}`, 200},
		{"apprise", "/notify/%s", `{"body":` + nested(9000) + `}`, 200},
		{"telegram", "/bot%s/sendMessage", `{"text":` + nested(9000) + `}`, 400},
		{"slack", "/hooks/slack/%s", `{"blocks":[{"type":"section","text":` + strings.Repeat(`{"text":`, 6000) + `"x"` + strings.Repeat("}", 6000) + `}]}`, 400},
	} {
		_, cred := e.createIntegration(a, tc.protocol, tc.protocol)
		var before, after runtime.MemStats
		runtime.ReadMemStats(&before)
		r := e.do(req{method: "POST", path: fmt.Sprintf(tc.path, cred), raw: strings.NewReader(tc.body), header: map[string]string{"Content-Type": "application/json"}})
		runtime.ReadMemStats(&after)
		wantStatus(t, tc.protocol, r, tc.want)
		if used := (after.TotalAlloc - before.TotalAlloc) >> 20; used > 20 {
			t.Errorf("%s: %d bytes of request allocated %d MiB", tc.protocol, len(tc.body), used)
		}
	}
	// Ordinary nesting, and brackets inside text, are untouched.
	_, cred := e.createIntegration(a, "ok", "webhook")
	r := e.do(req{method: "POST", path: "/hooks/webhook/" + cred, raw: strings.NewReader(`{"title":"` + strings.Repeat("[", 100) + `\"{","message":` + nested(20) + `}`)})
	wantStatus(t, "20 levels", r, 200)
	p, _ := e.st.List(context.Background(), store.MessageFilter{BeforeCursor: 1 << 40, Limit: 1})
	if m := p.Messages[0]; m.Title != strings.Repeat("[", 100)+`"{` || !strings.HasPrefix(m.Text, "[\n  [") {
		t.Errorf("message = %q %.20q", m.Title, m.Text)
	}
}

// Intent: one IPv6 connection has one budget, however many addresses of its /64 it uses.
func TestIPv6ClientIsCountedByNetwork(t *testing.T) {
	e := newEnv(t, func(c *api.Config) {
		c.LoginPerMin, c.LoginBurst = 1, 3
		c.TrustedProxies = []netip.Prefix{netip.MustParsePrefix("127.0.0.0/8")}
	})
	from := func(ip string) resp { return e.loginFrom(map[string]string{"X-Forwarded-For": ip}) }
	for i := 1; i <= 3; i++ {
		wantStatus(t, "attempt", from(fmt.Sprintf("2001:db8:0:1::%x", i)), 401)
	}
	wantStatus(t, "another address of the same /64", from("2001:db8:0:1:ffff::9"), 429)
	wantStatus(t, "another /64", from("2001:db8:0:2::1"), 401)
	for i := 1; i <= 3; i++ {
		wantStatus(t, "IPv4 written as IPv6", from("::ffff:192.0.2.1"), 401)
	}
	wantStatus(t, "the next IPv4 address", from("::ffff:192.0.2.2"), 401)
}

// Intent: the notes Recapito adds cannot make a small request large in storage.
func TestNoticesAreCapped(t *testing.T) {
	e := newEnv(t, nil)
	a := e.login()
	_, cred := e.createIntegration(a, "Flood", "slack")
	body := `{"text":"x","blocks":[` + strings.Repeat("{},", 49) + `{"type":"` + strings.Repeat("z", 5000) + `"}],"attachments":[{"blocks":[` + strings.Repeat("{},", 9999) + `{}]}]}`
	wantStatus(t, "slack", e.do(req{method: "POST", path: "/hooks/slack/" + cred, raw: strings.NewReader(body)}), 200)
	p, _ := e.st.List(context.Background(), store.MessageFilter{})
	n := p.Messages[0].Metadata.FallbackNotices
	if len(n) != 21 || n[20] != "and 10030 more notices" {
		t.Errorf("%d notices, last %q", len(n), n[len(n)-1])
	}
}

func (e *env) alerts() []model.Message {
	e.t.Helper()
	p, err := e.st.List(context.Background(), store.MessageFilter{Protocol: "recapito"})
	if err != nil {
		e.t.Fatal(err)
	}
	return p.Messages
}

// Intent: a sign-in and a new phone reach the phones and the log, with the client's address.
func TestSecurityAlertsForSignInAndPairing(t *testing.T) {
	e := newEnv(t, func(c *api.Config) { c.SecurityAlerts = true })
	a := e.login()
	e.pairDevice(a, "Pixel")
	got := e.alerts()
	if len(got) != 2 || got[0].Title != "Admin sign-in" || got[1].Title != "New phone paired" || !strings.Contains(got[1].Text, `"Pixel" was paired from 127.0.0.1`) {
		t.Fatalf("alerts = %+v", got)
	}
	for _, want := range []string{`msg=security event=login ip=127.0.0.1 route="POST /api/v1/admin/login"`, "msg=security event=device_paired ip=127.0.0.1"} {
		if !strings.Contains(e.logs.String(), want) {
			t.Errorf("log lacks %q", want)
		}
	}
}

// Intent: repeated failed attempts raise one alert, not one each; requests
// without a credential are neither logged as attempts nor counted.
func TestRepeatedFailuresRaiseOneAlert(t *testing.T) {
	e := newEnv(t, func(c *api.Config) { c.SecurityAlerts = true })
	for i := 0; i < 40; i++ {
		e.do(req{method: "GET", path: "/api/v1/admin/session"})
		e.do(req{method: "POST", path: "/wp-login"})
	}
	if strings.Contains(e.logs.String(), "msg=security") || len(e.alerts()) != 0 {
		t.Fatal("requests without a credential counted as attempts")
	}
	attempt := func(n int) {
		for i := 0; i < n; i++ {
			e.do(req{method: "POST", path: "/hooks/slack/rcp_src_wrong", raw: strings.NewReader("{}")})
		}
	}
	attempt(19)
	if n := len(e.alerts()); n != 0 {
		t.Fatalf("%d alerts after 19 attempts", n)
	}
	e.clk.Advance(11 * time.Minute)
	attempt(19)
	if n := len(e.alerts()); n != 0 {
		t.Fatalf("%d alerts for 38 attempts spread over two windows", n)
	}
	e.loginFrom(nil)
	attempt(50)
	if got := e.alerts(); len(got) != 1 || got[0].Priority.Mapped != model.PriorityHigh || !strings.Contains(got[0].Text, "127.0.0.1") {
		t.Fatalf("alerts = %+v", got)
	}
	e.clk.Advance(7 * time.Hour)
	attempt(20)
	if n := len(e.alerts()); n != 2 {
		t.Errorf("%d alerts, want a second one after the pause", n)
	}
	logs := e.logs.String()
	if !strings.Contains(logs, `event=credential_rejected ip=127.0.0.1 route="POST /hooks/slack/{secret}"`) || !strings.Contains(logs, "event=login_failed") || strings.Contains(logs, "rcp_src_wrong") {
		t.Error("security log lines are missing or hold the credential")
	}
}

// Intent: a flood from one source leaves the others' messages, and a phone
// that was away is told that some are gone.
func TestStreamReportsMessagesRemovedForSpace(t *testing.T) {
	e := newEnv(t, nil)
	ctx := context.Background()
	a := e.login()
	_, quiet := e.createIntegration(a, "Backup", "webhook")
	_, loud := e.createIntegration(a, "Loud", "webhook")
	e.ingest(quiet, "keep me", "x")
	limit := int64(1 << 20)
	if _, err := e.st.UpdateSettings(ctx, nil, &limit, nil); err != nil {
		t.Fatal(err)
	}
	for i := 0; i < 60; i++ {
		wantStatus(t, "flood", e.ingest(loud, "", strings.Repeat("y", 30<<10)), 201)
	}
	p, _ := e.st.List(ctx, store.MessageFilter{AfterCursor: 1})
	if !p.GapDetected || p.OldestAvailable != 1 {
		t.Errorf("gap %v, oldest %d", p.GapDetected, p.OldestAvailable)
	}
	r := a.req("GET", "/api/v1/events/stream?after_cursor=1", nil)
	s, done, _ := e.openStream(r)
	defer done()
	if _, data, err := s.within(5 * time.Second); err != nil || !strings.Contains(data, `"gap_detected":true`) {
		t.Errorf("ready frame %q, %v", data, err)
	}
}
