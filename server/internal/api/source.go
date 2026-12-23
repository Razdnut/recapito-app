package api

import (
	"errors"
	"net/http"
	"strings"
	"unicode/utf8"

	"recapito/server/internal/model"
	"recapito/server/internal/secret"
	"recapito/server/internal/store"
)

const (
	maxTitleRunes = 250
	maxTextRunes  = 32 << 10
)

// handleIngest accepts a message from a source credential. It is the single
// path by which source-authenticated data enters storage; protocol receivers
// added later call the same store and hub steps. The sender gets its answer
// only after InsertMessage has committed.
func (s *Server) handleIngest(w http.ResponseWriter, r *http.Request) {
	tok := bearer(r)
	if !secret.HasPrefix(tok, secret.PrefixSource) {
		s.denyAuth(w, r, tok != "")
		return
	}
	integ, err := s.st.IntegrationByCredential(r.Context(), tok)
	if err != nil {
		if errors.Is(err, store.ErrNotFound) {
			s.denyAuth(w, r, tok != "")
			return
		}
		s.internalError(w, "ingest lookup", err)
		return
	}
	if !integ.Enabled {
		writeError(w, http.StatusForbidden, "integration_disabled", "This integration is disabled.")
		return
	}
	if ok, wait := s.sourceRL.Allow(integ.ID); !ok {
		tooMany(w, wait)
		return
	}
	var in struct {
		Title    string `json:"title"`
		Text     string `json:"text"`
		Priority any    `json:"priority"`
	}
	if !readJSON(w, r, s.cfg.MaxBodyBytes, &in) {
		return
	}
	if utf8.RuneCountInString(in.Title) > maxTitleRunes || utf8.RuneCountInString(in.Text) > maxTextRunes {
		writeError(w, http.StatusRequestEntityTooLarge, "payload_too_large", "Title or text is too long.")
		return
	}
	prio := model.WebhookDefaultPriority()
	switch v := in.Priority.(type) {
	case nil:
	case string:
		if prio, err = model.ParseNtfyPriority(v); err != nil {
			writeError(w, http.StatusBadRequest, "invalid_priority", "Priority must be 1-5 or min, low, default, high, max.")
			return
		}
	case float64:
		if prio, err = model.MapNtfyPriority(int(v), ""); err != nil || v != float64(int(v)) {
			writeError(w, http.StatusBadRequest, "invalid_priority", "Priority must be 1-5 or min, low, default, high, max.")
			return
		}
	default:
		writeError(w, http.StatusBadRequest, "invalid_priority", "Priority must be 1-5 or min, low, default, high, max.")
		return
	}
	msg, err := s.publish(r.Context(), model.Message{
		Source:   model.SourceInfo{IntegrationID: integ.ID, Protocol: model.Protocol(integ.Protocol), Name: integ.Name, Topic: integ.Topic},
		Title:    strings.TrimSpace(in.Title),
		Text:     in.Text,
		Priority: prio,
	}, tok)
	if err != nil {
		if errors.Is(err, store.ErrNotFound) {
			// Rotated, disabled or deleted after the check above and before the commit.
			s.denyAuth(w, r, tok != "")
			return
		}
		if errors.Is(err, store.ErrInvalid) {
			writeError(w, http.StatusBadRequest, "invalid_message", "Message needs a title or text.")
			return
		}
		s.internalError(w, "ingest store", err)
		return
	}
	writeJSON(w, http.StatusCreated, map[string]any{"id": msg.ID, "cursor": msg.Cursor, "received_at": msg.ReceivedAt})
}
