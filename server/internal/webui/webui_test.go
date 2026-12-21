package webui

import (
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"testing/fstest"
)

func fixture() http.Handler {
	return Handler(fstest.MapFS{
		"index.html":      {Data: []byte("<!doctype html><div id=root></div>")},
		"assets/app-1.js": {Data: []byte("console.log(1)")},
		"favicon.svg":     {Data: []byte("<svg/>")},
	})
}

func get(h http.Handler, p string) *httptest.ResponseRecorder {
	rec := httptest.NewRecorder()
	h.ServeHTTP(rec, httptest.NewRequest("GET", p, nil))
	return rec
}

func TestServesShellAndFallsBackForClientRoutes(t *testing.T) {
	h := fixture()
	for _, p := range []string{"/", "/integrations/int_1", "/devices"} {
		rec := get(h, p)
		if rec.Code != 200 || !strings.Contains(rec.Body.String(), `id=root`) {
			t.Errorf("%s: status %d body %q, want the app shell", p, rec.Code, rec.Body.String())
		}
	}
}

func TestReservedPrefixesStayNotFound(t *testing.T) {
	h := fixture()
	for _, p := range []string{"/api/v1/nope", "/hooks/slack/x", "/healthz/x"} {
		if rec := get(h, p); rec.Code != 404 || strings.Contains(rec.Body.String(), "root") {
			t.Errorf("%s: status %d, want 404 without the app shell", p, rec.Code)
		}
	}
}

func TestHashedAssetsAreCachedAndMissingOnesAre404(t *testing.T) {
	h := fixture()
	rec := get(h, "/assets/app-1.js")
	if rec.Code != 200 || !strings.Contains(rec.Header().Get("Cache-Control"), "immutable") {
		t.Errorf("asset: status %d cache %q", rec.Code, rec.Header().Get("Cache-Control"))
	}
	if rec := get(h, "/assets/missing.js"); rec.Code != 404 {
		t.Errorf("missing asset: status %d, want 404 not the shell", rec.Code)
	}
}

func TestShellCarriesContentSecurityPolicy(t *testing.T) {
	rec := get(fixture(), "/")
	csp := rec.Header().Get("Content-Security-Policy")
	if !strings.Contains(csp, "script-src 'self'") || !strings.Contains(csp, "frame-ancestors 'none'") {
		t.Errorf("CSP = %q", csp)
	}
}

func TestMissingBuildExplainsItself(t *testing.T) {
	rec := get(Handler(fstest.MapFS{}), "/")
	if rec.Code != 404 || !strings.Contains(rec.Body.String(), "make build") {
		t.Errorf("status %d body %q", rec.Code, rec.Body.String())
	}
}
