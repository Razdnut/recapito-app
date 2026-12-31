package api

import (
	"crypto/sha256"
	"encoding/binary"
	"encoding/json"
	"errors"
	"fmt"
	"mime"
	"net/http"
	"net/url"
	"strconv"
	"strings"
	"time"
	"unicode/utf8"

	"recapito/server/internal/model"
	"recapito/server/internal/richtext"
	"recapito/server/internal/secret"
	"recapito/server/internal/store"
)

// Gotify receiver: POST /message, answered in Gotify's own message shape.

func gotifyFail(w http.ResponseWriter, status int, msg string) {
	writeJSON(w, status, map[string]any{"error": http.StatusText(status), "errorCode": status, "errorDescription": msg})
}

// gotifyToken returns the one credential a request carries. Gotify allows
// X-Gotify-Key, a "token" query parameter or a Bearer header; when several are
// present the first in that order is used alone, so a bad header can never fall
// back to a good query token.
func gotifyToken(r *http.Request) string {
	if v := r.Header.Get("X-Gotify-Key"); v != "" {
		return v
	}
	if v := r.URL.Query().Get("token"); v != "" {
		return v
	}
	return bearer(r)
}

// gotifyAppID gives an integration a stable positive number for Gotify's
// "appid" field, which is an integer in Gotify and a string id here.
func gotifyAppID(integrationID string) int64 {
	sum := sha256.Sum256([]byte(integrationID))
	return int64(binary.BigEndian.Uint32(sum[:4])&0x7fffffff) + 1
}

type gotifyInput struct {
	title, message string
	priority       int
	markdown       bool
	extras         bool // others than the Markdown one
	files          []model.Attachment
	notices        []string
}

func (s *Server) handleGotifyMessage(w http.ResponseWriter, r *http.Request) {
	tok := gotifyToken(r)
	deny := func() {
		if ok, wait := s.checkFailed(r, tok != ""); !ok {
			receiverRateLimited(w, wait, gotifyFail)
			return
		}
		gotifyFail(w, http.StatusUnauthorized, "you need to provide a valid access token or user credentials to access this api")
	}
	if !secret.HasPrefix(tok, secret.PrefixSource) {
		deny()
		return
	}
	integ, err := s.st.IntegrationByCredential(r.Context(), tok)
	if err != nil || integ.Protocol != string(model.ProtocolGotify) {
		if err != nil && !errors.Is(err, store.ErrNotFound) {
			s.receiverStoreError(w, "gotify lookup", err, gotifyFail)
			return
		}
		deny()
		return
	}
	if !integ.Enabled {
		gotifyFail(w, http.StatusForbidden, "this application is disabled")
		return
	}
	if ok, wait := s.sourceRL.Allow(integ.ID); !ok {
		receiverRateLimited(w, wait, gotifyFail)
		return
	}
	in, status, msg := s.gotifyParse(w, r)
	if status != 0 {
		gotifyFail(w, status, msg)
		return
	}
	prio := model.MapGotifyPriority(in.priority)
	notices := in.notices
	if in.priority < 0 || in.priority > 10 {
		notices = append(notices, fmt.Sprintf("Gotify priority %d is outside 0-10 and was treated as %s", in.priority, prio.Mapped))
	}
	title := strings.TrimSpace(in.title)
	if title == "" {
		// Gotify shows the application's name when a message has no title.
		title = integ.Name
	}
	if strings.TrimSpace(in.message) == "" {
		gotifyFail(w, http.StatusBadRequest, "Field 'message' is required")
		return
	}
	title, notices = shortenTitle(title, notices)
	if utf8.RuneCountInString(in.message) > maxTextRunes {
		gotifyFail(w, http.StatusRequestEntityTooLarge, "message is too long")
		return
	}
	if !validText(title) || !validText(in.message) {
		gotifyFail(w, http.StatusBadRequest, "title and message must be UTF-8 text")
		return
	}
	if in.extras {
		notices = append(notices, "Gotify extras were received and not applied")
	}
	text := richtext.Plain(in.message)
	if in.markdown {
		text = richtext.Markdown(in.message)
	}
	saved, err := s.publish(r.Context(), model.Message{
		Source:   model.SourceInfo{IntegrationID: integ.ID, Protocol: model.ProtocolGotify, Name: integ.Name},
		Title:    title,
		Text:     text.Plain,
		Styles:   text.Styles,
		Priority: prio,
		Metadata: model.Metadata{FallbackNotices: notices},

		Attachments: in.files,
	}, tok)
	if err != nil {
		if errors.Is(err, store.ErrNotFound) {
			deny()
			return
		}
		s.receiverStoreError(w, "gotify store", err, gotifyFail)
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{
		"id":       saved.Cursor,
		"appid":    gotifyAppID(integ.ID),
		"message":  in.message,
		"title":    saved.Title,
		"priority": in.priority,
		"date":     saved.ReceivedAt.Format(time.RFC3339Nano),
	})
}

// gotifyParse reads a JSON, urlencoded or multipart body. A non-zero status
// means the request was refused with msg.
func (s *Server) gotifyParse(w http.ResponseWriter, r *http.Request) (gotifyInput, int, string) {
	var in gotifyInput
	mt, params, _ := mime.ParseMediaType(r.Header.Get("Content-Type"))
	switch mt {
	case "", "application/json":
		body, err := s.readBody(w, r)
		if err != nil {
			st, m := bodyStatus(err)
			return in, st, m
		}
		var p struct {
			Title    string          `json:"title"`
			Message  string          `json:"message"`
			Priority *int            `json:"priority"`
			Extras   json.RawMessage `json:"extras"`
		}
		if err := json.Unmarshal(body, &p); err != nil {
			return in, http.StatusBadRequest, "request body must be a JSON object with string title and message and integer priority"
		}
		in.title, in.message = p.Title, p.Message
		if p.Priority != nil {
			in.priority = *p.Priority
		}
		in.markdown, in.extras = gotifyExtras(p.Extras)
	case "application/x-www-form-urlencoded":
		body, err := s.readBody(w, r)
		if err != nil {
			st, m := bodyStatus(err)
			return in, st, m
		}
		vals, err := url.ParseQuery(string(body))
		if err != nil {
			return in, http.StatusBadRequest, "form body is not valid"
		}
		return gotifyFromValues(in, vals)
	case "multipart/form-data":
		form, err := s.readUploadForm(w, r, params["boundary"], isFilePart)
		if err != nil {
			st, m := bodyStatus(err)
			return in, st, m
		}
		in.files, in.notices = form.files.kept, form.files.notices("Gotify files were not stored")
		return gotifyFromValues(in, form.values)
	default:
		return in, http.StatusUnsupportedMediaType, "content type must be application/json, application/x-www-form-urlencoded or multipart/form-data"
	}
	return in, 0, ""
}

// gotifyExtras reads the one extra Recapito applies, a Markdown message, and
// reports whether there are others.
func gotifyExtras(raw json.RawMessage) (markdown, others bool) {
	if len(raw) == 0 || string(raw) == "null" {
		return false, false
	}
	var extras map[string]json.RawMessage
	var display map[string]any
	if json.Unmarshal(raw, &extras) != nil {
		return false, true
	}
	others = len(extras) > 1
	if json.Unmarshal(extras["client::display"], &display) != nil {
		return false, true
	}
	markdown = display["contentType"] == "text/markdown"
	if plain := display["contentType"] == "text/plain"; !markdown && !plain || len(display) > 1 {
		others = true
	}
	return markdown, others
}

func gotifyFromValues(in gotifyInput, vals map[string][]string) (gotifyInput, int, string) {
	get := func(k string) string {
		if v := vals[k]; len(v) > 0 {
			return v[0]
		}
		return ""
	}
	in.title, in.message = get("title"), get("message")
	if raw := strings.TrimSpace(get("priority")); raw != "" {
		p, err := strconv.Atoi(raw)
		if err != nil {
			return in, http.StatusBadRequest, "priority must be an integer"
		}
		in.priority = p
	}
	in.extras = len(vals["extras"]) > 0
	return in, 0, ""
}

func bodyStatus(err error) (int, string) {
	if isTooLarge(err) {
		return http.StatusRequestEntityTooLarge, "request body too large"
	}
	return http.StatusBadRequest, "request body could not be read"
}
