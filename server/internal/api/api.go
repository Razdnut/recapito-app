// Package api serves Recapito's private HTTP API: source ingest, the device
// API, the admin API, the event stream and the health endpoint.
package api

import (
	"context"
	"encoding/json"
	"errors"
	"io"
	"log/slog"
	"net/http"
	"net/netip"
	"strconv"
	"strings"
	"sync"
	"sync/atomic"
	"time"

	"recapito/server/internal/hub"
	"recapito/server/internal/limit"
	"recapito/server/internal/secret"
	"recapito/server/internal/store"
)

// Config holds the API's tunable limits and behavior.
type Config struct {
	PublicURL           string         // base URL shown to admins and phones; derived from the request when empty
	SecureCookies       bool           // sets Secure on the session cookie; only turn off for plain-HTTP local use
	TrustedProxies      []netip.Prefix // TCP peers whose X-Forwarded-For and X-Forwarded-Proto are believed; see clientIP
	TrustForwardedFor   bool           // older switch, used only without TrustedProxies: the last X-Forwarded-For entry, from any peer
	MaxBodyBytes        int64          // largest accepted source request body
	SourceRatePerMin    int            // per-integration publish rate
	SourceBurst         int
	IPRatePerMin        int // per-client-address rate across the whole API
	IPBurst             int
	AuthFailPerMin      int // per-address rate of failed credential checks
	AuthFailBurst       int
	LoginPerMin         int // per-address rate of login attempts, counted before the password is verified
	LoginBurst          int
	MaxVerifications    int // password verifications running at once, all clients
	ReaderRatePerMin    int // per-credential rate for authenticated device and admin requests
	ReaderBurst         int
	MaxStreams          int // concurrent event streams, all clients
	MaxStreamsPerClient int
	HeartbeatInterval   time.Duration
	SessionTTL          time.Duration
	PairingTTL          time.Duration
	SecurityAlerts      bool         // sends phones a message on a sign-in, a new phone and repeated failed attempts
	Version             string       // the running release, shown to signed-in admins
	Web                 http.Handler // serves the admin web application for every other GET; nil serves none
	Logger              *slog.Logger
	Now                 func() time.Time
}

// DefaultConfig returns production defaults.
func DefaultConfig() Config {
	return Config{
		SecureCookies:       true,
		MaxBodyBytes:        64 << 10,
		SourceRatePerMin:    120,
		SourceBurst:         30,
		IPRatePerMin:        600,
		IPBurst:             120,
		AuthFailPerMin:      20,
		AuthFailBurst:       10,
		LoginPerMin:         20,
		LoginBurst:          10,
		MaxVerifications:    4,
		ReaderRatePerMin:    300,
		ReaderBurst:         60,
		MaxStreams:          200,
		MaxStreamsPerClient: 3,
		HeartbeatInterval:   25 * time.Second,
		SessionTTL:          24 * time.Hour,
		PairingTTL:          10 * time.Minute,
		SecurityAlerts:      true,
	}
}

// adminBodyLimit bounds admin and device request bodies, which are small JSON objects.
const adminBodyLimit = 16 << 10

// Server is the HTTP API.
type Server struct {
	cfg       Config
	st        *store.Store
	hub       *hub.Hub
	log       *slog.Logger
	now       func() time.Time
	sourceRL  *limit.Keyed
	ipRL      *limit.Keyed
	authFail  *limit.Keyed
	loginRL   *limit.Keyed
	readerRL  *limit.Keyed
	verifying *limit.Gate
	pubMu     sync.Mutex
	streams   *limit.Gate
	dummyHash string
	failures  failureWindow

	fileMemory atomic.Int64 // see maxFileMemory
}

// New builds the API on top of st.
func New(st *store.Store, h *hub.Hub, cfg Config) (*Server, error) {
	if cfg.Logger == nil {
		cfg.Logger = slog.New(slog.DiscardHandler)
	}
	if cfg.Now == nil {
		cfg.Now = func() time.Time { return time.Now().UTC() }
	}
	// Verifying against a dummy hash when the username is unknown keeps login
	// timing the same for existing and unknown accounts.
	dummy, err := secret.HashPassword("dummy-password-for-timing")
	if err != nil {
		return nil, err
	}
	return &Server{
		cfg: cfg, st: st, hub: h, log: cfg.Logger, now: cfg.Now,
		sourceRL:  limit.NewKeyed(cfg.SourceRatePerMin, cfg.SourceBurst, cfg.Now),
		ipRL:      limit.NewKeyed(cfg.IPRatePerMin, cfg.IPBurst, cfg.Now),
		authFail:  limit.NewKeyed(cfg.AuthFailPerMin, cfg.AuthFailBurst, cfg.Now),
		loginRL:   limit.NewKeyed(cfg.LoginPerMin, cfg.LoginBurst, cfg.Now),
		readerRL:  limit.NewKeyed(cfg.ReaderRatePerMin, cfg.ReaderBurst, cfg.Now),
		verifying: limit.NewGate(cfg.MaxVerifications, cfg.MaxVerifications),
		streams:   limit.NewGate(cfg.MaxStreams, cfg.MaxStreamsPerClient),
		dummyHash: dummy,
	}, nil
}

// Handler returns the full HTTP handler with logging, limits and security headers.
func (s *Server) Handler() http.Handler {
	mux := http.NewServeMux()
	mux.HandleFunc("GET /healthz", s.handleHealth)

	mux.HandleFunc("POST /api/v1/ingest", s.handleIngest)
	mux.HandleFunc("POST /hooks/discord/{secret}", s.handleDiscord)
	mux.HandleFunc("POST /hooks/slack/{secret}", s.handleSlack)
	mux.HandleFunc("POST /hooks/webhook/{secret}", s.handleWebhook)
	// Apprise clients take the key in the address or in a header.
	mux.HandleFunc("POST /notify", s.handleApprise)
	mux.HandleFunc("POST /notify/{$}", s.handleApprise)
	mux.HandleFunc("POST /notify/{secret}", s.handleApprise)
	mux.HandleFunc("POST /notify/{secret}/{$}", s.handleApprise)
	// The Bot API puts the token in the first segment, after "bot". Every more
	// specific pattern wins over these two.
	mux.HandleFunc("POST /{bot}/{method}", s.handleTelegram)
	mux.HandleFunc("GET /{bot}/{method}", s.handleTelegram)

	// Receivers. Literal paths above and below win over the {topic} wildcard,
	// which is why store.ValidNtfyTopic keeps those names out of topics.
	mux.HandleFunc("POST /message", s.handleGotifyMessage)
	mux.HandleFunc("POST /{$}", s.handleNtfyPublishJSON)
	mux.HandleFunc("PUT /{$}", s.handleNtfyPublishJSON)
	mux.HandleFunc("POST /{topic}", s.handleNtfyPublish)
	mux.HandleFunc("PUT /{topic}", s.handleNtfyPublish)
	mux.HandleFunc("GET /{topic}/json", s.handleNtfySubscribe)

	mux.HandleFunc("POST /api/v1/devices/pair", s.handlePair)
	mux.HandleFunc("GET /api/v1/device/me", s.handleDeviceMe)
	mux.HandleFunc("DELETE /api/v1/device/me", s.handleDeviceSelfRevoke)
	mux.HandleFunc("POST /api/v1/device/integrations", s.handleDeviceCreateIntegration)
	mux.HandleFunc("DELETE /api/v1/device/integrations", s.handleDeviceDeleteIntegration)
	mux.HandleFunc("GET /api/v1/messages", s.handleListMessages)
	mux.HandleFunc("GET /api/v1/attachments/{id}", s.handleAttachment)
	mux.HandleFunc("GET /api/v1/events/stream", s.handleStream)

	mux.HandleFunc("POST /api/v1/admin/login", s.handleLogin)
	mux.HandleFunc("POST /api/v1/admin/logout", s.handleLogout)
	mux.HandleFunc("GET /api/v1/admin/session", s.handleSession)
	mux.HandleFunc("GET /api/v1/admin/integrations", s.handleListIntegrations)
	mux.HandleFunc("POST /api/v1/admin/integrations", s.handleCreateIntegration)
	mux.HandleFunc("GET /api/v1/admin/integrations/{id}", s.handleGetIntegration)
	mux.HandleFunc("PATCH /api/v1/admin/integrations/{id}", s.handleUpdateIntegration)
	mux.HandleFunc("POST /api/v1/admin/integrations/{id}/rotate", s.handleRotateIntegration)
	mux.HandleFunc("DELETE /api/v1/admin/integrations/{id}", s.handleDeleteIntegration)
	mux.HandleFunc("PUT /api/v1/admin/integrations/{id}/mapping", s.handleSetMapping)
	mux.HandleFunc("GET /api/v1/admin/integrations/{id}/sample", s.handleWebhookSample)
	mux.HandleFunc("POST /api/v1/admin/integrations/{id}/test", s.handleTestIntegration)
	mux.HandleFunc("GET /api/v1/admin/devices", s.handleListDevices)
	mux.HandleFunc("POST /api/v1/admin/devices/pairing-token", s.handlePairingToken)
	mux.HandleFunc("PATCH /api/v1/admin/devices/{id}", s.handleUpdateDevice)
	mux.HandleFunc("DELETE /api/v1/admin/devices/{id}", s.handleRevokeDevice)
	mux.HandleFunc("DELETE /api/v1/admin/messages/{id}", s.handleDeleteMessage)
	mux.HandleFunc("DELETE /api/v1/admin/messages", s.handleClearMessages)
	mux.HandleFunc("GET /api/v1/admin/settings", s.handleGetSettings)
	mux.HandleFunc("PATCH /api/v1/admin/settings", s.handleUpdateSettings)

	if s.cfg.Web != nil {
		mux.Handle("GET /", s.cfg.Web)
	}

	return s.middleware(mux)
}

type statusWriter struct {
	http.ResponseWriter
	status int
}

func (w *statusWriter) WriteHeader(code int) {
	if w.status == 0 {
		w.status = code
	}
	w.ResponseWriter.WriteHeader(code)
}

func (w *statusWriter) Write(b []byte) (int, error) {
	if w.status == 0 {
		w.status = http.StatusOK
	}
	return w.ResponseWriter.Write(b)
}

// Unwrap lets http.ResponseController reach the underlying writer for flushing and deadlines.
func (w *statusWriter) Unwrap() http.ResponseWriter { return w.ResponseWriter }

// middleware applies headers, the per-address rate limit, panic recovery and
// request logging. The log line carries the matched route pattern, never the
// URL: URLs can hold secret path segments or query tokens, and bodies are never read here.
func (s *Server) middleware(next http.Handler) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		start := s.now()
		sw := &statusWriter{ResponseWriter: w}
		h := sw.Header()
		h.Set("X-Content-Type-Options", "nosniff")
		h.Set("Referrer-Policy", "no-referrer")
		h.Set("Cache-Control", "no-store")
		defer func() {
			if rec := recover(); rec != nil {
				s.log.Error("handler panic", "route", r.Pattern)
				if sw.status == 0 {
					writeError(sw, http.StatusInternalServerError, "internal", "Internal error.")
				}
			}
			route := r.Pattern
			if route == "" {
				route = "unmatched"
			}
			s.log.Info("request", "route", route, "status", sw.status, "duration_ms", s.now().Sub(start).Milliseconds())
		}()
		if r.URL.Path != "/healthz" {
			if ok, wait := s.ipRL.Allow(s.clientKey(r)); !ok {
				tooMany(sw, wait)
				return
			}
		}
		next.ServeHTTP(sw, r)
	})
}

func writeJSON(w http.ResponseWriter, status int, v any) {
	w.Header().Set("Content-Type", "application/json; charset=utf-8")
	w.WriteHeader(status)
	json.NewEncoder(w).Encode(v)
}

func writeError(w http.ResponseWriter, status int, code, msg string) {
	writeJSON(w, status, map[string]any{"error": map[string]string{"code": code, "message": msg}})
}

func tooMany(w http.ResponseWriter, wait time.Duration) {
	secs := int((wait + time.Second - 1) / time.Second)
	w.Header().Set("Retry-After", strconv.Itoa(secs))
	writeError(w, http.StatusTooManyRequests, "rate_limited", "Too many requests. Try again later.")
}

// readJSON reads the whole request body under the size limit and decodes it as
// exactly one JSON document, writing the error itself on failure. Reading to the
// end is what makes the limit cover chunked bodies and trailing data.
func readJSON(w http.ResponseWriter, r *http.Request, limit int64, v any) bool {
	if r.ContentLength > limit {
		writeError(w, http.StatusRequestEntityTooLarge, "payload_too_large", "Request body is too large.")
		return false
	}
	body, err := io.ReadAll(http.MaxBytesReader(w, r.Body, limit))
	if err != nil {
		var mbe *http.MaxBytesError
		if errors.As(err, &mbe) {
			writeError(w, http.StatusRequestEntityTooLarge, "payload_too_large", "Request body is too large.")
		} else {
			writeError(w, http.StatusBadRequest, "invalid_json", "Request body could not be read.")
		}
		return false
	}
	if err := json.Unmarshal(body, v); err != nil {
		writeError(w, http.StatusBadRequest, "invalid_json", "Request body must be one valid JSON document.")
		return false
	}
	return true
}

func (s *Server) handleHealth(w http.ResponseWriter, r *http.Request) {
	// The deadline stays inside the container healthcheck's 3 s, so a lock held
	// elsewhere is answered as degraded instead of a timeout.
	ctx, cancel := context.WithTimeout(r.Context(), 2*time.Second)
	defer cancel()
	// Storing the largest accepted body can take its size twice, in the
	// write-ahead log and then in the database file, plus table and index pages.
	if err := s.st.CheckWritable(ctx, 2*s.cfg.MaxBodyBytes+64<<10); err != nil {
		writeJSON(w, http.StatusServiceUnavailable, map[string]string{"status": "degraded"})
		return
	}
	writeJSON(w, http.StatusOK, map[string]string{"status": "ok"})
}

// bearer returns the token of an "Authorization: Bearer" header.
func bearer(r *http.Request) string {
	h := r.Header.Get("Authorization")
	if len(h) > 7 && strings.EqualFold(h[:7], "bearer ") {
		return strings.TrimSpace(h[7:])
	}
	return ""
}

// denyAuth answers a failed credential check. Repeated failures from one
// address turn into 429 so credentials cannot be guessed at speed. presented
// says whether the request carried a credential, see checkFailed.
func (s *Server) denyAuth(w http.ResponseWriter, r *http.Request, presented bool) {
	if ok, wait := s.checkFailed(r, presented); !ok {
		tooMany(w, wait)
		return
	}
	w.Header().Set("WWW-Authenticate", `Bearer realm="recapito"`)
	writeError(w, http.StatusUnauthorized, "unauthorized", "Authentication is required or the credential is not valid.")
}

// budget charges one request to a credential's own rate budget. Source publish
// and reader requests use separate limiters, so one cannot exhaust the other.
func (s *Server) budget(w http.ResponseWriter, rl *limit.Keyed, key string) bool {
	if ok, wait := rl.Allow(key); !ok {
		tooMany(w, wait)
		return false
	}
	return true
}
