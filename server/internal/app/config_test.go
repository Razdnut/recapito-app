package app_test

import (
	"net/netip"
	"slices"
	"strings"
	"testing"

	"recapito/server/internal/app"
)

func only(key, value string) func(string) string {
	return func(k string) string {
		if k == key {
			return value
		}
		return ""
	}
}

// Intent: RECAPITO_TRUSTED_PROXIES names the reverse proxies in front of
// Recapito as addresses, CIDR ranges or "private", separated by commas or spaces.
func TestTrustedProxiesConfig(t *testing.T) {
	cfg, err := app.LoadConfig(only("RECAPITO_TRUSTED_PROXIES", "192.0.2.10, 2001:db8::/32 private"))
	if err != nil {
		t.Fatal(err)
	}
	var want []netip.Prefix
	for _, p := range []string{
		"192.0.2.10/32", "2001:db8::/32",
		// "private": loopback and the RFC 1918 and RFC 4193 ranges.
		"127.0.0.0/8", "::1/128", "10.0.0.0/8", "172.16.0.0/12", "192.168.0.0/16", "fc00::/7",
	} {
		want = append(want, netip.MustParsePrefix(p))
	}
	if !slices.Equal(cfg.API.TrustedProxies, want) {
		t.Errorf("TrustedProxies = %v, want %v", cfg.API.TrustedProxies, want)
	}

	for _, bad := range []string{"10.0.0.0/33", "proxy.example.com", "192.0.2.10:8080"} {
		_, err := app.LoadConfig(only("RECAPITO_TRUSTED_PROXIES", bad))
		if err == nil || !strings.Contains(err.Error(), "RECAPITO_TRUSTED_PROXIES") {
			t.Errorf("%q: err = %v, want an error naming RECAPITO_TRUSTED_PROXIES", bad, err)
		}
	}
}
