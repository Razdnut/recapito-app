package api

import (
	"encoding/json"
	"errors"
	"mime"
	"net/http"
	"net/url"
	"sort"
	"strconv"
	"strings"
	"unicode/utf8"

	"recapito/server/internal/model"
	"recapito/server/internal/store"
)

// The generic webhook takes whatever a service can send: JSON, a form or plain
// text. It picks the title and text itself, or takes the fields the admin chose
// from a payload received earlier. There is no template language.

var webhookStyle = hookStyle{protocol: "webhook", fail: webhookFail}

var webhookErrors = map[hookError]struct{ code, message string }{
	errBadSecret:   {"invalid_token", "The webhook address is not valid."},
	errDisabled:    {"disabled", "This integration is disabled."},
	errTooLarge:    {"too_large", "The request body is too large."},
	errBadBody:     {"invalid_request", "The request body could not be read."},
	errEmpty:       {"empty", "The request has nothing to show."},
	errRateLimited: {"rate_limited", "Too many requests."},
	errStorage:     {"storage_unavailable", "Storage is temporarily unavailable. Try again later."},
	errInternal:    {"internal", "Internal error."},
}

func webhookFail(w http.ResponseWriter, status int, kind hookError, _ []string) {
	e, ok := webhookErrors[kind]
	if !ok {
		e = webhookErrors[errBadBody]
	}
	writeError(w, status, e.code, e.message)
}

// webhookPayload is a request body reduced to a JSON value (object, array or
// scalar) or, when it is not structured, to text.
type webhookPayload struct {
	doc     any
	text    string
	notices []string
}

func (p webhookPayload) structured() bool { return p.doc != nil }

// parseWebhookBody reads body as the content type says. A body that does not
// parse is kept as text: the alert matters more than its format.
func parseWebhookBody(mediaType string, body []byte) webhookPayload {
	raw := strings.ToValidUTF8(string(body), "\uFFFD")
	if mediaType == "application/x-www-form-urlencoded" {
		// curl -d with JSON or plain text also says it is a form.
		if doc, ok := parseJSONDoc(raw); ok {
			return webhookPayload{doc: doc}
		}
		if v, err := url.ParseQuery(raw); err == nil && looksLikeForm(raw) {
			return webhookPayload{doc: formDoc(v)}
		}
		return webhookPayload{text: raw}
	}
	isJSON := mediaType == "application/json" || strings.HasSuffix(mediaType, "+json")
	if isJSON || mediaType == "" || mediaType == "text/plain" {
		if doc, ok := parseJSONDoc(raw); ok {
			return webhookPayload{doc: doc}
		}
	}
	p := webhookPayload{text: raw}
	if isJSON {
		reason := "webhook body is not valid JSON and is shown as text"
		if jsonTooDeep(raw) {
			reason = "webhook body is nested too deeply and is shown as text"
		}
		p.notices = []string{reason}
	}
	return p
}

// parseJSONDoc accepts an object or an array; a bare string or number is text.
func parseJSONDoc(raw string) (any, bool) {
	t := strings.TrimSpace(raw)
	if !strings.HasPrefix(t, "{") && !strings.HasPrefix(t, "[") {
		return nil, false
	}
	if jsonTooDeep(t) {
		return nil, false
	}
	d := json.NewDecoder(strings.NewReader(t))
	d.UseNumber()
	var doc any
	if d.Decode(&doc) != nil || d.More() {
		return nil, false
	}
	return doc, true
}

// maxJSONDepth is far beyond what alerts nest. Showing a nested value costs
// memory that grows with the square of its depth, so depth needs its own limit.
const maxJSONDepth = 32

// jsonTooDeep reports whether objects and arrays in raw nest past maxJSONDepth.
func jsonTooDeep(raw string) bool {
	depth, quoted := 0, false
	for i := 0; i < len(raw); i++ {
		switch c := raw[i]; {
		case quoted && c == '\\':
			i++
		case c == '"':
			quoted = !quoted
		case quoted:
		case c == '{' || c == '[':
			if depth++; depth > maxJSONDepth {
				return true
			}
		case c == '}' || c == ']':
			depth--
		}
	}
	return false
}

// looksLikeForm tells key=value pairs from a sentence sent with curl -d.
func looksLikeForm(raw string) bool {
	key, _, ok := strings.Cut(raw, "=")
	return ok && key != "" && !strings.ContainsAny(key, " \n\t")
}

func formDoc(v map[string][]string) map[string]any {
	doc := map[string]any{}
	for k, values := range v {
		if len(values) == 1 {
			doc[k] = values[0]
			continue
		}
		list := make([]any, len(values))
		for i, x := range values {
			list[i] = x
		}
		doc[k] = list
	}
	return doc
}

// lookup returns the value at a dot-separated path. A number steps into an array.
func lookup(doc any, path string) (any, bool) {
	for _, key := range strings.Split(path, ".") {
		switch v := doc.(type) {
		case map[string]any:
			next, ok := v[key]
			if !ok {
				return nil, false
			}
			doc = next
		case []any:
			i, err := strconv.Atoi(key)
			if err != nil || i < 0 || i >= len(v) {
				return nil, false
			}
			doc = v[i]
		default:
			return nil, false
		}
	}
	return doc, true
}

// display is how a value reads in a message; "" means there is nothing to show.
func display(v any) string {
	switch x := v.(type) {
	case nil:
		return ""
	case string:
		return strings.TrimSpace(x)
	case json.Number:
		return x.String()
	case bool:
		return strconv.FormatBool(x)
	case map[string]any:
		if len(x) == 0 {
			return ""
		}
	case []any:
		if len(x) == 0 {
			return ""
		}
	}
	var b strings.Builder
	e := json.NewEncoder(&b)
	e.SetEscapeHTML(false)
	if e.Encode(v) != nil {
		return ""
	}
	// Text that will be cut anyway is not worth indenting.
	if b.Len() <= maxTextRunes {
		b.Reset()
		e.SetIndent("", "  ")
		if e.Encode(v) != nil {
			return ""
		}
	}
	return strings.TrimSpace(b.String())
}

// pick returns the first of the "|"-separated paths that holds something.
func pick(doc any, paths string) string {
	for _, p := range strings.Split(paths, "|") {
		if v, ok := lookup(doc, strings.TrimSpace(p)); ok {
			if s := display(v); s != "" {
				return s
			}
		}
	}
	return ""
}

var webhookPriorities = map[string]int{
	"1": 1, "min": 1,
	"2": 2, "low": 2,
	"3": 3, "default": 3, "normal": 3, "info": 3,
	"4": 4, "high": 4, "warning": 4, "warn": 4,
	"5": 5, "max": 5, "urgent": 5, "critical": 5, "error": 5,
}

func webhookPriority(value string) (model.Priority, bool) {
	p := model.WebhookDefaultPriority()
	n, ok := webhookPriorities[strings.ToLower(value)]
	if !ok {
		return p, false
	}
	mapped, err := model.MapNtfyPriority(n, "")
	if err != nil {
		return p, false
	}
	p.Mapped, p.MappedRank = mapped.Mapped, mapped.MappedRank
	return p, true
}

// webhookMessage turns a payload into title, text, priority and link. It
// reports false when there is nothing to show.
func webhookMessage(p webhookPayload, m store.Mapping) (model.Message, bool) {
	notices := p.notices
	msg := model.Message{Priority: model.WebhookDefaultPriority()}
	field := func(name, paths, auto string) string {
		if !p.structured() {
			return ""
		}
		if paths != "" {
			if s := pick(p.doc, paths); s != "" {
				return s
			}
			notices = append(notices, "webhook "+name+" field was not in the payload: "+paths)
		}
		if auto == "" {
			return ""
		}
		return pick(p.doc, auto)
	}
	title := field("title", m.Title, "title|subject")
	text := field("text", m.Text, "message|text|body")
	if v := field("priority", m.Priority, ""); v != "" {
		var ok bool
		if msg.Priority, ok = webhookPriority(v); !ok {
			notices = append(notices, "webhook priority was not recognised: "+hookTruncate(v, 40))
		}
	}
	if link := field("link", m.Link, ""); link != "" {
		if hookHTTPURL(link) {
			msg.Metadata.ClickURL = link
		} else {
			notices = append(notices, "webhook link was dropped: only http and https links are kept")
		}
	}
	if text == "" {
		if p.structured() {
			text = display(p.doc)
		} else {
			text = strings.TrimSpace(p.text)
		}
	}
	if utf8.RuneCountInString(text) > maxTextRunes {
		text = hookTruncate(text, maxTextRunes)
		notices = append(notices, "webhook text was shortened")
	}
	msg.Title, notices = shortenTitle(title, notices)
	msg.Text = text
	msg.Metadata.FallbackNotices = notices
	return msg, msg.Title != "" || msg.Text != ""
}

func (s *Server) handleWebhook(w http.ResponseWriter, r *http.Request) {
	integ, tok, ok := s.hookIntegration(w, r, webhookStyle)
	if !ok {
		return
	}
	// An unreadable Content-Type is treated as absent.
	mediaType, params, _ := mime.ParseMediaType(r.Header.Get("Content-Type"))
	var payload webhookPayload
	var sample string
	if strings.HasPrefix(mediaType, "multipart/") {
		form, err := s.readUploadForm(w, r, params["boundary"], isFilePart)
		if err != nil {
			if errors.Is(err, errBodyTooLarge) {
				webhookFail(w, http.StatusRequestEntityTooLarge, errTooLarge, nil)
			} else {
				webhookFail(w, http.StatusBadRequest, errBadBody, nil)
			}
			return
		}
		if len(form.values) > 0 {
			doc := formDoc(form.values)
			payload.doc, sample = doc, display(doc)
		}
		if form.fileCount > 0 {
			payload.notices = []string{"webhook files were not stored: " + filesText(form.files, form.fileCount)}
			if len(form.values) == 0 {
				payload.text = "Files received and not stored: " + filesText(form.files, form.fileCount)
			}
		}
	} else {
		body, ok := s.hookBody(w, r, webhookStyle)
		if !ok {
			return
		}
		if len(strings.TrimSpace(string(body))) > 0 {
			payload = parseWebhookBody(mediaType, body)
			sample = strings.ToValidUTF8(string(body), "\uFFFD")
		}
	}

	var mapping store.Mapping
	if integ.Mapping != nil {
		mapping = *integ.Mapping
	}
	msg, ok := webhookMessage(payload, mapping)
	if !ok {
		webhookFail(w, http.StatusBadRequest, errEmpty, nil)
		return
	}
	msg.Source = model.SourceInfo{IntegrationID: integ.ID, Protocol: model.ProtocolWebhook, Name: integ.Name}
	saved, ok := s.hookPublish(w, r, msg, tok, webhookStyle)
	if !ok {
		return
	}
	// The message is stored; failing to keep the sample must not make the
	// sender deliver it twice.
	if sample != "" {
		if err := s.st.SaveSample(r.Context(), integ.ID, mediaType, sample); err != nil {
			s.log.Error("storage error", "op", "webhook sample", "err", err.Error())
		}
	}
	writeJSON(w, http.StatusOK, map[string]any{"id": saved.ID})
}

// sampleField is one value of the last payload that the admin can pick.
type sampleField struct {
	Path    string `json:"path"`
	Preview string `json:"preview"`
}

const (
	maxSampleFields  = 200
	maxSamplePreview = 80
	maxSampleDepth   = 8
)

// sampleFields lists the paths of every value in doc, in a stable order. A key
// that a path cannot spell (with a dot or a bar) is left out.
func sampleFields(doc any) []sampleField {
	out := []sampleField{}
	var walk func(v any, path string, depth int)
	walk = func(v any, path string, depth int) {
		if len(out) >= maxSampleFields || depth > maxSampleDepth {
			return
		}
		join := func(k string) string {
			if path == "" {
				return k
			}
			return path + "." + k
		}
		switch x := v.(type) {
		case map[string]any:
			keys := make([]string, 0, len(x))
			for k := range x {
				if k != "" && !strings.ContainsAny(k, ".|") {
					keys = append(keys, k)
				}
			}
			sort.Strings(keys)
			for _, k := range keys {
				walk(x[k], join(k), depth+1)
			}
		case []any:
			for i, item := range x {
				walk(item, join(strconv.Itoa(i)), depth+1)
			}
		default:
			if s := display(x); s != "" && path != "" {
				out = append(out, sampleField{Path: path, Preview: hookTruncate(s, maxSamplePreview)})
			}
		}
	}
	walk(doc, "", 0)
	return out
}

func (s *Server) handleWebhookSample(w http.ResponseWriter, r *http.Request) {
	if _, ok := s.adminAuth(w, r, false); !ok {
		return
	}
	sample, err := s.st.Sample(r.Context(), r.PathValue("id"))
	if err != nil {
		s.storeError(w, "webhook sample", err)
		return
	}
	// A multipart sample was saved as the JSON of its fields.
	mediaType := sample.ContentType
	if strings.HasPrefix(mediaType, "multipart/") {
		mediaType = "application/json"
	}
	writeJSON(w, http.StatusOK, map[string]any{
		"received_at": sample.ReceivedAt,
		"body":        sample.Body,
		"fields":      sampleFields(parseWebhookBody(mediaType, []byte(sample.Body)).doc),
	})
}

func (s *Server) handleSetMapping(w http.ResponseWriter, r *http.Request) {
	if _, ok := s.adminAuth(w, r, true); !ok {
		return
	}
	var in store.Mapping
	if !readJSON(w, r, adminBodyLimit, &in) {
		return
	}
	i, err := s.st.SetMapping(r.Context(), r.PathValue("id"), in)
	if err != nil {
		s.storeError(w, "set mapping", err)
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{"integration": i})
}
