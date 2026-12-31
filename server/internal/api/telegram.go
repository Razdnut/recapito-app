package api

import (
	"crypto/sha256"
	"encoding/binary"
	"errors"
	"mime"
	"net/http"
	"net/url"
	"strconv"
	"strings"

	"recapito/server/internal/model"
	"recapito/server/internal/richtext"
)

// The Telegram receiver takes the part of the Bot API that senders use to
// notify, for tools whose Bot API server address can be changed. The bot token
// is the integration's credential and any chat_id is accepted: Recapito keeps
// the message and never talks to Telegram.

var telegramStyle = hookStyle{protocol: "telegram", fail: telegramFail}

var telegramErrors = map[hookError]string{
	errBadSecret:   "Unauthorized",
	errDisabled:    "Forbidden: this integration is disabled",
	errTooLarge:    "Request Entity Too Large",
	errBadBody:     "Bad Request: can't read the request",
	errEmpty:       "Bad Request: message text is empty",
	errRateLimited: "Too Many Requests",
	errStorage:     "Service Unavailable: try again later",
	errInternal:    "Internal Server Error",
}

// telegramFail answers in the Bot API's error shape.
func telegramFail(w http.ResponseWriter, status int, kind hookError, _ []string) {
	msg, ok := telegramErrors[kind]
	if !ok {
		msg = telegramErrors[errBadBody]
	}
	out := map[string]any{"ok": false, "error_code": status, "description": msg}
	if after, err := strconv.Atoi(w.Header().Get("Retry-After")); err == nil {
		out["parameters"] = map[string]any{"retry_after": after}
	}
	writeJSON(w, status, out)
}

// handleTelegram serves GET and POST /bot<token>/<method>. The pattern that
// reaches it is any two path segments, so other addresses are passed on.
func (s *Server) handleTelegram(w http.ResponseWriter, r *http.Request) {
	token, ok := strings.CutPrefix(r.PathValue("bot"), "bot")
	if !ok || token == "" {
		if r.Method == http.MethodGet && s.cfg.Web != nil {
			s.cfg.Web.ServeHTTP(w, r)
			return
		}
		http.NotFound(w, r)
		return
	}
	r.SetPathValue("secret", token)
	integ, tok, ok := s.hookIntegration(w, r, telegramStyle)
	if !ok {
		return
	}
	// Bot API method names are not case sensitive.
	method := strings.ToLower(r.PathValue("method"))
	switch method {
	case "getme":
		writeJSON(w, http.StatusOK, map[string]any{"ok": true, "result": map[string]any{
			"id": telegramNumber(integ.ID), "is_bot": true, "first_name": integ.Name, "username": "recapito_bot",
		}})
		return
	case "sendmessage", "sendphoto", "senddocument":
	default:
		writeJSON(w, http.StatusNotFound, map[string]any{"ok": false, "error_code": http.StatusNotFound, "description": "Not Found: method is not supported"})
		return
	}

	in, ok := s.telegramInput(w, r)
	if !ok {
		return
	}
	msg, ok := telegramMessage(method, in)
	if !ok {
		telegramFail(w, http.StatusBadRequest, errEmpty, nil)
		return
	}
	msg.Source = model.SourceInfo{IntegrationID: integ.ID, Protocol: model.ProtocolTelegram, Name: integ.Name}
	saved, ok := s.hookPublish(w, r, msg, tok, telegramStyle)
	if !ok {
		return
	}
	chat := map[string]any{"id": int64(0), "type": "private"}
	if id, err := strconv.ParseInt(in.values["chat_id"], 10, 64); err == nil {
		chat["id"] = id
	} else {
		chat["username"] = strings.TrimPrefix(in.values["chat_id"], "@")
	}
	writeJSON(w, http.StatusOK, map[string]any{"ok": true, "result": map[string]any{
		"message_id": telegramNumber(saved.ID), "date": saved.ReceivedAt.Unix(), "chat": chat, "text": saved.Text,
	}})
}

// telegramNumber is a positive 31-bit number standing for one of our ids.
func telegramNumber(id string) int64 {
	sum := sha256.Sum256([]byte(id))
	return int64(binary.BigEndian.Uint32(sum[:4])&0x7fffffff) + 1
}

type telegramParams struct {
	values map[string]string
	files  *fileIntake
}

// telegramInput reads parameters as the Bot API takes them: query string,
// form, multipart or JSON. The body wins over the query.
func (s *Server) telegramInput(w http.ResponseWriter, r *http.Request) (telegramParams, bool) {
	in := telegramParams{values: map[string]string{}, files: s.newIntake(r.Context())}
	add := func(v map[string][]string) {
		for k, x := range v {
			in.values[k] = x[0]
		}
	}
	add(r.URL.Query())
	fail := func(status int, kind hookError) (telegramParams, bool) {
		telegramFail(w, status, kind, nil)
		return in, false
	}
	mediaType, params, _ := mime.ParseMediaType(r.Header.Get("Content-Type"))
	if strings.HasPrefix(mediaType, "multipart/") {
		form, err := s.readUploadForm(w, r, params["boundary"], isFilePart)
		if errors.Is(err, errBodyTooLarge) {
			return fail(http.StatusRequestEntityTooLarge, errTooLarge)
		} else if err != nil {
			return fail(http.StatusBadRequest, errBadBody)
		}
		add(form.values)
		in.files = form.files
		return in, true
	}
	body, ok := s.hookBody(w, r, telegramStyle)
	if !ok {
		return in, false
	}
	raw := strings.ToValidUTF8(string(body), "\uFFFD")
	if strings.TrimSpace(raw) == "" {
		return in, true
	}
	if doc, ok := parseJSONDoc(raw); ok {
		object, ok := doc.(map[string]any)
		if !ok {
			return fail(http.StatusBadRequest, errBadBody)
		}
		for k, v := range object {
			in.values[k] = display(v)
		}
		return in, true
	}
	form, err := url.ParseQuery(raw)
	if err != nil || mediaType != "application/x-www-form-urlencoded" {
		return fail(http.StatusBadRequest, errBadBody)
	}
	add(form)
	return in, true
}

// telegramText reads text written for a parse_mode and the first link in its HTML.
func telegramText(text, mode string) (richtext.Text, string) {
	switch strings.ToLower(mode) {
	case "html":
		return richtext.TelegramHTML(text)
	case "markdown", "markdownv2":
		return richtext.TelegramMarkdown(text, strings.EqualFold(mode, "markdownv2")), ""
	}
	return richtext.Plain(text), ""
}

// telegramMessage turns a send call into a message. It reports false when
// there is nothing to show.
func telegramMessage(method string, in telegramParams) (model.Message, bool) {
	msg := model.Message{Priority: model.WebhookDefaultPriority()}
	if silent, _ := strconv.ParseBool(in.values["disable_notification"]); silent {
		msg.Priority, _ = webhookPriority("low")
	}
	var notices []string
	name := "text"
	if method != "sendmessage" {
		name = "caption"
	}
	styled, link := telegramText(in.values[name], in.values["parse_mode"])
	styled = styled.Trim()
	text := styled.Plain
	if hookHTTPURL(link) {
		msg.Metadata.ClickURL = link
	}
	if in.values["reply_markup"] != "" {
		notices = append(notices, "telegram buttons were received and not applied")
	}
	if method != "sendmessage" {
		kind := strings.TrimPrefix(method, "send")
		if v := in.values[kind]; in.files.count == 0 && v != "" {
			if safeHTTPURL(v) {
				in.files.link("", v)
			} else {
				// The id of a file that only Telegram has.
				in.files.count, in.files.names = 1, []string{kind}
				in.files.lose(kind, "Telegram has it, not the request")
			}
		}
		notices = append(notices, in.files.notices("telegram files were not stored")...)
		msg.Attachments = in.files.kept
		if text == "" && in.files.count > 0 {
			text = in.files.text()
		}
	}
	if hookRunes(text) > maxTextRunes {
		text = hookTruncate(text, maxTextRunes)
		notices = append(notices, "telegram text was shortened")
	}
	msg.Text, msg.Styles = text, styled.Shortened(text).Styles
	msg.Metadata.FallbackNotices = notices
	return msg, text != ""
}
