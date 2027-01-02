package api

import (
	"errors"
	"fmt"
	"net/http"
	"net/url"
	"strings"
	"time"

	"recapito/server/internal/hub"
	"recapito/server/internal/model"
	"recapito/server/internal/secret"
	"recapito/server/internal/store"
)

const sessionCookie = "recapito_session"

// adminAuth resolves the admin session cookie. Requests that can change state
// must also carry the session's CSRF token in X-CSRF-Token; a cookie alone
// never authorizes a mutation. It writes the failure response itself.
func (s *Server) adminAuth(w http.ResponseWriter, r *http.Request, mutating bool) (store.Session, bool) {
	c, err := r.Cookie(sessionCookie)
	if err != nil || !secret.HasPrefix(c.Value, secret.PrefixSession) {
		s.denyAuth(w, r, err == nil)
		return store.Session{}, false
	}
	sess, err := s.st.SessionByToken(r.Context(), c.Value)
	if err != nil {
		if errors.Is(err, store.ErrNotFound) {
			// Usually a session that ended while its tab was open, so it is no failed attempt.
			s.denyAuth(w, r, false)
		} else {
			s.internalError(w, "session lookup", err)
		}
		return store.Session{}, false
	}
	if !s.budget(w, s.readerRL, "ses:"+secret.HashToken(c.Value)) {
		return store.Session{}, false
	}
	if mutating && !secret.Equal(r.Header.Get("X-CSRF-Token"), sess.CSRFToken) {
		writeError(w, http.StatusForbidden, "csrf", "A valid X-CSRF-Token header is required.")
		return store.Session{}, false
	}
	return sess, true
}

func (s *Server) setSessionCookie(w http.ResponseWriter, value string, ttl time.Duration) {
	http.SetCookie(w, &http.Cookie{
		Name: sessionCookie, Value: value, Path: "/", HttpOnly: true, Secure: s.cfg.SecureCookies,
		SameSite: http.SameSiteLaxMode, MaxAge: int(ttl / time.Second),
	})
}

func (s *Server) handleLogin(w http.ResponseWriter, r *http.Request) {
	// Admit the attempt before any password work: every attempt, right or wrong,
	// spends the address's login budget, and only a few verifications run at once,
	// so login cannot be used to exhaust CPU or memory (argon2 is deliberately heavy).
	if ok, wait := s.loginRL.Allow(s.clientKey(r)); !ok {
		s.securityFailure(r, eventLoginThrottled)
		tooMany(w, wait)
		return
	}
	var in struct {
		Username string `json:"username"`
		Password string `json:"password"`
	}
	if !readJSON(w, r, adminBodyLimit, &in) {
		return
	}
	admin, err := s.st.AdminByUsername(r.Context(), in.Username)
	hash := s.dummyHash
	if err == nil {
		hash = admin.PasswordHash
	} else if !errors.Is(err, store.ErrNotFound) {
		s.internalError(w, "login lookup", err)
		return
	}
	// The slot is held only for the hashing itself, never while a client is still
	// sending its body.
	release, ok := s.verifying.Acquire("verify")
	if !ok {
		tooMany(w, time.Second)
		return
	}
	match := func() bool {
		defer release()
		m, _ := secret.VerifyPassword(in.Password, hash)
		return m
	}()
	if err != nil || !match {
		s.securityFailure(r, eventLoginFailed)
		writeError(w, http.StatusUnauthorized, "invalid_credentials", "Username or password is not correct.")
		return
	}
	tok, sess, err := s.st.CreateSession(r.Context(), admin.ID, admin.PasswordHash, s.cfg.SessionTTL)
	if errors.Is(err, store.ErrNotFound) {
		// The password changed while this login was being verified.
		writeError(w, http.StatusUnauthorized, "invalid_credentials", "Username or password is not correct.")
		return
	}
	if err != nil {
		s.internalError(w, "create session", err)
		return
	}
	s.securityEvent(r, eventLogin)
	s.securityAlert(r.Context(), model.PriorityDefault, "Admin sign-in", "Someone signed in to the admin web app from "+s.shownIP(r)+". If it was not you, change the admin password: that ends every session.")
	s.setSessionCookie(w, tok, s.cfg.SessionTTL)
	s.writeSession(w, admin.Username, sess.CSRFToken, sess.ExpiresAt)
}

func (s *Server) handleLogout(w http.ResponseWriter, r *http.Request) {
	if _, ok := s.adminAuth(w, r, true); !ok {
		return
	}
	c, _ := r.Cookie(sessionCookie)
	if err := s.st.DeleteSession(r.Context(), c.Value); err != nil {
		s.internalError(w, "logout", err)
		return
	}
	s.setSessionCookie(w, "", -time.Second)
	w.WriteHeader(http.StatusNoContent)
}

func (s *Server) handleSession(w http.ResponseWriter, r *http.Request) {
	sess, ok := s.adminAuth(w, r, false)
	if !ok {
		return
	}
	s.writeSession(w, sess.Username, sess.CSRFToken, sess.ExpiresAt)
}

// writeSession answers a login and a session check alike. The version is given
// only here, behind a session, so a stranger cannot read which release runs.
func (s *Server) writeSession(w http.ResponseWriter, username, csrf string, expires time.Time) {
	writeJSON(w, http.StatusOK, map[string]any{
		"admin": map[string]string{"username": username}, "csrf_token": csrf, "expires_at": expires, "server_version": s.cfg.Version,
	})
}

func (s *Server) baseURL(r *http.Request) string {
	if s.cfg.PublicURL != "" {
		return strings.TrimRight(s.cfg.PublicURL, "/")
	}
	scheme := "http"
	if r.TLS != nil || s.forwardedHTTPS(r) {
		scheme = "https"
	}
	return scheme + "://" + r.Host
}

func (s *Server) handleListIntegrations(w http.ResponseWriter, r *http.Request) {
	if _, ok := s.adminAuth(w, r, false); !ok {
		return
	}
	list, err := s.st.Integrations(r.Context())
	if err != nil {
		s.internalError(w, "list integrations", err)
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{"integrations": list})
}

func (s *Server) handleGetIntegration(w http.ResponseWriter, r *http.Request) {
	if _, ok := s.adminAuth(w, r, false); !ok {
		return
	}
	i, err := s.st.Integration(r.Context(), r.PathValue("id"))
	if err != nil {
		s.storeError(w, "get integration", err)
		return
	}
	if !i.Enabled {
		s.hub.DisconnectDevice(ntfyIntegrationKey(i.ID))
	}
	writeJSON(w, http.StatusOK, map[string]any{"integration": i})
}

// credentialResponse is the only place a plaintext source credential leaves the server.
func (s *Server) credentialResponse(r *http.Request, i store.Integration, cred string, status int, w http.ResponseWriter) {
	ingest := s.baseURL(r) + "/api/v1/ingest"
	out := map[string]any{
		"integration": i,
		"credential":  cred,
		"ingest_url":  ingest,
		"example":     fmt.Sprintf("curl -H 'Authorization: Bearer %s' -H 'Content-Type: application/json' -d '{\"title\":\"Hello\",\"text\":\"It works\"}' %s", cred, ingest),
	}
	// A webhook integration is addressed by its secret path; the URL is as secret as the credential.
	if i.Protocol == "discord" || i.Protocol == "slack" || i.Protocol == "webhook" {
		hook := s.baseURL(r) + "/hooks/" + i.Protocol + "/" + cred
		out["webhook_url"] = hook
		body := `{"content":"Hello from curl"}`
		switch i.Protocol {
		case "slack":
			body = `{"text":"Hello from curl"}`
		case "webhook":
			body = `{"title":"Hello","message":"It works"}`
		}
		out["example"] = fmt.Sprintf("curl -H 'Content-Type: application/json' -d '%s' '%s'", body, hook)
	}
	if i.Protocol == "apprise" {
		base := s.baseURL(r)
		out["webhook_url"] = base + "/notify/" + cred
		// Apprise writes https as apprises:// and http as apprise://.
		scheme, rest, _ := strings.Cut(base, "://")
		if scheme == "https" {
			scheme = "apprises"
		} else {
			scheme = "apprise"
		}
		out["example"] = fmt.Sprintf("apprise -t 'Hello' -b 'It works' '%s://%s/%s'", scheme, rest, cred)
	}
	if i.Protocol == "telegram" {
		send := s.baseURL(r) + "/bot" + cred + "/sendMessage"
		out["webhook_url"] = send
		out["example"] = fmt.Sprintf("curl -H 'Content-Type: application/json' -d '{\"chat_id\":1,\"text\":\"It works\"}' '%s'", send)
	}
	writeJSON(w, status, out)
}

func (s *Server) handleCreateIntegration(w http.ResponseWriter, r *http.Request) {
	if _, ok := s.adminAuth(w, r, true); !ok {
		return
	}
	s.createIntegration(w, r)
}

// createIntegration serves the admin and the phones the admin allows; the caller has checked which.
func (s *Server) createIntegration(w http.ResponseWriter, r *http.Request) {
	var in struct {
		Name     string `json:"name"`
		Protocol string `json:"protocol"`
		Topic    string `json:"topic"`
	}
	if !readJSON(w, r, adminBodyLimit, &in) {
		return
	}
	i, cred, err := s.st.CreateIntegration(r.Context(), in.Name, in.Protocol, in.Topic)
	if err != nil {
		s.storeError(w, "create integration", err)
		return
	}
	s.credentialResponse(r, i, cred, http.StatusCreated, w)
}

func (s *Server) handleUpdateIntegration(w http.ResponseWriter, r *http.Request) {
	if _, ok := s.adminAuth(w, r, true); !ok {
		return
	}
	var in struct {
		Name    *string `json:"name"`
		Enabled *bool   `json:"enabled"`
	}
	if !readJSON(w, r, adminBodyLimit, &in) {
		return
	}
	i, err := s.st.UpdateIntegration(r.Context(), r.PathValue("id"), in.Name, in.Enabled)
	if err != nil {
		s.storeError(w, "update integration", err)
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{"integration": i})
}

func (s *Server) handleRotateIntegration(w http.ResponseWriter, r *http.Request) {
	if _, ok := s.adminAuth(w, r, true); !ok {
		return
	}
	i, cred, err := s.st.RotateIntegration(r.Context(), r.PathValue("id"))
	if err != nil {
		s.storeError(w, "rotate integration", err)
		return
	}
	s.hub.DisconnectDevice(ntfyIntegrationKey(i.ID))
	s.credentialResponse(r, i, cred, http.StatusOK, w)
}

func (s *Server) handleDeleteIntegration(w http.ResponseWriter, r *http.Request) {
	if _, ok := s.adminAuth(w, r, true); !ok {
		return
	}
	s.deleteIntegration(w, r, r.PathValue("id"))
}

// deleteIntegration serves the admin and the phones the admin allows; the caller has checked which.
func (s *Server) deleteIntegration(w http.ResponseWriter, r *http.Request, id string) {
	s.pubMu.Lock()
	defer s.pubMu.Unlock()
	if err := s.st.DeleteIntegration(r.Context(), id); err != nil {
		s.storeError(w, "delete integration", err)
		return
	}
	s.hub.DisconnectDevice(ntfyIntegrationKey(id))
	s.hub.Publish(hub.Event{Kind: "integration_deleted", Payload: []byte(fmt.Sprintf(`{"type":"integration_deleted","integration_id":%q}`, id))})
	w.WriteHeader(http.StatusNoContent)
}

func (s *Server) handleTestIntegration(w http.ResponseWriter, r *http.Request) {
	if _, ok := s.adminAuth(w, r, true); !ok {
		return
	}
	i, err := s.st.Integration(r.Context(), r.PathValue("id"))
	if err != nil {
		s.storeError(w, "test integration", err)
		return
	}
	msg, err := s.publish(r.Context(), model.Message{
		Source:   model.SourceInfo{IntegrationID: i.ID, Protocol: model.Protocol(i.Protocol), Name: i.Name, Topic: i.Topic},
		Title:    "Test message",
		Text:     "This is a test notification from Recapito.",
		Priority: model.WebhookDefaultPriority(),
		Metadata: model.Metadata{Tags: []string{"test"}, Extras: map[string]string{"test": "true"}},
	}, "")
	if err != nil {
		s.internalError(w, "test publish", err)
		return
	}
	writeJSON(w, http.StatusCreated, map[string]any{"id": msg.ID, "cursor": msg.Cursor})
}

func (s *Server) handleListDevices(w http.ResponseWriter, r *http.Request) {
	if _, ok := s.adminAuth(w, r, false); !ok {
		return
	}
	devs, err := s.st.Devices(r.Context())
	if err != nil {
		s.internalError(w, "list devices", err)
		return
	}
	type row struct {
		store.Device
		Connected bool `json:"connected"`
	}
	out := make([]row, 0, len(devs))
	for _, d := range devs {
		out = append(out, row{Device: d, Connected: s.hub.Connected(d.ID)})
	}
	writeJSON(w, http.StatusOK, map[string]any{"devices": out})
}

func (s *Server) handlePairingToken(w http.ResponseWriter, r *http.Request) {
	if _, ok := s.adminAuth(w, r, true); !ok {
		return
	}
	tok, exp, err := s.st.CreatePairingToken(r.Context(), s.cfg.PairingTTL)
	if err != nil {
		s.internalError(w, "pairing token", err)
		return
	}
	server := s.baseURL(r)
	q := url.Values{"server": {server}, "token": {tok}}
	writeJSON(w, http.StatusCreated, map[string]any{
		"server_url": server, "pairing_token": tok, "expires_at": exp,
		"qr_payload": "recapito://pair?" + q.Encode(),
	})
}

func (s *Server) handleUpdateDevice(w http.ResponseWriter, r *http.Request) {
	if _, ok := s.adminAuth(w, r, true); !ok {
		return
	}
	var in struct {
		CanCreateIntegrations *bool `json:"can_create_integrations"`
	}
	if !readJSON(w, r, adminBodyLimit, &in) {
		return
	}
	if in.CanCreateIntegrations == nil {
		s.storeError(w, "update device", store.ErrInvalid)
		return
	}
	d, err := s.st.SetDeviceCanCreate(r.Context(), r.PathValue("id"), *in.CanCreateIntegrations)
	if err != nil {
		s.storeError(w, "update device", err)
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{"device": d})
}

func (s *Server) handleRevokeDevice(w http.ResponseWriter, r *http.Request) {
	if _, ok := s.adminAuth(w, r, true); !ok {
		return
	}
	id := r.PathValue("id")
	if err := s.st.RevokeDevice(r.Context(), id); err != nil {
		s.storeError(w, "revoke device", err)
		return
	}
	s.hub.DisconnectDevice(id)
	w.WriteHeader(http.StatusNoContent)
}

func (s *Server) handleDeleteMessage(w http.ResponseWriter, r *http.Request) {
	if _, ok := s.adminAuth(w, r, true); !ok {
		return
	}
	id := r.PathValue("id")
	s.pubMu.Lock()
	defer s.pubMu.Unlock()
	cur, err := s.st.DeleteMessage(r.Context(), id)
	if err != nil {
		s.storeError(w, "delete message", err)
		return
	}
	s.hub.Publish(hub.Event{Kind: "message_deleted", Payload: []byte(fmt.Sprintf(`{"type":"message_deleted","id":%q,"cursor":%d}`, id, cur))})
	w.WriteHeader(http.StatusNoContent)
}

func (s *Server) handleClearMessages(w http.ResponseWriter, r *http.Request) {
	if _, ok := s.adminAuth(w, r, true); !ok {
		return
	}
	s.pubMu.Lock()
	defer s.pubMu.Unlock()
	if err := s.st.ClearMessages(r.Context()); err != nil {
		s.internalError(w, "clear messages", err)
		return
	}
	s.hub.Publish(hub.Event{Kind: "messages_cleared", Payload: []byte(`{"type":"messages_cleared"}`)})
	w.WriteHeader(http.StatusNoContent)
}

func (s *Server) handleGetSettings(w http.ResponseWriter, r *http.Request) {
	if _, ok := s.adminAuth(w, r, false); !ok {
		return
	}
	set, err := s.st.Settings(r.Context())
	if err != nil {
		s.internalError(w, "settings", err)
		return
	}
	writeJSON(w, http.StatusOK, set)
}

func (s *Server) handleUpdateSettings(w http.ResponseWriter, r *http.Request) {
	if _, ok := s.adminAuth(w, r, true); !ok {
		return
	}
	var in struct {
		RetentionHours     *int   `json:"retention_hours"`
		MaxStorageBytes    *int64 `json:"max_storage_bytes"`
		MaxAttachmentBytes *int64 `json:"max_attachment_bytes"`
	}
	if !readJSON(w, r, adminBodyLimit, &in) {
		return
	}
	set, err := s.st.UpdateSettings(r.Context(), in.RetentionHours, in.MaxStorageBytes, in.MaxAttachmentBytes)
	if err != nil {
		s.storeError(w, "update settings", err)
		return
	}
	writeJSON(w, http.StatusOK, set)
}

// storeError maps expected store errors to responses and logs the rest.
func (s *Server) storeError(w http.ResponseWriter, op string, err error) {
	switch {
	case errors.Is(err, store.ErrNotFound):
		writeError(w, http.StatusNotFound, "not_found", "Not found.")
	case errors.Is(err, store.ErrInvalid):
		writeError(w, http.StatusBadRequest, "invalid_request", "The request has an invalid or missing field.")
	default:
		s.internalError(w, op, err)
	}
}
