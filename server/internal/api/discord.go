package api

import (
	"encoding/json"
	"errors"
	"fmt"
	"mime"
	"mime/multipart"
	"net/http"
	"slices"
	"sort"
	"strconv"
	"strings"

	"recapito/server/internal/model"
	"recapito/server/internal/richtext"
)

// Discord webhook limits, so a sender sees the same refusals it would from Discord.
const (
	discordMaxContent    = 2000
	discordMaxEmbeds     = 10
	discordMaxFields     = 25
	discordMaxEmbedTitle = 256
	discordMaxEmbedDesc  = 4096
	discordMaxFieldName  = 256
	discordMaxFieldValue = 1024
	discordMaxUsername   = 80
)

// Discord's own error codes, reused so clients that read "code" behave as with Discord.
const (
	discordCodeEmptyMessage = 50006
	discordCodeInvalidBody  = 50035
	discordCodeBadToken     = 50027
)

var discordStyle = hookStyle{protocol: "discord", fail: discordFail}

func discordFail(w http.ResponseWriter, status int, kind hookError, detail []string) {
	body := map[string]any{}
	switch kind {
	case errBadSecret:
		body["message"], body["code"] = "Invalid Webhook Token", discordCodeBadToken
	case errDisabled:
		body["message"], body["code"] = "This webhook is disabled.", 50013
	case errTooLarge:
		body["message"], body["code"] = "Request body is too large.", discordCodeInvalidBody
	case errBadBody:
		body["message"], body["code"] = "The request body could not be read.", 50109
	case errBadType:
		body["message"], body["code"] = "Content-Type must be application/json or multipart/form-data with payload_json.", 50109
	case errEmpty:
		body["message"], body["code"] = "Cannot send an empty message", discordCodeEmptyMessage
	case errTooLong, errBadValue:
		body["message"], body["code"] = "Invalid Form Body", discordCodeInvalidBody
		body["errors"] = map[string]any{"detail": detail}
		detail = nil
	case errRateLimited:
		body["message"], body["global"] = "You are being rate limited.", false
		body["retry_after"] = 1
		if ra := w.Header().Get("Retry-After"); ra != "" {
			if n, err := strconv.Atoi(ra); err == nil {
				body["retry_after"] = n
			}
		}
	case errStorage:
		body["message"], body["code"] = "Storage is temporarily unavailable. Try again later.", 0
	default:
		body["message"], body["code"] = "Internal error.", 0
	}
	if len(detail) > 0 {
		body["detail"] = detail
	}
	writeJSON(w, status, body)
}

type discordPayload struct {
	Content   string         `json:"content"`
	Username  string         `json:"username"`
	AvatarURL string         `json:"avatar_url"`
	Embeds    []discordEmbed `json:"embeds"`

	// Not rendered; a notice names those present. A poll's question is the
	// text when there is no other.
	Components  json.RawMessage `json:"components"`
	Poll        json.RawMessage `json:"poll"`
	Attachments json.RawMessage `json:"attachments"`
	ThreadName  string          `json:"thread_name"`
	AppliedTags json.RawMessage `json:"applied_tags"`
	StickerIDs  json.RawMessage `json:"sticker_ids"`
	Files       json.RawMessage `json:"files"`
}

type discordEmbed struct {
	Title       string `json:"title"`
	Description string `json:"description"`
	URL         string `json:"url"`
	Color       *int   `json:"color"`
	Fields      []struct {
		Name   string `json:"name"`
		Value  string `json:"value"`
		Inline bool   `json:"inline"`
	} `json:"fields"`
	// Parts of an embed that Recapito shows no media for; noted, not stored.
	Image     json.RawMessage `json:"image"`
	Thumbnail json.RawMessage `json:"thumbnail"`
	Video     json.RawMessage `json:"video"`
	Footer    json.RawMessage `json:"footer"`
	Author    json.RawMessage `json:"author"`
}

func present(raw json.RawMessage) bool {
	s := strings.TrimSpace(string(raw))
	return s != "" && s != "null" && s != "[]" && s != "false"
}

// handleDiscord receives a Discord-format webhook. The secret path segment is
// the integration's source credential.
func (s *Server) handleDiscord(w http.ResponseWriter, r *http.Request) {
	integ, tok, ok := s.hookIntegration(w, r, discordStyle)
	if !ok {
		return
	}
	var unsupported []string // features the message carries and Recapito does not show
	if r.URL.Query().Get("thread_id") != "" {
		unsupported = append(unsupported, "thread_id")
	}
	raw, form, ok := s.discordPayloadBytes(w, r)
	if !ok {
		return
	}
	var p discordPayload
	if err := json.Unmarshal(raw, &p); err != nil {
		discordFail(w, http.StatusBadRequest, errBadBody, []string{"payload must be one JSON object"})
		return
	}
	for name, v := range map[string]json.RawMessage{
		"components": p.Components, "poll": p.Poll, "attachments": p.Attachments,
		"applied_tags": p.AppliedTags, "sticker_ids": p.StickerIDs, "files": p.Files,
	} {
		if present(v) {
			unsupported = append(unsupported, name)
		}
	}
	if p.ThreadName != "" {
		unsupported = append(unsupported, "thread_name")
	}
	files := form.files
	if files.count > 0 && strings.TrimSpace(p.Content) == "" && len(p.Embeds) == 0 {
		p.Content = files.text()
	}

	msg, problems, empty := discordMessage(p, files)
	if len(problems) > 0 {
		discordFail(w, http.StatusBadRequest, errBadValue, problems)
		return
	}
	if empty {
		discordFail(w, http.StatusBadRequest, errEmpty, nil)
		return
	}
	if len(unsupported) > 0 {
		sort.Strings(unsupported)
		msg.Metadata.FallbackNotices = append(msg.Metadata.FallbackNotices, "discord features received and not shown: "+strings.Join(unsupported, ", "))
	}
	msg.Metadata.FallbackNotices = append(msg.Metadata.FallbackNotices, files.notices("discord files were not stored")...)
	msg.Attachments = files.kept
	msg.Source = model.SourceInfo{IntegrationID: integ.ID, Protocol: model.ProtocolDiscord, Name: integ.Name, Topic: integ.Topic}
	saved, ok := s.hookPublish(w, r, msg, tok, discordStyle)
	if !ok {
		return
	}
	if wait, _ := strconv.ParseBool(r.URL.Query().Get("wait")); wait {
		out := map[string]any{
			"id": saved.ID, "type": 0, "content": p.Content, "webhook_id": integ.ID,
			"timestamp": saved.ReceivedAt, "tts": false, "embeds": saved.Metadata.Embeds,
			"author": map[string]any{"id": integ.ID, "username": discordUsername(p), "bot": true},
		}
		writeJSON(w, http.StatusOK, out)
		return
	}
	w.WriteHeader(http.StatusNoContent)
}

func discordUsername(p discordPayload) string {
	if p.Username != "" {
		return p.Username
	}
	return "Recapito"
}

// discordPayloadBytes returns the JSON payload from a JSON body or from the
// payload_json part of a multipart body, with the files that came along.
func (s *Server) discordPayloadBytes(w http.ResponseWriter, r *http.Request) ([]byte, uploadForm, bool) {
	mt, params, err := mime.ParseMediaType(r.Header.Get("Content-Type"))
	if err != nil {
		mt = ""
	}
	switch mt {
	case "application/json":
		b, ok := s.hookBody(w, r, discordStyle)
		return b, uploadForm{files: s.newIntake(r.Context())}, ok
	case "multipart/form-data":
		form, err := s.readUploadForm(w, r, params["boundary"], func(p *multipart.Part) bool {
			name := p.FormName()
			return name != "payload_json" && (p.FileName() != "" || strings.HasPrefix(name, "files"))
		})
		switch {
		case errors.Is(err, errBodyTooLarge):
			discordFail(w, http.StatusRequestEntityTooLarge, errTooLarge, nil)
			return nil, form, false
		case err != nil:
			discordFail(w, http.StatusBadRequest, errBadBody, []string{"multipart body is not valid"})
			return nil, form, false
		}
		if v := form.values["payload_json"]; len(v) > 0 {
			return []byte(v[0]), form, true
		}
		if form.files.count > 0 {
			return []byte("{}"), form, true
		}
		discordFail(w, http.StatusBadRequest, errBadValue, []string{"payload_json part is required"})
		return nil, form, false
	}
	discordFail(w, http.StatusUnsupportedMediaType, errBadType, nil)
	return nil, uploadForm{}, false
}

// discordPollQuestion returns a poll's question, or "".
func discordPollQuestion(raw json.RawMessage) string {
	var p struct {
		Question struct {
			Text string `json:"text"`
		} `json:"question"`
	}
	_ = json.Unmarshal(raw, &p)
	return strings.TrimSpace(p.Question.Text)
}

// discordMedia reports whether the reader can get to an embed's media: it is one
// of the message's files, or the address of an image, which is added to them.
func discordMedia(kind string, raw json.RawMessage, files *fileIntake) bool {
	var media struct {
		URL string `json:"url"`
	}
	if json.Unmarshal(raw, &media) != nil {
		return false
	}
	if name, ok := strings.CutPrefix(media.URL, "attachment://"); ok {
		return slices.ContainsFunc(files.kept, func(a model.Attachment) bool { return a.URL == "" && a.Name == cleanFileName(name) })
	}
	if kind != "image" || !safeHTTPURL(media.URL) {
		return false
	}
	files.link("", media.URL)
	return true
}

// discordMessage turns a payload into a message. problems lists limit and
// scheme violations; an embed's image joins files, and empty reports a payload with nothing to show.
func discordMessage(p discordPayload, files *fileIntake) (msg model.Message, problems []string, empty bool) {
	if hookRunes(p.Content) > discordMaxContent {
		problems = append(problems, fmt.Sprintf("content: must be %d or fewer characters", discordMaxContent))
	}
	if hookRunes(p.Username) > discordMaxUsername {
		problems = append(problems, fmt.Sprintf("username: must be %d or fewer characters", discordMaxUsername))
	}
	if len(p.Embeds) > discordMaxEmbeds {
		problems = append(problems, fmt.Sprintf("embeds: at most %d embeds", discordMaxEmbeds))
		return
	}
	var embeds []model.EmbedSummary
	var notices []string
	var firstTitle, firstURL string
	var blocks []string
	for i, e := range p.Embeds {
		at := fmt.Sprintf("embeds[%d]", i)
		if hookRunes(e.Title) > discordMaxEmbedTitle {
			problems = append(problems, at+".title: too long")
		}
		if hookRunes(e.Description) > discordMaxEmbedDesc {
			problems = append(problems, at+".description: too long")
		}
		if len(e.Fields) > discordMaxFields {
			problems = append(problems, at+".fields: at most 25 fields")
			continue
		}
		if e.URL != "" && !hookHTTPURL(e.URL) {
			problems = append(problems, at+".url: must be an http or https URL")
		}
		sum := model.EmbedSummary{Title: e.Title, Description: e.Description, URL: e.URL, Color: e.Color}
		var lines []string
		if e.Description != "" {
			lines = append(lines, e.Description)
		}
		for j, f := range e.Fields {
			if hookRunes(f.Name) > discordMaxFieldName || hookRunes(f.Value) > discordMaxFieldValue {
				problems = append(problems, fmt.Sprintf("%s.fields[%d]: name or value too long", at, j))
			}
			sum.Fields = append(sum.Fields, model.EmbedField{Name: f.Name, Value: f.Value, Inline: f.Inline})
			lines = append(lines, strings.TrimSpace(f.Name+": "+f.Value))
		}
		for name, v := range map[string]json.RawMessage{"image": e.Image, "thumbnail": e.Thumbnail, "video": e.Video, "footer": e.Footer, "author": e.Author} {
			if present(v) && !discordMedia(name, v, files) {
				notices = append(notices, fmt.Sprintf("discord embed %s not shown: %s", name, at))
			}
		}
		if strings.TrimSpace(e.Title) == "" && len(lines) == 0 {
			continue // an embed with only a color shows nothing
		}
		embeds = append(embeds, sum)
		if firstTitle == "" {
			firstTitle = e.Title
		}
		if firstURL == "" {
			firstURL = e.URL
		}
		blocks = append(blocks, strings.Join(lines, "\n"))
	}
	if len(problems) > 0 {
		return
	}
	sort.Strings(notices)

	text := p.Content
	if strings.TrimSpace(text) == "" {
		text = strings.TrimSpace(strings.Join(blocks, "\n\n"))
	}
	if text == "" && strings.TrimSpace(firstTitle) == "" {
		text = discordPollQuestion(p.Poll)
	}
	title := strings.TrimSpace(firstTitle)
	if title == "" {
		title = strings.TrimSpace(p.Username)
	}
	if strings.TrimSpace(text) == "" && strings.TrimSpace(firstTitle) == "" {
		return model.Message{}, nil, true
	}
	styled := richtext.Discord(text)
	if strings.TrimSpace(firstTitle) != "" {
		title = richtext.Discord(title).Plain // the title is bold already
	}
	msg = model.Message{
		Title:    title,
		Text:     styled.Plain,
		Styles:   styled.Styles,
		Priority: model.WebhookDefaultPriority(),
		Metadata: model.Metadata{Embeds: embeds, ClickURL: firstURL, FallbackNotices: notices},
	}
	if hookHTTPURL(p.AvatarURL) {
		msg.Metadata.IconURL = p.AvatarURL
	}
	if p.Username != "" {
		msg.Metadata.Extras = map[string]string{"username": p.Username}
	}
	return msg, nil, false
}
