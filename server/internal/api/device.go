package api

import (
	"errors"
	"fmt"
	"net/http"
	"strconv"
	"strings"

	"recapito/server/internal/model"
	"recapito/server/internal/secret"
	"recapito/server/internal/store"
)

// deviceAuth resolves a device credential; it writes the 401 itself on failure.
func (s *Server) deviceAuth(w http.ResponseWriter, r *http.Request) (store.Device, bool) {
	tok := bearer(r)
	if !secret.HasPrefix(tok, secret.PrefixDevice) {
		s.denyAuth(w, r, tok != "")
		return store.Device{}, false
	}
	d, err := s.st.DeviceByCredential(r.Context(), tok)
	if err != nil {
		if errors.Is(err, store.ErrNotFound) {
			s.denyAuth(w, r, tok != "")
		} else {
			s.internalError(w, "device lookup", err)
		}
		return store.Device{}, false
	}
	if !s.budget(w, s.readerRL, "dev:"+d.ID) {
		return store.Device{}, false
	}
	return d, true
}

func (s *Server) handlePair(w http.ResponseWriter, r *http.Request) {
	var in struct {
		PairingToken string `json:"pairing_token"`
		DeviceName   string `json:"device_name"`
		Platform     string `json:"platform"`
	}
	if !readJSON(w, r, adminBodyLimit, &in) {
		return
	}
	if !secret.HasPrefix(in.PairingToken, secret.PrefixPairing) {
		s.denyAuth(w, r, true)
		return
	}
	if in.Platform == "" {
		in.Platform = "android"
	}
	d, tok, latest, err := s.st.PairDevice(r.Context(), in.PairingToken, in.DeviceName, in.Platform)
	switch {
	case errors.Is(err, store.ErrNotFound):
		s.denyAuth(w, r, true)
		return
	case errors.Is(err, store.ErrInvalid):
		writeError(w, http.StatusBadRequest, "invalid_device", "Device name is required and must be under 100 characters.")
		return
	case err != nil:
		s.internalError(w, "pair", err)
		return
	}
	s.securityEvent(r, eventDevicePaired)
	s.securityAlert(r.Context(), model.PriorityHigh, "New phone paired", fmt.Sprintf("%q was paired from %s and can now read your messages. If it was not you, revoke it on the Phones page.", d.Name, s.shownIP(r)))
	writeJSON(w, http.StatusCreated, map[string]any{"device": d, "device_token": tok, "latest_cursor": latest})
}

func (s *Server) handleDeviceMe(w http.ResponseWriter, r *http.Request) {
	d, ok := s.deviceAuth(w, r)
	if !ok {
		return
	}
	_ = s.st.TouchDevice(r.Context(), d.ID)
	set, err := s.st.Settings(r.Context())
	if err != nil {
		s.internalError(w, "settings", err)
		return
	}
	oldest, latest, err := s.st.Bounds(r.Context())
	if err != nil {
		s.internalError(w, "bounds", err)
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{
		"device": d, "server_time": s.now(), "retention_hours": set.RetentionHours,
		"oldest_cursor": oldest, "latest_cursor": latest,
	})
}

// handleDeviceCreateIntegration lets a phone add an integration when the admin
// allowed that phone to.
func (s *Server) handleDeviceCreateIntegration(w http.ResponseWriter, r *http.Request) {
	d, ok := s.deviceAuth(w, r)
	if !ok {
		return
	}
	if !d.CanCreateIntegrations {
		writeError(w, http.StatusForbidden, "not_allowed", "This phone is not allowed to create integrations. Tick Can manage for it on the Phones page.")
		return
	}
	s.createIntegration(w, r)
}

// handleDeviceDeleteIntegration lets a phone the admin allows delete any
// integration. The id is in the query, not the path, so that a proxy rule that
// lets phones through to create integrations also covers deleting them.
func (s *Server) handleDeviceDeleteIntegration(w http.ResponseWriter, r *http.Request) {
	d, ok := s.deviceAuth(w, r)
	if !ok {
		return
	}
	if !d.CanCreateIntegrations {
		writeError(w, http.StatusForbidden, "not_allowed", "This phone is not allowed to delete integrations. Tick Can manage for it on the Phones page.")
		return
	}
	s.deleteIntegration(w, r, r.URL.Query().Get("id"))
}

func (s *Server) handleDeviceSelfRevoke(w http.ResponseWriter, r *http.Request) {
	d, ok := s.deviceAuth(w, r)
	if !ok {
		return
	}
	if err := s.st.RevokeDevice(r.Context(), d.ID); err != nil {
		s.internalError(w, "self revoke", err)
		return
	}
	s.hub.DisconnectDevice(d.ID)
	w.WriteHeader(http.StatusNoContent)
}

// reader identifies who reads messages: a device or an admin session.
type reader struct {
	deviceID string
	adminID  int64
	key      string // rate/limit key
}

// readerAuth accepts a device bearer token or an admin session cookie. Reads
// need no CSRF token because they change nothing.
func (s *Server) readerAuth(w http.ResponseWriter, r *http.Request) (reader, bool) {
	if bearer(r) != "" {
		d, ok := s.deviceAuth(w, r)
		if !ok {
			return reader{}, false
		}
		_ = s.st.TouchDevice(r.Context(), d.ID)
		return reader{deviceID: d.ID, key: "dev:" + d.ID}, true
	}
	sess, ok := s.adminAuth(w, r, false)
	if !ok {
		return reader{}, false
	}
	return reader{adminID: sess.AdminID, key: "adm:" + strconv.FormatInt(sess.AdminID, 10)}, true
}

func (s *Server) handleListMessages(w http.ResponseWriter, r *http.Request) {
	if _, ok := s.readerAuth(w, r); !ok {
		return
	}
	q := r.URL.Query()
	f := store.MessageFilter{IntegrationID: q.Get("integration_id"), Protocol: q.Get("protocol"), Query: q.Get("q")}
	badCursor := func() {
		writeError(w, http.StatusBadRequest, "invalid_cursor", "Cursor must be a non-negative integer.")
	}
	var err error
	if v := q.Get("after_cursor"); v != "" {
		if f.AfterCursor, err = strconv.ParseInt(v, 10, 64); err != nil || f.AfterCursor < 0 {
			badCursor()
			return
		}
	}
	if v := q.Get("before_cursor"); v != "" {
		if f.BeforeCursor, err = strconv.ParseInt(v, 10, 64); err != nil || f.BeforeCursor < 0 {
			badCursor()
			return
		}
	}
	if f.AfterCursor > 0 && f.BeforeCursor > 0 {
		writeError(w, http.StatusBadRequest, "invalid_cursor", "after_cursor and before_cursor cannot be combined.")
		return
	}
	if v := q.Get("limit"); v != "" {
		if f.Limit, err = strconv.Atoi(v); err != nil || f.Limit < 1 {
			writeError(w, http.StatusBadRequest, "invalid_limit", "Limit must be a positive integer.")
			return
		}
	}
	if f.Protocol != "" && !model.Protocol(f.Protocol).Valid() {
		writeError(w, http.StatusBadRequest, "invalid_protocol", "Protocol must be ntfy, gotify, discord or slack.")
		return
	}
	if v := strings.TrimSpace(q.Get("min_priority")); v != "" {
		p := model.MappedPriority(v)
		if !p.Valid() {
			writeError(w, http.StatusBadRequest, "invalid_priority", "min_priority must be min, low, default, high or urgent.")
			return
		}
		f.MinRank = p.Rank()
	}
	page, err := s.st.List(r.Context(), f)
	if err != nil {
		s.internalError(w, "list", err)
		return
	}
	next := int64(0)
	if n := len(page.Messages); n > 0 {
		next = page.Messages[n-1].Cursor
	}
	writeJSON(w, http.StatusOK, map[string]any{
		"messages": page.Messages, "next_cursor": next, "has_more": page.HasMore,
		"gap_detected": page.GapDetected, "oldest_available_cursor": page.OldestAvailable,
	})
}
