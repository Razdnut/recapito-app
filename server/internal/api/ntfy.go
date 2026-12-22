package api

import (
	"context"
	"encoding/base64"
	"encoding/json"
	"errors"
	"fmt"
	"math"
	"mime"
	"net/http"
	"strconv"
	"strings"
	"time"
	"unicode/utf8"

	"recapito/server/internal/limit"
	"recapito/server/internal/model"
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

// ntfyUnsupported lists publish options Recapito does not implement. Each is
// refused with a 400 naming it, because dropping one silently would change
// what the sender believes it asked for (a delay, an attachment, an action button).
var ntfyUnsupported = []string{
	"attach", "x-attach", "a", "filename", "x-filename", "file", "f",
	"delay", "x-delay", "at", "in",
	"email", "x-email", "e-mail", "mail", "e", "call", "x-call",
	"template", "x-template", "tpl", "cache", "x-cache", "firebase", "x-firebase",
	"unifiedpush", "x-unifiedpush", "up", "sequence-id", "x-sequence-id",
}

// ntfyJSONUnsupported are the JSON-publish fields matching ntfyUnsupported.
var ntfyJSONUnsupported = []string{"attach", "filename", "delay", "email", "call", "template", "sequence_id"}

// Icon, markdown and view actions are accepted (Uptime Kuma sends a view
// action for every monitor with a URL). The text is stored as sent, the icon
// URL and action details are discarded, and the message's metadata records a
// fallback notice. Any other action kind, which would act on the sender's
// behalf, stays refused.
const ntfyActionsError = "unsupported ntfy option: actions (only view actions are accepted)"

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
func ntfyReceivedOptions(icon string, markdown, actions bool) []string {
	var got []string
	if icon != "" {
		got = append(got, "icon")
	}
	if markdown {
		got = append(got, "markdown")
	}
	if actions {
		got = append(got, "view actions")
	}
	if len(got) == 0 {
		return nil
	}
	return []string{"ntfy " + strings.Join(got, ", ") + " were received and not applied"}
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
	if ok, wait := s.authFail.Allow(s.clientIP(r)); !ok {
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

// ntfyPick returns the value an option carries under any of its aliases.
// Different values under two aliases are refused instead of one silently
// winning, so a sender never gets a priority it did not intend.
func ntfyPick(p map[string][]string, option string, aliases ...string) (string, error) {
	var val string
	for _, a := range aliases {
		for _, v := range p[a] {
			v = strings.TrimSpace(v)
			if v == "" {
				continue
			}
			if val != "" && !strings.EqualFold(val, v) {
				return "", fmt.Errorf("conflicting values for %s", option)
			}
			if val == "" {
				val = v
			}
		}
	}
	return val, nil
}

// ntfyInput is a publish request after parsing, before validation.
type ntfyInput struct {
	topic, title, message, priority, click string
	tags                                   []string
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
	for _, name := range ntfyUnsupported {
		if len(p[name]) > 0 && strings.TrimSpace(strings.Join(p[name], "")) != "" {
			ntfyFail(w, http.StatusBadRequest, "unsupported ntfy option: "+name)
			return
		}
	}
	icon, err := ntfyPick(p, "icon", "icon", "x-icon")
	if err != nil {
		ntfyFail(w, http.StatusBadRequest, err.Error())
		return
	}
	if icon != "" && !safeHTTPURL(icon) {
		ntfyFail(w, http.StatusBadRequest, "invalid icon URL: only http and https URLs are allowed")
		return
	}
	md, err := ntfyPick(p, "markdown", "markdown", "x-markdown", "md")
	if err != nil {
		ntfyFail(w, http.StatusBadRequest, err.Error())
		return
	}
	acts, err := ntfyPick(p, "actions", "actions", "x-actions", "action")
	if err != nil {
		ntfyFail(w, http.StatusBadRequest, err.Error())
		return
	}
	nActs, viewOnly := ntfyActionCount(nil, acts)
	if !viewOnly {
		ntfyFail(w, http.StatusBadRequest, ntfyActionsError)
		return
	}
	body, err := s.readBody(w, r)
	if err != nil {
		s.ntfyBodyError(w, err)
		return
	}
	in := ntfyInput{topic: integ.Topic, notices: ntfyReceivedOptions(icon, ntfyTruthy(md), nActs > 0)}
	if in.title, err = ntfyPick(p, "title", "title", "x-title", "t"); err == nil {
		if in.priority, err = ntfyPick(p, "priority", "priority", "x-priority", "prio", "p"); err == nil {
			var tags string
			if tags, err = ntfyPick(p, "tags", "tags", "x-tags", "tag", "ta"); err == nil {
				in.tags = splitTags(tags)
				if in.click, err = ntfyPick(p, "click", "click", "x-click"); err == nil {
					in.message, err = ntfyPick(p, "message", "message", "x-message", "m")
				}
			}
		}
	}
	if err != nil {
		ntfyFail(w, http.StatusBadRequest, err.Error())
		return
	}
	if in.message != "" && strings.TrimSpace(string(body)) != "" {
		ntfyFail(w, http.StatusBadRequest, "message given both in the body and in the message option")
		return
	}
	if in.message == "" {
		if !validText(string(body)) {
			ntfyFail(w, http.StatusBadRequest, "message body must be UTF-8 text")
			return
		}
		in.message = string(body)
	}
	s.ntfyStore(w, r, integ, tok, in)
}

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
	for _, name := range ntfyJSONUnsupported {
		if v, ok := raw[name]; ok && string(v) != "null" && string(v) != `""` && string(v) != "[]" {
			ntfyFail(w, http.StatusBadRequest, "unsupported ntfy option: "+name)
			return
		}
	}
	var icon string
	var markdown bool
	if v, ok := raw["icon"]; ok && string(v) != "null" {
		if json.Unmarshal(v, &icon) != nil || (icon != "" && !safeHTTPURL(icon)) {
			ntfyFail(w, http.StatusBadRequest, "invalid icon URL: only http and https URLs are allowed")
			return
		}
	}
	if v, ok := raw["markdown"]; ok && string(v) != "null" {
		if json.Unmarshal(v, &markdown) != nil {
			ntfyFail(w, http.StatusBadRequest, "invalid JSON field type: markdown must be true or false")
			return
		}
	}
	hasActions := false
	if v, ok := raw["actions"]; ok && string(v) != "null" {
		n, viewOnly := ntfyActionCount(v, "")
		if !viewOnly {
			ntfyFail(w, http.StatusBadRequest, ntfyActionsError)
			return
		}
		hasActions = n > 0
	}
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
	in := ntfyInput{topic: j.Topic, title: j.Title, message: j.Message, tags: j.Tags, click: j.Click,
		notices: ntfyReceivedOptions(icon, markdown, hasActions)}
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
	ntfyFail(w, http.StatusBadRequest, "request body could not be read")
}

// ntfyStore validates in, saves it and answers with ntfy's message object.
func (s *Server) ntfyStore(w http.ResponseWriter, r *http.Request, integ store.Integration, tok string, in ntfyInput) {
	prio, err := model.ParseNtfyPriority(in.priority)
	if err != nil {
		writeJSON(w, http.StatusBadRequest, map[string]any{"code": ntfyCodeInvalidPriority, "http": 400, "error": "invalid priority parameter"})
		return
	}
	title := strings.TrimSpace(in.title)
	switch {
	case utf8.RuneCountInString(title) > maxTitleRunes:
		ntfyFail(w, http.StatusBadRequest, "title too long")
		return
	case utf8.RuneCountInString(in.message) > maxTextRunes:
		ntfyFail(w, http.StatusRequestEntityTooLarge, "message too long")
		return
	case !validText(title) || !validText(in.message):
		ntfyFail(w, http.StatusBadRequest, "title and message must be UTF-8 text")
		return
	case len(in.tags) > maxTags:
		ntfyFail(w, http.StatusBadRequest, "too many tags")
		return
	}
	for i, t := range in.tags {
		if t = strings.TrimSpace(t); t == "" || utf8.RuneCountInString(t) > maxTagRune || !validText(t) {
			ntfyFail(w, http.StatusBadRequest, "invalid tag")
			return
		}
		in.tags[i] = t
	}
	if in.click != "" && !safeHTTPURL(in.click) {
		ntfyFail(w, http.StatusBadRequest, "invalid click URL: only http and https URLs are allowed")
		return
	}
	// ntfy would answer an empty message with "triggered"; Recapito refuses it
	// so a sender's mistake is not stored as a notification.
	if strings.TrimSpace(in.message) == "" && title == "" {
		ntfyFail(w, http.StatusBadRequest, "message or title is required")
		return
	}
	msg, err := s.publish(r.Context(), model.Message{
		Source:   model.SourceInfo{IntegrationID: integ.ID, Protocol: model.ProtocolNtfy, Name: integ.Name, Topic: integ.Topic},
		Title:    title,
		Text:     in.message,
		Priority: prio,
		Metadata: model.Metadata{Tags: in.tags, ClickURL: in.click, FallbackNotices: in.notices},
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
