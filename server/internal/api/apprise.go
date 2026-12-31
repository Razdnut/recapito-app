package api

import (
	"errors"
	"mime"
	"net/http"
	"net/url"
	"strings"

	"recapito/server/internal/model"
	"recapito/server/internal/richtext"
)

// The Apprise receiver takes what an Apprise API server takes, so a tool that
// already sends through Apprise (apprise://host/<credential>) can send here.
// Recapito keeps the message; it never forwards it to the addresses Apprise
// would have notified.

var appriseStyle = hookStyle{protocol: "apprise", fail: appriseFail}

var appriseErrors = map[hookError]string{
	errBadSecret:   "The Apprise key is not valid.",
	errDisabled:    "This integration is disabled.",
	errTooLarge:    "The request body is too large.",
	errBadBody:     "The request body could not be read.",
	errEmpty:       "A body is required.",
	errRateLimited: "Too many requests.",
	errStorage:     "Storage is temporarily unavailable. Try again later.",
	errInternal:    "Internal error.",
}

// appriseFail answers as Apprise API does, with the reason in "error".
func appriseFail(w http.ResponseWriter, status int, kind hookError, _ []string) {
	msg, ok := appriseErrors[kind]
	if !ok {
		msg = appriseErrors[errBadBody]
	}
	writeJSON(w, status, map[string]any{"error": msg})
}

// apprisePriority maps Apprise's four message types to ntfy's numbers.
var apprisePriority = map[string]string{"info": "default", "success": "default", "warning": "high", "failure": "urgent"}

// handleApprise serves POST /notify/{secret}, and POST /notify with the key in
// the X-Apprise-Config-ID header, which current Apprise clients use.
func (s *Server) handleApprise(w http.ResponseWriter, r *http.Request) {
	// As in Apprise API, the header wins over the address.
	if key := r.Header.Get("X-Apprise-Config-ID"); key != "" {
		r.SetPathValue("secret", key)
	}
	if r.PathValue("secret") == "" {
		// Without a key this is not Apprise: an ntfy topic may be named "notify".
		r.SetPathValue("topic", "notify")
		s.handleNtfyPublish(w, r)
		return
	}
	integ, tok, ok := s.hookIntegration(w, r, appriseStyle)
	if !ok {
		return
	}
	msg, ok := s.appriseMessage(w, r)
	if !ok {
		return
	}
	msg.Source = model.SourceInfo{IntegrationID: integ.ID, Protocol: model.ProtocolApprise, Name: integ.Name}
	saved, ok := s.hookPublish(w, r, msg, tok, appriseStyle)
	if !ok {
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{"error": nil, "id": saved.ID})
}

// appriseMessage reads JSON, form, multipart and plain text requests. It
// answers a failure itself and returns false.
func (s *Server) appriseMessage(w http.ResponseWriter, r *http.Request) (model.Message, bool) {
	fail := func(status int, kind hookError) (model.Message, bool) {
		appriseFail(w, status, kind, nil)
		return model.Message{}, false
	}
	// An unreadable Content-Type is treated as absent.
	mediaType, params, _ := mime.ParseMediaType(r.Header.Get("Content-Type"))
	var fields map[string]any
	files := s.newIntake(r.Context())
	var plain, format string

	switch {
	case strings.HasPrefix(mediaType, "multipart/"):
		form, err := s.readUploadForm(w, r, params["boundary"], isFilePart)
		if errors.Is(err, errBodyTooLarge) {
			return fail(http.StatusRequestEntityTooLarge, errTooLarge)
		} else if err != nil {
			return fail(http.StatusBadRequest, errBadBody)
		}
		fields, files = formDoc(form.values), form.files
	default:
		body, ok := s.hookBody(w, r, appriseStyle)
		if !ok {
			return model.Message{}, false
		}
		raw := strings.ToValidUTF8(string(body), "\uFFFD")
		switch mediaType {
		// These types say the whole body is the message.
		case "text/plain":
			plain = raw
		case "text/markdown":
			plain, format = raw, "markdown"
		case "text/html":
			plain, format = raw, "html"
		default:
			if doc, ok := parseJSONDoc(raw); ok {
				if fields, ok = doc.(map[string]any); !ok {
					return fail(http.StatusBadRequest, errBadBody)
				}
			} else if v, err := url.ParseQuery(raw); err == nil && looksLikeForm(raw) && !strings.HasSuffix(mediaType, "json") {
				fields = formDoc(v)
			} else {
				plain = raw
			}
		}
	}

	// The payload wins over the X-Apprise-* header, which wins over the query.
	query := r.URL.Query()
	field := func(name, header string) string {
		if v := display(fields[name]); v != "" {
			return v
		}
		if v := strings.TrimSpace(r.Header.Get(header)); v != "" {
			return v
		}
		return strings.TrimSpace(query.Get(name))
	}

	var notices []string
	text := display(fields["body"])
	if text == "" {
		text = strings.TrimSpace(plain)
	}
	title := field("title", "X-Apprise-Title")

	msg := model.Message{Priority: model.WebhookDefaultPriority()}
	if kind := field("type", "X-Apprise-Type"); kind != "" {
		if name, ok := apprisePriority[strings.ToLower(kind)]; ok {
			msg.Priority, _ = webhookPriority(name)
		} else {
			notices = append(notices, "apprise type was not recognised: "+hookTruncate(kind, 40))
		}
	}
	if f := field("format", "X-Apprise-Format"); f != "" {
		format = strings.ToLower(f)
	}
	styled := richtext.Plain(text)
	switch format {
	case "markdown":
		styled = richtext.Markdown(text)
	case "html":
		var link string
		if styled, link = richtext.HTML(text); hookHTTPURL(link) {
			msg.Metadata.ClickURL = link
		}
	}
	styled = styled.Trim()
	text = styled.Plain
	// Addresses to forward to hold other services' secrets, so they are not kept.
	if fields["urls"] != nil {
		notices = append(notices, "apprise urls were received and not used: Recapito does not forward messages")
	}
	for _, key := range []string{"attachments", "attachment", "attach"} {
		if v := fields[key]; v != nil && display(v) != "" {
			if !appriseAttachments(v, files) {
				notices = append(notices, "apprise attachments were received and not stored")
				if text == "" && files.count == 0 {
					text = "Attachments received and not stored."
				}
			}
			break
		}
	}
	notices = append(notices, files.notices("apprise files were not stored")...)
	msg.Attachments = files.kept
	if text == "" && files.count > 0 {
		text = files.text()
	}
	if hookRunes(text) > maxTextRunes {
		text = hookTruncate(text, maxTextRunes)
		notices = append(notices, "apprise body was shortened")
	}
	msg.Title, notices = shortenTitle(title, notices)
	msg.Text, msg.Styles = text, styled.Shortened(text).Styles
	msg.Metadata.FallbackNotices = notices
	if msg.Title == "" && msg.Text == "" {
		return fail(http.StatusBadRequest, errEmpty)
	}
	return msg, true
}

// appriseAttachments takes the files of a JSON request, each an object with its
// content in base64 or an address. It reports whether it could take them all.
func appriseAttachments(v any, files *fileIntake) bool {
	list, ok := v.([]any)
	if !ok {
		list = []any{v}
	}
	all := true
	for _, item := range list {
		address, _ := item.(string)
		var name, content string
		if o, ok := item.(map[string]any); ok {
			address, _ = o["url"].(string)
			name, _ = o["filename"].(string)
			content, _ = o["base64"].(string)
		}
		switch {
		case content != "" && files.takeBase64(name, content):
		case safeHTTPURL(address):
			files.link(name, address)
		default:
			all = false
		}
	}
	return all
}
