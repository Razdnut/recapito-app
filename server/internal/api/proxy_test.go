package api_test

import (
	"fmt"
	"net/netip"
	"strings"
	"testing"

	"recapito/server/internal/api"
)

var wrongLogin = map[string]string{"username": "admin", "password": "wrong wrong wrong"}

func (e *env) loginFrom(header map[string]string) resp {
	e.t.Helper()
	return e.do(req{method: "POST", path: "/api/v1/admin/login", body: wrongLogin, header: header})
}

// Intent: running behind a reverse proxy, the per-address limits see each real
// client, not the proxy. The client is the rightmost X-Forwarded-For entry that
// is not a trusted proxy, read only when the TCP peer is a trusted proxy.
func TestClientAddressComesFromTrustedProxies(t *testing.T) {
	e := newEnv(t, func(c *api.Config) {
		c.LoginPerMin, c.LoginBurst = 1, 3
		// The test client connects from 127.0.0.1, which plays the proxy next to Recapito.
		c.TrustedProxies = []netip.Prefix{netip.MustParsePrefix("127.0.0.0/8"), netip.MustParsePrefix("10.0.0.0/8")}
	})
	// A proxy that appends keeps whatever the client sent on the left, so changing it must buy no new attempts.
	for i := 0; i < 3; i++ {
		xff := fmt.Sprintf("198.51.100.%d, 203.0.113.7", i)
		wantStatus(t, "client A, attempt "+xff, e.loginFrom(map[string]string{"X-Forwarded-For": xff}), 401)
	}
	// 10.0.0.5 is a second trusted proxy in the chain, so this is still client A.
	wantStatus(t, "client A through two proxies", e.loginFrom(map[string]string{"X-Forwarded-For": "203.0.113.7, 10.0.0.5"}), 429)
	wantStatus(t, "client B behind the same proxy", e.loginFrom(map[string]string{"X-Forwarded-For": "192.0.2.44"}), 401)
}

// Intent: a client that reaches Recapito's port directly cannot choose its own
// address with X-Forwarded-For, even with the older switch also turned on.
func TestForwardedForFromUntrustedPeerIsIgnored(t *testing.T) {
	e := newEnv(t, func(c *api.Config) {
		c.LoginPerMin, c.LoginBurst = 1, 3
		c.TrustedProxies = []netip.Prefix{netip.MustParsePrefix("10.0.0.0/8")}
		c.TrustForwardedFor = true
	})
	for i := 0; i < 3; i++ {
		wantStatus(t, "direct attempt", e.loginFrom(map[string]string{"X-Forwarded-For": fmt.Sprintf("203.0.113.%d", i)}), 401)
	}
	wantStatus(t, "direct attempt with a new forged address", e.loginFrom(map[string]string{"X-Forwarded-For": "203.0.113.99"}), 429)
}

// Intent: deployments that set RECAPITO_TRUST_FORWARDED_FOR=true before
// trusted proxies existed keep one budget per client: the last entry, from any peer.
func TestTrustForwardedForStillUsesTheLastEntry(t *testing.T) {
	e := newEnv(t, func(c *api.Config) {
		c.LoginPerMin, c.LoginBurst = 1, 3
		c.TrustForwardedFor = true
	})
	for i := 0; i < 3; i++ {
		wantStatus(t, "client A", e.loginFrom(map[string]string{"X-Forwarded-For": fmt.Sprintf("198.51.100.%d, 203.0.113.7", i)}), 401)
	}
	wantStatus(t, "client A again", e.loginFrom(map[string]string{"X-Forwarded-For": "203.0.113.7"}), 429)
	wantStatus(t, "client B", e.loginFrom(map[string]string{"X-Forwarded-For": "192.0.2.44"}), 401)
}

// Intent: without RECAPITO_PUBLIC_URL, the URLs shown to admins use https when
// a trusted proxy says it terminated TLS, and a direct client cannot claim it.
func TestForwardedProtoOnlyFromTrustedProxy(t *testing.T) {
	for _, tc := range []struct {
		name, trusted, wantScheme string
	}{
		{"trusted proxy", "127.0.0.0/8", "https://"},
		{"untrusted peer", "10.0.0.0/8", "http://"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			e := newEnv(t, func(c *api.Config) { c.TrustedProxies = []netip.Prefix{netip.MustParsePrefix(tc.trusted)} })
			a := e.login()
			r := a.req("POST", "/api/v1/admin/integrations", map[string]string{"name": "Kuma", "protocol": "slack"})
			r.header = map[string]string{"X-Forwarded-Proto": "https"}
			res := e.do(r)
			wantStatus(t, "create integration", res, 201)
			m := res.json(t)
			for _, field := range []string{"ingest_url", "webhook_url"} {
				if got, _ := m[field].(string); !strings.HasPrefix(got, tc.wantScheme) {
					t.Errorf("%s = %q, want scheme %s", field, got, tc.wantScheme)
				}
			}
		})
	}
}
