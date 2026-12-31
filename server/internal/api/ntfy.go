package api

import (
	"bytes"
	"context"
	"encoding/base64"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"math"
	"mime"
	"net/http"
	"strconv"
	"strings"
	"time"
	"unicode/utf8"

	"recapito/server/internal/limit"
	"recapito/server/internal/model"
	"recapito/server/internal/richtext"
	"recapito/server/internal/secret"
	"recapito/server/internal/store"
)

// ntfy receiver: publishing with POST/PUT to /{topic} (headers, query
// parameters or the JSON form at "/"), and reading the integration's own
// topic as a JSON stream or a poll with "since".

// ntfyCodes are ntfy's own error codes, so clients that parse "code" keep working.
var ntfyCodes = map[int]int{
	http.StatusBadRequest:            40000,
	http.StatusForbidden:             40301,
	http.StatusRequestEntityTooLarge: 41301,
	http.StatusTooManyRequests:       42908,
	http.StatusInternalServerError:   50001,
	http.StatusServiceUnavailable:    50301,
}

const ntfyCodeInvalidPriority = 40007

func ntfyFail(w http.ResponseWriter, status int, msg string) {
	writeJSON(w, status, map[string]any{"code": ntfyCodes[status], "http": status, "error": msg})
}

// attachment reads the option that names a file by its address. An address
// that is not http or https is noted like an option that is not carried out.
func (in *ntfyInput) attachment(address, name string) bool {
	if address == "" {
		return false
	}
	if !safeHTTPURL(address) {
		in.notices = append(in.notices, ntfyIgnoredNotice("attachment", ""))
		return false
	}
	in.files.link(name, address)
	return true
}

// ntfyIgnored lists publish options Recapito does not carry out, with their
// aliases. The message is stored anyway and a fallback notice names each one,
// so the reader sees what the sender asked for: an alert is never lost because
// of an option, and never silently changed.
var ntfyIgnored = []struct {
	name    string
	aliases []string
}{
	{"delay", []string{"delay", "x-delay", "at", "x-at", "in", "x-in"}},
	{"email", []string{"email", "x-email", "e-mail", "x-e-mail", "mail", "x-mail", "e"}},
	{"call", []string{"call", "x-call"}},
	{"template", []string{"template", "x-template", "tpl"}},
	{"cache", []string{"cache", "x-cache"}},
	{"firebase", []string{"firebase", "x-firebase"}},
	{"unifiedpush", []string{"unifiedpush", "x-unifiedpush", "up"}},
	{"sequence id", []string{"sequence-id", "x-sequence-id", "sequence_id"}},
}

// ntfyIgnoredNotice words the notice for one ignored option. Only a delay
// shows its value: the reader needs the time that was asked for, while an
// address or a phone number is not theirs to see.
func ntfyIgnoredNotice(name, value string) string {
	if name == "delay" {
		value = hookTruncate(strings.Join(strings.Fields(strings.ToValidUTF8(value, "")), " "), maxTagRune)
		return "ntfy delay was not applied, delivered at once; requested: " + value
	}
	return "ntfy " + name + " was received and not applied"
}

// ntfySplit cuts s at any rune of seps that is outside quotes. A quote opens
// only where a value starts (after the start, "=", "," or ";"), so an
// apostrophe inside an unquoted label does not swallow the rest. Inside a
// quoted value a backslash makes the next rune literal, so an escaped quote
// does not close it; outside quotes a backslash is an ordinary character, as
// in ntfy. ok is false when a quote is never closed.
func ntfySplit(s, seps string) (parts []string, ok bool) {
	var quote rune
	escaped := false
	start := 0
	prev := ';'
	for i, r := range s {
		switch {
		case quote != 0:
			switch {
			case escaped:
				escaped = false
			case r == '\\':
				escaped = true
			case r == quote:
				quote = 0
			}
		case (r == '"' || r == '\'') && strings.ContainsRune("=,;\n", prev):
			quote = r
		case strings.ContainsRune(seps, r):
			parts = append(parts, s[start:i])
			start = i + utf8.RuneLen(r)
		}
		if r != ' ' && r != '\t' {
			prev = r
		}
	}
	return append(parts, s[start:]), quote == 0
}

// ntfyActionKind returns the kind of one header-form action: the value of the
// last "action=" field, which wins as in ntfy when a kind is repeated,
// otherwise the first field when it is bare. ok is false for an unfinished quote.
func ntfyActionKind(entry string) (kind string, ok bool) {
	fields, ok := ntfySplit(entry, ",")
	if !ok {
		return "", false
	}
	named := false
	for _, f := range fields {
		if k, v, has := strings.Cut(f, "="); has && strings.EqualFold(strings.TrimSpace(k), "action") {
			kind, named = strings.ToLower(strings.Trim(strings.TrimSpace(v), `"'`)), true
		}
	}
	if named {
		return kind, true
	}
	first := strings.TrimSpace(fields[0])
	if strings.Contains(first, "=") {
		return "", true
	}
	return strings.ToLower(strings.Trim(first, `"'`)), true
}

// ntfyActionCount counts the entries of an actions option, in the JSON form
// or the header form ("view, Label, URL; ..." or "action=view, label=...").
// ok is false when any entry is not a view action. An empty list in either
// spelling is zero entries, which means the option was not sent.
func ntfyActionCount(jsonList []byte, header string) (n int, ok bool) {
	header = strings.TrimSpace(header)
	if jsonList == nil && strings.HasPrefix(header, "[") {
		jsonList = []byte(header)
	}
	if jsonList != nil {
		var list []struct {
			Action string `json:"action"`
		}
		if json.Unmarshal(jsonList, &list) != nil {
			return 0, false
		}
		for _, a := range list {
			if !strings.EqualFold(strings.TrimSpace(a.Action), "view") {
				return 0, false
			}
		}
		return len(list), true
	}
	entries, ok := ntfySplit(header, ";\n")
	if !ok {
		return 0, false
	}
	for _, e := range entries {
		if strings.TrimSpace(e) == "" {
			continue
		}
		if kind, ok := ntfyActionKind(e); !ok || kind != "view" {
			return 0, false
		}
		n++
	}
	return n, true
}

func ntfyTruthy(v string) bool {
	switch strings.ToLower(strings.TrimSpace(v)) {
	case "1", "yes", "true", "y":
		return true
	}
	return false
}

// ntfyReceivedOptions builds the fallback notice for options that were
// accepted and not applied; it names only what the sender really sent.
func ntfyReceivedOptions(icon, actions string) []string {
	var got []string
	if icon != "" {
		got = append(got, "icon")
	}
	if actions != "" {
		got = append(got, actions)
	}
	if len(got) == 0 {
		return nil
	}
	return []string{"ntfy " + strings.Join(got, ", ") + " were received and not applied"}
}

// ntfyActionsWord names an actions option for the notice: "view actions" when
// it only opens links, "actions" for any other or unreadable list, "" for none.
// No action is ever carried out.
func ntfyActionsWord(jsonList []byte, header string) string {
	n, viewOnly := ntfyActionCount(jsonList, header)
	switch {
	case !viewOnly:
		return "actions"
	case n > 0:
		return "view actions"
	}
	return ""
}

const (
	maxTags    = 20
	maxTagRune = 64
)

// ntfyCredential returns the token a request carries: a Bearer token, or the
// password of a Basic header (ntfy documents ":token" with an empty username).
func ntfyCredential(r *http.Request) string {
	if t := bearer(r); t != "" {
		return t
	}
	h := r.Header.Get("Authorization")
	if len(h) > 6 && strings.EqualFold(h[:6], "basic ") {
		raw, err := base64.StdEncoding.DecodeString(strings.TrimSpace(h[6:]))
		if err != nil {
			return ""
		}
		if _, pass, ok := strings.Cut(string(raw), ":"); ok {
			return pass
		}
	}
	return ""
}

// ntfyAuth resolves the integration of a request's credential. A missing,
// unknown or wrong-protocol credential gets ntfy's 403, as ntfy does under deny-all.
func (s *Server) ntfyAuth(w http.ResponseWriter, r *http.Request) (store.Integration, string, bool) {
	tok := ntfyCredential(r)
	if !secret.HasPrefix(tok, secret.PrefixSource) {
		s.ntfyDeny(w, r)
		return store.Integration{}, "", false
	}
	integ, err := s.st.IntegrationByCredential(r.Context(), tok)
	if err != nil {
		if errors.Is(err, store.ErrNotFound) {
			s.ntfyDeny(w, r)
		} else {
			s.receiverStoreError(w, "ntfy lookup", err, ntfyFail)
		}
		return store.Integration{}, "", false
	}
	if integ.Protocol != string(model.ProtocolNtfy) {
		s.ntfyDeny(w, r)
		return store.Integration{}, "", false
	}
	if !integ.Enabled {
		ntfyFail(w, http.StatusForbidden, "forbidden: integration is disabled")
		return store.Integration{}, "", false
	}
	return integ, tok, true
}

func (s *Server) ntfyDeny(w http.ResponseWriter, r *http.Request) {
	if ok, wait := s.checkFailed(r, ntfyCredential(r) != ""); !ok {
		receiverRateLimited(w, wait, ntfyFail)
		return
	}
	ntfyFail(w, http.StatusForbidden, "forbidden")
}

// ntfyParams merges header and query-string options, keys lower-cased. ntfy
// accepts every option in both places. Header values are RFC 2047-decoded.
func ntfyParams(r *http.Request) map[string][]string {
	out := map[string][]string{}
	dec := new(mime.WordDecoder)
	for k, vs := range r.Header {
		for _, v := range vs {
			if d, err := dec.DecodeHeader(v); err == nil {
				v = d
			}
			out[strings.ToLower(k)] = append(out[strings.ToLower(k)], v)
		}
	}
	for k, vs := range r.URL.Query() {
		out[strings.ToLower(k)] = append(out[strings.ToLower(k)], vs...)
	}
	return out
}

// ntfyPick returns the value an option carries under any of its aliases: the
// first one, in the order given, as ntfy does. A different value under another
// alias is reported in notices.
func ntfyPick(p map[string][]string, notices *[]string, option string, aliases ...string) string {
	var val string
	for _, a := range aliases {
		for _, v := range p[a] {
			v = strings.TrimSpace(v)
			if v == "" {
				continue
			}
			if val != "" && !strings.EqualFold(val, v) {
				*notices = append(*notices, "ntfy "+option+" was sent more than once; the first value was used")
				return val
			}
			if val == "" {
				val = v
			}
		}
	}
	return val
}

// ntfyInput is a publish request after parsing, before validation.
type ntfyInput struct {
	topic, title, message, priority, click string
	tags                                   []string
	markdown                               bool
	files                                  *fileIntake
	notices                                []string
}

func splitTags(raw string) []string {
	var tags []string
	for _, t := range strings.Split(raw, ",") {
		if t = strings.TrimSpace(t); t != "" {
			tags = append(tags, t)
		}
	}
	return tags
}

// handleNtfyPublish serves POST and PUT /{topic}.
func (s *Server) handleNtfyPublish(w http.ResponseWriter, r *http.Request) {
	integ, tok, ok := s.ntfyAuth(w, r)
	if !ok {
		return
	}
	if r.PathValue("topic") != integ.Topic {
		s.ntfyDeny(w, r)
		return
	}
	if ok, wait := s.sourceRL.Allow(integ.ID); !ok {
		receiverRateLimited(w, wait, ntfyFail)
		return
	}
	p := ntfyParams(r)
	in := ntfyInput{topic: integ.Topic, files: s.newIntake(r.Context())}
	for _, o := range ntfyIgnored {
		for _, a := range o.aliases {
			if v := strings.TrimSpace(strings.Join(p[a], " ")); v != "" {
				in.notices = append(in.notices, ntfyIgnoredNotice(o.name, v))
				break
			}
		}
	}
	icon := ntfyPick(p, &in.notices, "icon", "icon", "x-icon")
	in.markdown = ntfyTruthy(ntfyPick(p, &in.notices, "markdown", "markdown", "x-markdown", "md"))
	acts := ntfyPick(p, &in.notices, "actions", "actions", "x-actions", "action")
	in.title = ntfyPick(p, &in.notices, "title", "title", "x-title", "t")
	in.priority = ntfyPick(p, &in.notices, "priority", "priority", "x-priority", "prio", "p")
	in.tags = splitTags(ntfyPick(p, &in.notices, "tags", "tags", "x-tags", "tag", "ta"))
	in.click = ntfyPick(p, &in.notices, "click", "click", "x-click")
	in.message = ntfyPick(p, &in.notices, "message", "message", "x-message", "m")
	fileName := ntfyPick(p, &in.notices, "filename", "filename", "x-filename", "file", "f")
	if in.attachment(ntfyPick(p, &in.notices, "attachment", "attach", "x-attach", "a"), fileName) {
		fileName = "" // it names the linked file, and the body is the message
	}
	in.notices = append(in.notices, ntfyReceivedOptions(icon, ntfyActionsWord(nil, acts))...)

	body, isFile, err := s.ntfyBody(w, r, in, fileName)
	if err != nil {
		s.ntfyBodyError(w, err)
		return
	}
	switch {
	case isFile:
		if in.message == "" {
			in.message = string(body)
		}
		if in.message == "" && in.title == "" {
			in.message = "You received a file: " + filesText(in.files.names, in.files.count) // ntfy's own wording
		}
	case strings.TrimSpace(string(body)) != "":
		if in.message != "" && in.message != string(body) {
			in.notices = append(in.notices, "ntfy message was sent both as an option and as the body; the body was used")
		}
		in.message = string(body)
	}
	in.notices = append(in.notices, in.files.notices("ntfy attachment was not stored")...)
	s.ntfyStore(w, r, integ, tok, in)
}

// ntfyBody reads a publish body, which is the message text or, as in
// "curl -T photo.jpg", a file, which goes to in.files. A body is a file when
// the request names it, or when it is not text and it is an image or the
// request has a title or a message. A file that is a short text is returned
// too. Anything else that is not text, or too long, is an error.
func (s *Server) ntfyBody(w http.ResponseWriter, r *http.Request, in ntfyInput, name string) (body []byte, isFile bool, err error) {
	limit := max(maxUploadBytes, s.cfg.MaxBodyBytes)
	if r.ContentLength > limit {
		return nil, false, errBodyTooLarge
	}
	rd := http.MaxBytesReader(w, r.Body, limit)
	body, err = io.ReadAll(io.LimitReader(rd, s.cfg.MaxBodyBytes+1))
	if err != nil {
		return nil, false, err
	}
	long := int64(len(body)) > s.cfg.MaxBodyBytes
	text := body
	if long {
		// The cut may fall inside a character; that alone does not make it binary.
		for n := 0; n < utf8.UTFMax-1 && !utf8.Valid(text); n++ {
			text = text[:len(text)-1]
		}
	}
	binary := !utf8.Valid(text)
	switch {
	case name != "" && len(body) > 0, binary && (in.title != "" || in.message != "" || imageType(body) != ""):
		if err := in.files.take(name, io.MultiReader(bytes.NewReader(body), rd)); err != nil {
			return nil, false, err
		}
		if binary || long || utf8.RuneCount(body) > maxTextRunes {
			body = nil
		}
		return body, true, nil
	case long:
		return nil, false, errBodyTooLarge
	case binary:
		return nil, false, errNotText
	}
	return body, false, nil
}

var errNotText = errors.New("message body must be UTF-8 text")

// handleNtfyPublishJSON serves the JSON publish form: POST or PUT / with the
// topic in the body, which is what apps such as Uptime Kuma send.
func (s *Server) handleNtfyPublishJSON(w http.ResponseWriter, r *http.Request) {
	integ, tok, ok := s.ntfyAuth(w, r)
	if !ok {
		return
	}
	if ok, wait := s.sourceRL.Allow(integ.ID); !ok {
		receiverRateLimited(w, wait, ntfyFail)
		return
	}
	body, err := s.readBody(w, r)
	if err != nil {
		s.ntfyBodyError(w, err)
		return
	}
	var raw map[string]json.RawMessage
	if err := json.Unmarshal(body, &raw); err != nil {
		ntfyFail(w, http.StatusBadRequest, "request body must be one JSON object")
		return
	}
	set := func(name string) (json.RawMessage, bool) {
		v, ok := raw[name]
		return v, ok && present(v) && string(v) != `""`
	}
	var notices []string
	for _, o := range ntfyIgnored {
		for _, a := range o.aliases {
			v, ok := set(a)
			if !ok {
				continue
			}
			var str string
			if json.Unmarshal(v, &str) != nil {
				str = string(v)
			}
			notices = append(notices, ntfyIgnoredNotice(o.name, str))
			break
		}
	}
	var icon string
	var markdown bool
	if v, ok := set("icon"); ok && json.Unmarshal(v, &icon) != nil {
		ntfyFail(w, http.StatusBadRequest, "invalid JSON field type: icon must be a string")
		return
	}
	if v, ok := set("markdown"); ok && json.Unmarshal(v, &markdown) != nil {
		ntfyFail(w, http.StatusBadRequest, "invalid JSON field type: markdown must be true or false")
		return
	}
	actions := ""
	if v, ok := set("actions"); ok {
		actions = ntfyActionsWord(v, "")
	}
	notices = append(notices, ntfyReceivedOptions(icon, actions)...)
	var j struct {
		Topic    string   `json:"topic"`
		Message  string   `json:"message"`
		Title    string   `json:"title"`
		Tags     []string `json:"tags"`
		Priority *int     `json:"priority"`
		Click    string   `json:"click"`
	}
	if err := json.Unmarshal(body, &j); err != nil {
		ntfyFail(w, http.StatusBadRequest, "invalid JSON field type: "+err.Error())
		return
	}
	if j.Topic != integ.Topic {
		s.ntfyDeny(w, r)
		return
	}
	in := ntfyInput{files: s.newIntake(r.Context()), topic: j.Topic, title: j.Title, message: j.Message, tags: j.Tags, click: j.Click, markdown: markdown, notices: notices}
	if v, ok := set("attach"); ok {
		// A value that is not a string is no address, and must not cost the alert.
		var address, name string
		if json.Unmarshal(v, &address) != nil {
			address = string(v)
		}
		_ = json.Unmarshal(raw["filename"], &name)
		in.attachment(strings.TrimSpace(address), name)
	}
	if j.Priority != nil {
		in.priority = strconv.Itoa(*j.Priority)
	}
	s.ntfyStore(w, r, integ, tok, in)
}

func (s *Server) ntfyBodyError(w http.ResponseWriter, err error) {
	if isTooLarge(err) {
		ntfyFail(w, http.StatusRequestEntityTooLarge, "request body too large")
		return
	}
	if errors.Is(err, errNotText) {
		ntfyFail(w, http.StatusBadRequest, errNotText.Error())
		return
	}
	ntfyFail(w, http.StatusBadRequest, "request body could not be read")
}

// ntfyTags keeps the tags within the limits: at most maxTags, each at most
// maxTagRune characters.
func ntfyTags(in, notices []string) ([]string, []string) {
	var out []string
	changed := false
	for _, t := range in {
		t = strings.TrimSpace(strings.ToValidUTF8(t, "\uFFFD"))
		if t == "" {
			continue
		}
		if len(out) == maxTags {
			changed = true
			break
		}
		if utf8.RuneCountInString(t) > maxTagRune {
			t, changed = hookTruncate(t, maxTagRune), true
		}
		out = append(out, t)
	}
	if changed {
		notices = append(notices, fmt.Sprintf("tags were cut to %d, of %d characters each at most", maxTags, maxTagRune))
	}
	return out, notices
}

// ntfyStore validates in, saves it and answers with ntfy's message object.
func (s *Server) ntfyStore(w http.ResponseWriter, r *http.Request, integ store.Integration, tok string, in ntfyInput) {
	prio, err := model.ParseNtfyPriority(in.priority)
	if err != nil {
		writeJSON(w, http.StatusBadRequest, map[string]any{"code": ntfyCodeInvalidPriority, "http": 400, "error": "invalid priority parameter"})
		return
	}
	if utf8.RuneCountInString(in.message) > maxTextRunes {
		ntfyFail(w, http.StatusRequestEntityTooLarge, "message too long")
		return
	}
	// A header in another encoding loses only the bytes that are not UTF-8.
	in.message = strings.ToValidUTF8(in.message, "\uFFFD")
	title, notices := shortenTitle(strings.TrimSpace(strings.ToValidUTF8(in.title, "\uFFFD")), in.notices)
	in.tags, notices = ntfyTags(in.tags, notices)
	if in.click != "" && !safeHTTPURL(in.click) {
		in.click = ""
		notices = append(notices, "ntfy click link was dropped: only http and https links are kept")
	}
	// ntfy would answer an empty message with "triggered"; Recapito refuses it
	// so a sender's mistake is not stored as a notification.
	if strings.TrimSpace(in.message) == "" && title == "" {
		ntfyFail(w, http.StatusBadRequest, "message or title is required")
		return
	}
	text := richtext.Plain(in.message)
	if in.markdown {
		text = richtext.Markdown(in.message)
	}
	msg, err := s.publish(r.Context(), model.Message{
		Source:   model.SourceInfo{IntegrationID: integ.ID, Protocol: model.ProtocolNtfy, Name: integ.Name, Topic: integ.Topic},
		Title:    title,
		Text:     text.Plain,
		Styles:   text.Styles,
		Priority: prio,
		Metadata: model.Metadata{Tags: in.tags, ClickURL: in.click, FallbackNotices: notices},

		Attachments: in.files.kept,
	}, tok)
	if err != nil {
		if errors.Is(err, store.ErrNotFound) {
			// Rotated, disabled or deleted between the check and the commit.
			s.ntfyDeny(w, r)
			return
		}
		s.receiverStoreError(w, "ntfy store", err, ntfyFail)
		return
	}
	set, err := s.st.Settings(r.Context())
	if err != nil {
		// The message is saved; only the expiry hint is missing.
		set.RetentionHours = store.DefaultRetentionHours
	}
	msg.Text = in.message // the answer repeats what was sent
	writeJSON(w, http.StatusOK, ntfyWire(msg, set.RetentionHours))
}

// ntfyWire renders a message as ntfy's message object. priority is left out
// at the default, as ntfy does; Recapito ids are opaque strings like ntfy's.
func ntfyWire(m model.Message, retentionHours int) map[string]any {
	out := map[string]any{
		"id":      m.ID,
		"time":    m.ReceivedAt.Unix(),
		"expires": m.ReceivedAt.Add(time.Duration(retentionHours) * time.Hour).Unix(),
		"event":   "message",
		"topic":   m.Source.Topic,
		"message": m.Text,
	}
	if m.Title != "" {
		out["title"] = m.Title
	}
	if v := m.Priority.Original.Value; v != nil && *v != 3 {
		out["priority"] = *v
	}
	if len(m.Metadata.Tags) > 0 {
		out["tags"] = m.Metadata.Tags
	}
	if m.Metadata.ClickURL != "" {
		out["click"] = m.Metadata.ClickURL
	}
	return out
}

// ntfySince says which stored messages a subscription starts with.
type ntfySince struct {
	replay bool
	filter store.MessageFilter
}

// resolveSince interprets ntfy's "since": all, latest, a duration such as 10m
// or 2d, a Unix timestamp, or a message id. An id that is no longer stored
// means everything retained, so a client that was away longer than retention
// gets what is left and deduplicates by id.
func (s *Server) resolveSince(ctx context.Context, integ store.Integration, raw string, poll bool) (ntfySince, error) {
	f := store.MessageFilter{IntegrationID: integ.ID, Limit: 200}
	raw = strings.TrimSpace(raw)
	if raw == "" {
		return ntfySince{replay: poll, filter: f}, nil
	}
	switch strings.ToLower(raw) {
	case "all":
		return ntfySince{replay: true, filter: f}, nil
	case "none":
		return ntfySince{}, nil
	case "latest":
		g := f
		g.BeforeCursor, g.Limit = math.MaxInt64, 1
		page, err := s.st.List(ctx, g)
		if err != nil || len(page.Messages) == 0 {
			return ntfySince{}, err
		}
		f.AfterCursor = page.Messages[0].Cursor - 1
		return ntfySince{replay: true, filter: f}, nil
	}
	if strings.HasPrefix(raw, "msg_") {
		cur, err := s.st.CursorByID(ctx, raw)
		if errors.Is(err, store.ErrNotFound) {
			return ntfySince{replay: true, filter: f}, nil
		}
		f.AfterCursor = cur
		return ntfySince{replay: true, filter: f}, err
	}
	if n, err := strconv.ParseInt(raw, 10, 64); err == nil && n >= 0 {
		f.ReceivedSince = time.Unix(n, 0)
		return ntfySince{replay: true, filter: f}, nil
	}
	d, err := parseSinceDuration(raw)
	if err != nil {
		return ntfySince{}, errors.New("invalid since parameter: use all, latest, a duration like 10m or 2d, a Unix timestamp or a message id")
	}
	f.ReceivedSince = s.now().Add(-d)
	return ntfySince{replay: true, filter: f}, nil
}

func parseSinceDuration(raw string) (time.Duration, error) {
	if days, ok := strings.CutSuffix(raw, "d"); ok {
		n, err := strconv.Atoi(days)
		if err != nil || n < 0 || n > 3650 {
			return 0, errors.New("bad duration")
		}
		return time.Duration(n) * 24 * time.Hour, nil
	}
	d, err := time.ParseDuration(raw)
	if err != nil || d < 0 {
		return 0, errors.New("bad duration")
	}
	return d, nil
}

// handleNtfySubscribe serves GET /{topic}/json: a stream of JSON lines, or one
// batch with poll=1. The integration's own credential reads only its own
// topic; phones use the private API instead.
func (s *Server) handleNtfySubscribe(w http.ResponseWriter, r *http.Request) {
	integ, tok, ok := s.ntfyAuth(w, r)
	if !ok {
		return
	}
	if r.PathValue("topic") != integ.Topic {
		s.ntfyDeny(w, r)
		return
	}
	if !s.budgetWith(w, s.readerRL, "int:"+integ.ID, ntfyFail) {
		return
	}
	q := r.URL.Query()
	poll := false
	switch strings.ToLower(q.Get("poll")) {
	case "1", "true", "yes":
		poll = true
	}
	since, err := s.resolveSince(r.Context(), integ, q.Get("since"), poll)
	if err != nil {
		if store.IsUnavailable(err) || !strings.HasPrefix(err.Error(), "invalid since") {
			s.receiverStoreError(w, "ntfy since", err, ntfyFail)
			return
		}
		ntfyFail(w, http.StatusBadRequest, err.Error())
		return
	}
	set, err := s.st.Settings(r.Context())
	if err != nil {
		s.receiverStoreError(w, "ntfy settings", err, ntfyFail)
		return
	}
	h := w.Header()
	h.Set("Content-Type", "application/x-ndjson; charset=utf-8")
	if poll {
		w.WriteHeader(http.StatusOK)
		enc := json.NewEncoder(w)
		if !since.replay {
			return
		}
		f := since.filter
		for {
			page, err := s.st.List(r.Context(), f)
			if err != nil {
				return
			}
			for _, m := range page.Messages {
				if enc.Encode(ntfyWire(m, set.RetentionHours)) != nil {
					return
				}
				f.AfterCursor = m.Cursor
			}
			if !page.HasMore {
				return
			}
		}
	}
	s.ntfyStream(w, r, integ, tok, since, set.RetentionHours)
}

func (s *Server) budgetWith(w http.ResponseWriter, rl *limit.Keyed, key string, fail failFunc) bool {
	if ok, wait := rl.Allow(key); !ok {
		receiverRateLimited(w, wait, fail)
		return false
	}
	return true
}

func ntfyIntegrationKey(id string) string { return "int:" + id }

func (s *Server) ntfyStream(w http.ResponseWriter, r *http.Request, integ store.Integration, tok string, since ntfySince, retention int) {
	release, ok := s.streams.Acquire(ntfyIntegrationKey(integ.ID))
	if !ok {
		w.Header().Set("Retry-After", "30")
		ntfyFail(w, http.StatusTooManyRequests, "too many open streams")
		return
	}
	defer release()

	// Subscribing and reading the latest cursor under pubMu orders them with
	// commits, so a message is either replayed or queued for the stream, never lost.
	s.pubMu.Lock()
	sub := s.hub.Subscribe(ntfyIntegrationKey(integ.ID))
	_, latest, err := s.st.Bounds(r.Context())
	s.pubMu.Unlock()
	defer s.hub.Unsubscribe(sub)
	if err != nil {
		s.receiverStoreError(w, "ntfy bounds", err, ntfyFail)
		return
	}
	authorized := func() bool {
		cur, err := s.st.IntegrationByCredential(r.Context(), tok)
		return err == nil && cur.ID == integ.ID && cur.Enabled
	}
	if !authorized() {
		s.ntfyDeny(w, r)
		return
	}

	rc := http.NewResponseController(w)
	_ = rc.SetReadDeadline(time.Time{})
	w.Header().Set("X-Accel-Buffering", "no")
	w.WriteHeader(http.StatusOK)
	send := func(v any) bool {
		b, _ := json.Marshal(v)
		_ = rc.SetWriteDeadline(time.Now().Add(streamWriteTimeout))
		_, err := w.Write(append(b, '\n'))
		return err == nil && rc.Flush() == nil
	}
	control := func(event string) map[string]any {
		id, _ := secret.NewID("")
		return map[string]any{"id": id, "time": s.now().Unix(), "event": event, "topic": integ.Topic}
	}
	if !send(control("open")) {
		return
	}
	lastSent := latest
	if since.replay {
		f := since.filter
		lastSent = f.AfterCursor
		for replaying := true; replaying; {
			page, err := s.st.List(r.Context(), f)
			if err != nil {
				return
			}
			for _, m := range page.Messages {
				if m.Cursor > latest {
					replaying = false
					break
				}
				select {
				case <-sub.Done:
					return
				default:
				}
				if !authorized() || !send(ntfyWire(m, retention)) {
					return
				}
				lastSent, f.AfterCursor = m.Cursor, m.Cursor
			}
			replaying = replaying && page.HasMore
		}
		if lastSent < latest {
			lastSent = latest
		}
	}

	tick := time.NewTicker(s.cfg.HeartbeatInterval)
	defer tick.Stop()
	for {
		select {
		case <-r.Context().Done():
			return
		case <-sub.Done:
			return
		case e := <-sub.C:
			if e.Kind != "message" || e.Cursor <= lastSent {
				continue
			}
			var m model.Message
			if json.Unmarshal(e.Payload, &m) != nil || m.Source.IntegrationID != integ.ID {
				continue
			}
			lastSent = e.Cursor
			if !authorized() || !send(ntfyWire(m, retention)) {
				return
			}
		case <-tick.C:
			if !authorized() || !send(control("keepalive")) {
				return
			}
		}
	}
}
