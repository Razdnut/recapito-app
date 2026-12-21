package prototype

import (
	"crypto/subtle"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"mime"
	"mime/multipart"
	"net/http"
	"net/url"
	"strconv"
	"strings"
	"sync"
	"sync/atomic"
	"time"
	"unicode/utf8"

	"recapito/server/internal/model"
)

const DefaultMaxBodyBytes int64 = 64 * 1024

// Config configures the Piece 1 in-memory receive prototype.
type Config struct {
	NtfyToken     string
	NtfyTopic     string
	GotifyToken   string
	DiscordSecret string
	SlackSecret   string
	MaxBodyBytes  int64
	Now           func() time.Time
}

// Server is an in-memory receive prototype validating inbound protocol parsing,
// priority mapping, and internal message translation for Piece 1.
type Server struct {
	cfg     Config
	mu      sync.RWMutex
	msgs    []model.Message
	nextSeq atomic.Int64
}

// New creates a receive prototype with the given configuration.
func New(cfg Config) *Server {
	if cfg.MaxBodyBytes <= 0 {
		cfg.MaxBodyBytes = DefaultMaxBodyBytes
	}
	if cfg.Now == nil {
		cfg.Now = func() time.Time { return time.Now().UTC() }
	}
	if cfg.NtfyTopic == "" {
		cfg.NtfyTopic = "alerts"
	}
	return &Server{cfg: cfg}
}

// Messages returns a snapshot of all messages stored in memory.
func (s *Server) Messages() []model.Message {
	s.mu.RLock()
	defer s.mu.RUnlock()
	out := make([]model.Message, len(s.msgs))
	copy(out, s.msgs)
	return out
}

// Handler returns the HTTP handler for the prototype endpoints.
func (s *Server) Handler() http.Handler {
	mux := http.NewServeMux()
	mux.HandleFunc("/healthz", s.handleHealthz)
	mux.HandleFunc("/api/v1/messages", s.handleListMessages)
	mux.HandleFunc("/message", s.handleGotify)
	mux.HandleFunc("/hooks/discord/", s.handleDiscord)
	mux.HandleFunc("/hooks/slack/", s.handleSlack)
	mux.HandleFunc("/", s.handleNtfy)
	return mux
}

func (s *Server) appendMessage(msg model.Message) (model.Message, error) {
	seq := s.nextSeq.Add(1)
	msg.Cursor = seq
	if msg.ID == "" {
		msg.ID = fmt.Sprintf("msg_%06d", seq)
	}
	if msg.ReceivedAt.IsZero() {
		msg.ReceivedAt = s.cfg.Now().UTC()
	}
	if err := msg.Validate(); err != nil {
		return model.Message{}, err
	}
	s.mu.Lock()
	s.msgs = append(s.msgs, msg)
	s.mu.Unlock()
	return msg, nil
}

func (s *Server) handleHealthz(w http.ResponseWriter, r *http.Request) {
	if r.Method != http.MethodGet {
		w.WriteHeader(http.StatusMethodNotAllowed)
		return
	}
	writeJSON(w, http.StatusOK, map[string]string{"status": "ok"})
}

func (s *Server) handleListMessages(w http.ResponseWriter, r *http.Request) {
	if r.Method != http.MethodGet {
		w.WriteHeader(http.StatusMethodNotAllowed)
		return
	}
	var after int64
	if raw := strings.TrimSpace(r.URL.Query().Get("after_cursor")); raw != "" {
		v, err := strconv.ParseInt(raw, 10, 64)
		if err != nil || v < 0 {
			writeJSON(w, http.StatusBadRequest, errorEnvelope("invalid_cursor", "Cursor must be a non-negative integer."))
			return
		}
		after = v
	}

	s.mu.RLock()
	var filtered []model.Message
	var oldest int64
	if len(s.msgs) > 0 {
		oldest = s.msgs[0].Cursor
	}
	for _, m := range s.msgs {
		if m.Cursor > after {
			filtered = append(filtered, m)
		}
	}
	s.mu.RUnlock()

	if filtered == nil {
		filtered = []model.Message{}
	}
	nextCursor := after
	if len(filtered) > 0 {
		nextCursor = filtered[len(filtered)-1].Cursor
	}
	writeJSON(w, http.StatusOK, map[string]any{
		"messages":                filtered,
		"next_cursor":             nextCursor,
		"has_more":                false,
		"gap_detected":            false,
		"oldest_available_cursor": oldest,
	})
}

var unsupportedNtfyHeaders = []string{
	"Attach", "X-Attach", "A",
	"Filename", "X-Filename", "File", "F",
	"Delay", "X-Delay", "At", "In",
	"Actions", "X-Actions",
	"Email", "X-Email",
	"Call", "X-Call",
	"Markdown", "X-Markdown", "MD",
}

func (s *Server) handleNtfy(w http.ResponseWriter, r *http.Request) {
	trimmed := strings.TrimPrefix(r.URL.Path, "/")
	if trimmed == "" {
		w.WriteHeader(http.StatusNotFound)
		return
	}

	// GET /{topic}/json?poll=1&since=...
	if r.Method == http.MethodGet && strings.HasSuffix(trimmed, "/json") {
		topic := strings.TrimSuffix(trimmed, "/json")
		if !s.checkBearer(r.Header.Get("Authorization"), s.cfg.NtfyToken) || topic != s.cfg.NtfyTopic {
			writeJSON(w, http.StatusForbidden, map[string]any{
				"code":  40301,
				"http":  http.StatusForbidden,
				"error": "forbidden",
			})
			return
		}
		w.Header().Set("Content-Type", "application/x-ndjson; charset=utf-8")
		w.WriteHeader(http.StatusOK)
		enc := json.NewEncoder(w)
		for _, m := range s.Messages() {
			if m.Source.Protocol != model.ProtocolNtfy || m.Source.Topic != topic {
				continue
			}
			_ = enc.Encode(ntfyWireMessage(m))
		}
		return
	}

	if r.Method != http.MethodPost && r.Method != http.MethodPut {
		w.WriteHeader(http.StatusMethodNotAllowed)
		return
	}

	topic := trimmed
	if strings.Contains(topic, "/") {
		w.WriteHeader(http.StatusNotFound)
		return
	}
	if !s.checkBearer(r.Header.Get("Authorization"), s.cfg.NtfyToken) || topic != s.cfg.NtfyTopic {
		writeJSON(w, http.StatusForbidden, map[string]any{
			"code":  40301,
			"http":  http.StatusForbidden,
			"error": "forbidden",
		})
		return
	}

	for _, h := range unsupportedNtfyHeaders {
		if strings.TrimSpace(r.Header.Get(h)) != "" {
			writeJSON(w, http.StatusBadRequest, map[string]any{
				"code":  40000,
				"http":  http.StatusBadRequest,
				"error": fmt.Sprintf("unsupported ntfy option header: %s", h),
			})
			return
		}
	}

	bodyBytes, err := readLimitedBody(r.Body, s.cfg.MaxBodyBytes)
	if err != nil {
		if errors.Is(err, errBodyTooLarge) {
			writeJSON(w, http.StatusRequestEntityTooLarge, map[string]any{"http": http.StatusRequestEntityTooLarge, "error": "request body too large"})
			return
		}
		writeJSON(w, http.StatusBadRequest, map[string]any{"http": http.StatusBadRequest, "error": "failed to read body"})
		return
	}

	title := firstHeader(r.Header, "Title", "X-Title", "T")
	rawPrio := firstHeader(r.Header, "Priority", "X-Priority", "P")
	rawTags := firstHeader(r.Header, "Tags", "X-Tags", "Tag", "Ta")
	clickURL := firstHeader(r.Header, "Click", "X-Click")

	prio, err := model.ParseNtfyPriority(rawPrio)
	if err != nil {
		writeJSON(w, http.StatusBadRequest, map[string]any{
			"code":  40007,
			"http":  http.StatusBadRequest,
			"error": "invalid request: priority must be 1-5 or min/low/default/high/max/urgent",
		})
		return
	}

	if clickURL != "" && !isSafeHTTPURL(clickURL) {
		writeJSON(w, http.StatusBadRequest, map[string]any{
			"code":  40000,
			"http":  http.StatusBadRequest,
			"error": "invalid click URL: only http and https schemes are allowed",
		})
		return
	}

	var tags []string
	if rawTags != "" {
		for _, t := range strings.Split(rawTags, ",") {
			if st := strings.TrimSpace(t); st != "" {
				tags = append(tags, st)
			}
		}
	}

	text := string(bodyBytes)
	if strings.TrimSpace(text) == "" && strings.TrimSpace(title) == "" {
		writeJSON(w, http.StatusBadRequest, map[string]any{
			"code":  40000,
			"http":  http.StatusBadRequest,
			"error": "message body or title is required",
		})
		return
	}

	saved, err := s.appendMessage(model.Message{
		Source: model.SourceInfo{
			IntegrationID: "proto-ntfy",
			Protocol:      model.ProtocolNtfy,
			Name:          "ntfy",
			Topic:         topic,
		},
		Title:    title,
		Text:     text,
		Priority: prio,
		Metadata: model.Metadata{
			Tags:     tags,
			ClickURL: clickURL,
		},
	})
	if err != nil {
		writeJSON(w, http.StatusBadRequest, map[string]any{"http": http.StatusBadRequest, "error": err.Error()})
		return
	}

	writeJSON(w, http.StatusOK, ntfyWireMessage(saved))
}

func ntfyWireMessage(m model.Message) map[string]any {
	out := map[string]any{
		"id":      m.ID,
		"time":    m.ReceivedAt.Unix(),
		"event":   "message",
		"topic":   m.Source.Topic,
		"message": m.Text,
	}
	if m.Title != "" {
		out["title"] = m.Title
	}
	if m.Priority.Original.Value != nil && *m.Priority.Original.Value != 3 {
		out["priority"] = *m.Priority.Original.Value
	}
	if len(m.Metadata.Tags) > 0 {
		out["tags"] = m.Metadata.Tags
	}
	if m.Metadata.ClickURL != "" {
		out["click"] = m.Metadata.ClickURL
	}
	return out
}

func (s *Server) handleGotify(w http.ResponseWriter, r *http.Request) {
	if r.Method != http.MethodPost {
		w.WriteHeader(http.StatusMethodNotAllowed)
		return
	}

	token := gotifyTokenFromRequest(r)
	if !constantTimeEqual(token, s.cfg.GotifyToken) {
		writeJSON(w, http.StatusUnauthorized, map[string]any{
			"error":            "Unauthorized",
			"errorCode":        http.StatusUnauthorized,
			"errorDescription": "you need to provide a valid access token or user credentials to access this api",
		})
		return
	}

	bodyBytes, err := readLimitedBody(r.Body, s.cfg.MaxBodyBytes)
	if err != nil {
		if errors.Is(err, errBodyTooLarge) {
			writeJSON(w, http.StatusRequestEntityTooLarge, map[string]any{"error": "Payload Too Large", "errorCode": http.StatusRequestEntityTooLarge})
			return
		}
		writeJSON(w, http.StatusBadRequest, map[string]any{"error": "Bad Request", "errorCode": http.StatusBadRequest})
		return
	}

	var title, message string
	priorityVal := 0
	mediaType, _, _ := mime.ParseMediaType(r.Header.Get("Content-Type"))

	switch mediaType {
	case "", "application/json":
		var payload struct {
			Title    string `json:"title"`
			Message  string `json:"message"`
			Priority *int   `json:"priority"`
		}
		if err := json.Unmarshal(bodyBytes, &payload); err != nil {
			writeJSON(w, http.StatusBadRequest, map[string]any{
				"error":            "Bad Request",
				"errorCode":        http.StatusBadRequest,
				"errorDescription": "invalid JSON payload",
			})
			return
		}
		title = payload.Title
		message = payload.Message
		if payload.Priority != nil {
			priorityVal = *payload.Priority
		}
	case "application/x-www-form-urlencoded":
		vals, err := url.ParseQuery(string(bodyBytes))
		if err != nil {
			writeJSON(w, http.StatusBadRequest, map[string]any{"error": "Bad Request", "errorCode": http.StatusBadRequest})
			return
		}
		title = vals.Get("title")
		message = vals.Get("message")
		if rawPrio := strings.TrimSpace(vals.Get("priority")); rawPrio != "" {
			p, err := strconv.Atoi(rawPrio)
			if err != nil {
				writeJSON(w, http.StatusBadRequest, map[string]any{"error": "Bad Request", "errorCode": http.StatusBadRequest, "errorDescription": "priority must be an integer"})
				return
			}
			priorityVal = p
		}
	default:
		writeJSON(w, http.StatusUnsupportedMediaType, map[string]any{"error": "Unsupported Media Type", "errorCode": http.StatusUnsupportedMediaType})
		return
	}

	if strings.TrimSpace(message) == "" {
		writeJSON(w, http.StatusBadRequest, map[string]any{
			"error":            "Bad Request",
			"errorCode":        http.StatusBadRequest,
			"errorDescription": "Field 'message' is required.",
		})
		return
	}

	prio, err := model.MapGotifyPriority(priorityVal)
	if err != nil {
		writeJSON(w, http.StatusBadRequest, map[string]any{
			"error":            "Bad Request",
			"errorCode":        http.StatusBadRequest,
			"errorDescription": err.Error(),
		})
		return
	}

	saved, err := s.appendMessage(model.Message{
		Source: model.SourceInfo{
			IntegrationID: "proto-gotify",
			Protocol:      model.ProtocolGotify,
			Name:          "gotify",
		},
		Title:    title,
		Text:     message,
		Priority: prio,
	})
	if err != nil {
		writeJSON(w, http.StatusBadRequest, map[string]any{"error": "Bad Request", "errorCode": http.StatusBadRequest, "errorDescription": err.Error()})
		return
	}

	writeJSON(w, http.StatusOK, map[string]any{
		"id":       saved.Cursor,
		"appid":    1,
		"message":  saved.Text,
		"title":    saved.Title,
		"priority": priorityVal,
		"date":     saved.ReceivedAt.Format(time.RFC3339Nano),
	})
}

func (s *Server) handleDiscord(w http.ResponseWriter, r *http.Request) {
	if r.Method != http.MethodPost {
		w.WriteHeader(http.StatusMethodNotAllowed)
		return
	}
	secret := strings.TrimPrefix(r.URL.Path, "/hooks/discord/")
	if !constantTimeEqual(secret, s.cfg.DiscordSecret) {
		writeJSON(w, http.StatusUnauthorized, map[string]any{"message": "Invalid Webhook Token", "code": 50027})
		return
	}

	var rawJSON []byte
	mediaType, params, _ := mime.ParseMediaType(r.Header.Get("Content-Type"))
	switch mediaType {
	case "", "application/json":
		b, err := readLimitedBody(r.Body, s.cfg.MaxBodyBytes)
		if err != nil {
			status := http.StatusBadRequest
			if errors.Is(err, errBodyTooLarge) {
				status = http.StatusRequestEntityTooLarge
			}
			writeJSON(w, status, map[string]any{"message": "Invalid body"})
			return
		}
		rawJSON = b
	case "multipart/form-data":
		boundary := params["boundary"]
		if boundary == "" {
			writeJSON(w, http.StatusBadRequest, map[string]any{"message": "Missing multipart boundary"})
			return
		}
		mr := multipart.NewReader(io.LimitReader(r.Body, s.cfg.MaxBodyBytes+1), boundary)
		for {
			part, err := mr.NextPart()
			if errors.Is(err, io.EOF) {
				break
			}
			if err != nil {
				writeJSON(w, http.StatusBadRequest, map[string]any{"message": "Invalid multipart payload"})
				return
			}
			if part.FileName() != "" || strings.HasPrefix(part.FormName(), "files") {
				writeJSON(w, http.StatusBadRequest, map[string]any{"message": "Unsupported Discord webhook feature: file attachments"})
				return
			}
			if part.FormName() == "payload_json" {
				b, err := readLimitedBody(part, s.cfg.MaxBodyBytes)
				if err != nil {
					writeJSON(w, http.StatusRequestEntityTooLarge, map[string]any{"message": "payload_json too large"})
					return
				}
				rawJSON = b
			}
		}
	default:
		writeJSON(w, http.StatusUnsupportedMediaType, map[string]any{"message": "Unsupported content type"})
		return
	}

	var payload struct {
		Content    string `json:"content"`
		Username   string `json:"username"`
		AvatarURL  string `json:"avatar_url"`
		Components []any  `json:"components"`
		Poll       any    `json:"poll"`
		Embeds     []struct {
			Title       string `json:"title"`
			Description string `json:"description"`
			URL         string `json:"url"`
			Color       *int   `json:"color"`
			Fields      []struct {
				Name   string `json:"name"`
				Value  string `json:"value"`
				Inline bool   `json:"inline"`
			} `json:"fields"`
		} `json:"embeds"`
	}
	if err := json.Unmarshal(rawJSON, &payload); err != nil {
		writeJSON(w, http.StatusBadRequest, map[string]any{"message": "Invalid JSON payload"})
		return
	}
	if len(payload.Components) > 0 {
		writeJSON(w, http.StatusBadRequest, map[string]any{"message": "Unsupported Discord webhook feature: components"})
		return
	}
	if payload.Poll != nil {
		writeJSON(w, http.StatusBadRequest, map[string]any{"message": "Unsupported Discord webhook feature: poll"})
		return
	}
	if utf8.RuneCountInString(payload.Content) > 2000 {
		writeJSON(w, http.StatusBadRequest, map[string]any{"message": "Discord content exceeds 2000 character limit"})
		return
	}

	embeds := make([]model.EmbedSummary, 0, len(payload.Embeds))
	var firstEmbedTitle, firstEmbedDesc, firstEmbedURL string
	for _, e := range payload.Embeds {
		if e.URL != "" && !isSafeHTTPURL(e.URL) {
			writeJSON(w, http.StatusBadRequest, map[string]any{"message": "Invalid embed URL scheme"})
			return
		}
		fields := make([]model.EmbedField, 0, len(e.Fields))
		for _, f := range e.Fields {
			fields = append(fields, model.EmbedField{Name: f.Name, Value: f.Value, Inline: f.Inline})
		}
		embeds = append(embeds, model.EmbedSummary{
			Title:       e.Title,
			Description: e.Description,
			URL:         e.URL,
			Color:       e.Color,
			Fields:      fields,
		})
		if firstEmbedTitle == "" && e.Title != "" {
			firstEmbedTitle = e.Title
		}
		if firstEmbedDesc == "" && e.Description != "" {
			firstEmbedDesc = e.Description
		}
		if firstEmbedURL == "" && e.URL != "" {
			firstEmbedURL = e.URL
		}
	}

	title := payload.Username
	if firstEmbedTitle != "" {
		title = firstEmbedTitle
	}
	text := payload.Content
	if strings.TrimSpace(text) == "" {
		text = firstEmbedDesc
	}
	if strings.TrimSpace(text) == "" && len(embeds) == 0 {
		writeJSON(w, http.StatusBadRequest, map[string]any{"message": "Cannot send an empty message"})
		return
	}

	saved, err := s.appendMessage(model.Message{
		Source: model.SourceInfo{
			IntegrationID: "proto-discord",
			Protocol:      model.ProtocolDiscord,
			Name:          "discord",
		},
		Title:    title,
		Text:     text,
		Priority: model.WebhookDefaultPriority(),
		Metadata: model.Metadata{
			ClickURL: firstEmbedURL,
			IconURL:  safeOptionalURL(payload.AvatarURL),
			Embeds:   embeds,
		},
	})
	if err != nil {
		writeJSON(w, http.StatusBadRequest, map[string]any{"message": err.Error()})
		return
	}

	if r.URL.Query().Get("wait") == "true" {
		writeJSON(w, http.StatusOK, map[string]any{
			"id":      saved.ID,
			"content": saved.Text,
		})
		return
	}
	w.WriteHeader(http.StatusNoContent)
}

func (s *Server) handleSlack(w http.ResponseWriter, r *http.Request) {
	if r.Method != http.MethodPost {
		w.WriteHeader(http.StatusMethodNotAllowed)
		return
	}
	secret := strings.TrimPrefix(r.URL.Path, "/hooks/slack/")
	if !constantTimeEqual(secret, s.cfg.SlackSecret) {
		writePlain(w, http.StatusUnauthorized, "invalid_token")
		return
	}

	bodyBytes, err := readLimitedBody(r.Body, s.cfg.MaxBodyBytes)
	if err != nil {
		if errors.Is(err, errBodyTooLarge) {
			writePlain(w, http.StatusRequestEntityTooLarge, "payload_too_large")
			return
		}
		writePlain(w, http.StatusBadRequest, "invalid_payload")
		return
	}

	var payload struct {
		Text   string            `json:"text"`
		Blocks []json.RawMessage `json:"blocks"`
	}
	if err := json.Unmarshal(bodyBytes, &payload); err != nil {
		writePlain(w, http.StatusBadRequest, "invalid_payload")
		return
	}

	var title string
	var parts []string
	var fallbacks []string
	if strings.TrimSpace(payload.Text) != "" {
		parts = append(parts, payload.Text)
	}

	for _, rawBlock := range payload.Blocks {
		var blk struct {
			Type string `json:"type"`
			Text *struct {
				Text string `json:"text"`
			} `json:"text"`
			Elements []struct {
				Text string `json:"text"`
			} `json:"elements"`
		}
		if err := json.Unmarshal(rawBlock, &blk); err != nil {
			fallbacks = append(fallbacks, "unparseable slack block")
			continue
		}
		switch blk.Type {
		case "header":
			if blk.Text != nil && strings.TrimSpace(blk.Text.Text) != "" && title == "" {
				title = blk.Text.Text
			}
		case "section":
			if blk.Text != nil && strings.TrimSpace(blk.Text.Text) != "" {
				parts = append(parts, blk.Text.Text)
			}
		case "context":
			for _, el := range blk.Elements {
				if strings.TrimSpace(el.Text) != "" {
					parts = append(parts, el.Text)
				}
			}
		case "divider":
			// Visual separator; no text required.
		default:
			notice := fmt.Sprintf("unsupported slack block type: %s", blk.Type)
			fallbacks = append(fallbacks, notice)
			parts = append(parts, fmt.Sprintf("[unsupported block: %s]", blk.Type))
		}
	}

	text := strings.Join(parts, "\n")
	if strings.TrimSpace(title) == "" && strings.TrimSpace(text) == "" {
		writePlain(w, http.StatusBadRequest, "no_text")
		return
	}

	_, err = s.appendMessage(model.Message{
		Source: model.SourceInfo{
			IntegrationID: "proto-slack",
			Protocol:      model.ProtocolSlack,
			Name:          "slack",
		},
		Title:    title,
		Text:     text,
		Priority: model.WebhookDefaultPriority(),
		Metadata: model.Metadata{
			FallbackNotices: fallbacks,
		},
	})
	if err != nil {
		writePlain(w, http.StatusBadRequest, "invalid_payload")
		return
	}

	writePlain(w, http.StatusOK, "ok")
}

var errBodyTooLarge = errors.New("request body exceeds maximum size")

func readLimitedBody(r io.Reader, maxBytes int64) ([]byte, error) {
	data, err := io.ReadAll(io.LimitReader(r, maxBytes+1))
	if err != nil {
		return nil, err
	}
	if int64(len(data)) > maxBytes {
		return nil, errBodyTooLarge
	}
	return data, nil
}

func firstHeader(h http.Header, names ...string) string {
	for _, n := range names {
		if v := strings.TrimSpace(h.Get(n)); v != "" {
			return v
		}
	}
	return ""
}

func (s *Server) checkBearer(authHeader, expected string) bool {
	if expected == "" {
		return false
	}
	const prefix = "Bearer "
	if !strings.HasPrefix(authHeader, prefix) {
		return false
	}
	return constantTimeEqual(strings.TrimSpace(strings.TrimPrefix(authHeader, prefix)), expected)
}

func gotifyTokenFromRequest(r *http.Request) string {
	if k := strings.TrimSpace(r.Header.Get("X-Gotify-Key")); k != "" {
		return k
	}
	if auth := r.Header.Get("Authorization"); strings.HasPrefix(auth, "Bearer ") {
		return strings.TrimSpace(strings.TrimPrefix(auth, "Bearer "))
	}
	return strings.TrimSpace(r.URL.Query().Get("token"))
}

func constantTimeEqual(a, b string) bool {
	if a == "" || b == "" {
		return false
	}
	return subtle.ConstantTimeCompare([]byte(a), []byte(b)) == 1
}

func isSafeHTTPURL(raw string) bool {
	u, err := url.Parse(raw)
	if err != nil {
		return false
	}
	return (u.Scheme == "http" || u.Scheme == "https") && u.Host != ""
}

func safeOptionalURL(raw string) string {
	if isSafeHTTPURL(raw) {
		return raw
	}
	return ""
}

func errorEnvelope(code, message string) map[string]any {
	return map[string]any{
		"error": map[string]string{
			"code":    code,
			"message": message,
		},
	}
}

func writeJSON(w http.ResponseWriter, status int, payload any) {
	w.Header().Set("Content-Type", "application/json; charset=utf-8")
	w.WriteHeader(status)
	_ = json.NewEncoder(w).Encode(payload)
}

func writePlain(w http.ResponseWriter, status int, text string) {
	w.Header().Set("Content-Type", "text/plain; charset=utf-8")
	w.WriteHeader(status)
	_, _ = io.WriteString(w, text)
}
