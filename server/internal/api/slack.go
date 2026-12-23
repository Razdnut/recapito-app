package api

import (
	"bytes"
	"encoding/json"
	"fmt"
	"mime"
	"net/http"
	"net/url"
	"strings"

	"recapito/server/internal/model"
)

const (
	slackMaxBlocks      = 50
	slackMaxAttachments = 100
)

var slackStyle = hookStyle{protocol: "slack", fail: slackFail}

// slackFail answers with Slack's plain-text error words.
func slackFail(w http.ResponseWriter, status int, kind hookError, _ []string) {
	word := "invalid_payload"
	switch kind {
	case errBadSecret:
		word = "invalid_token"
	case errDisabled:
		word = "action_prohibited"
	case errTooLarge:
		word = "payload_too_large"
	case errBadType, errBadBody, errBadValue, errTooLong:
		word = "invalid_payload"
	case errEmpty:
		word = "no_text"
	case errRateLimited:
		word = "rate_limited"
	case errStorage:
		word = "service_unavailable"
	case errInternal:
		word = "internal_error"
	}
	w.Header().Set("Content-Type", "text/plain; charset=utf-8")
	w.WriteHeader(status)
	fmt.Fprint(w, word)
}

type slackPayload struct {
	Text   string            `json:"text"`
	Blocks []json.RawMessage `json:"blocks"`
	Props  struct {
		Card string `json:"card"`
	} `json:"props"`
	Attachments []struct {
		Blocks    []json.RawMessage `json:"blocks"`
		Fallback  string            `json:"fallback"`
		Pretext   string            `json:"pretext"`
		Title     string            `json:"title"`
		TitleLink string            `json:"title_link"`
		Text      string            `json:"text"`
		Fields    []struct {
			Title string `json:"title"`
			Value string `json:"value"`
		} `json:"fields"`
	} `json:"attachments"`
}

// handleSlack receives a Slack-format incoming webhook. The secret path
// segment is the integration's source credential.
func (s *Server) handleSlack(w http.ResponseWriter, r *http.Request) {
	integ, tok, ok := s.hookIntegration(w, r, slackStyle)
	if !ok {
		return
	}
	body, ok := s.hookBody(w, r, slackStyle)
	if !ok {
		return
	}
	mt, _, _ := mime.ParseMediaType(r.Header.Get("Content-Type"))
	// Slack and Mattermost take "payload=..." without a Content-Type too.
	if mt == "application/x-www-form-urlencoded" || mt == "" && bytes.HasPrefix(body, []byte("payload=")) {
		// Slack also takes the JSON document as a form field named payload.
		form, err := url.ParseQuery(string(body))
		if err != nil || form.Get("payload") == "" {
			slackFail(w, http.StatusBadRequest, errBadBody, nil)
			return
		}
		body = []byte(form.Get("payload"))
	}
	var p slackPayload
	// Text objects are read level by level, so the cost grows with the depth.
	if err := json.Unmarshal(body, &p); err != nil || jsonTooDeep(string(body)) || len(p.Blocks) > slackMaxBlocks || len(p.Attachments) > slackMaxAttachments {
		slackFail(w, http.StatusBadRequest, errBadBody, nil)
		return
	}
	msg := slackMessage(p)
	if strings.TrimSpace(msg.Title) == "" && strings.TrimSpace(msg.Text) == "" {
		slackFail(w, http.StatusBadRequest, errEmpty, nil)
		return
	}
	if hookRunes(msg.Text) > maxTextRunes {
		slackFail(w, http.StatusBadRequest, errTooLong, nil)
		return
	}
	msg.Source = model.SourceInfo{IntegrationID: integ.ID, Protocol: model.ProtocolSlack, Name: integ.Name, Topic: integ.Topic}
	if _, ok := s.hookPublish(w, r, msg, tok, slackStyle); !ok {
		return
	}
	w.Header().Set("Content-Type", "text/plain; charset=utf-8")
	fmt.Fprint(w, "ok")
}

// slackKnownBlocks are the block types shown without a notice; any other
// block is shown as the text it carries plus a fallback notice.
var slackKnownBlocks = map[string]bool{"header": true, "section": true, "context": true, "divider": true}

// slackMessage turns a payload into a message. The top-level text is Slack's
// notification fallback: it is the body when nothing else is readable, and
// otherwise the title when no header block gives one.
func slackMessage(p slackPayload) model.Message {
	var title string
	var parts, notices []string
	addBlocks := func(blocks []json.RawMessage) {
		for i, raw := range blocks {
			var b struct {
				Type string `json:"type"`
			}
			if json.Unmarshal(raw, &b) != nil || b.Type == "" {
				notices = append(notices, fmt.Sprintf("slack block %d has no type and was skipped", i))
				continue
			}
			lines := slackBlockText(raw)
			switch {
			case b.Type == "header":
				if title == "" && len(lines) > 0 {
					title = lines[0]
				} else {
					parts = append(parts, lines...)
				}
			case slackKnownBlocks[b.Type]:
				parts = append(parts, lines...)
			default:
				notices = append(notices, "unsupported slack block type: "+b.Type)
				if len(lines) == 0 {
					lines = []string{"[unsupported block: " + b.Type + "]"}
				}
				parts = append(parts, lines...)
			}
		}
	}
	addBlocks(p.Blocks)
	// Uptime Kuma wraps its blocks in an attachment to get a color bar.
	for _, a := range p.Attachments {
		addBlocks(a.Blocks)
	}
	attTitle := ""
	for _, a := range p.Attachments {
		var lines []string
		if a.Pretext != "" {
			lines = append(lines, a.Pretext)
		}
		if a.Title != "" {
			if attTitle == "" {
				attTitle = a.Title
			} else {
				lines = append(lines, a.Title)
			}
		}
		if a.Text != "" {
			lines = append(lines, a.Text)
		}
		for _, f := range a.Fields {
			lines = append(lines, strings.TrimSpace(f.Title+": "+f.Value))
		}
		if len(lines) == 0 && a.Title == "" && a.Fallback != "" {
			lines = append(lines, a.Fallback)
		}
		parts = append(parts, lines...)
	}
	// Mattermost's card is more text, shown beside the post there.
	card := strings.TrimSpace(p.Props.Card)
	top := strings.TrimSpace(p.Text)
	switch {
	case len(parts) == 0 && top != "":
		parts = []string{top}
	case top != "" && title == "":
		title = top
	}
	if title == "" {
		title = attTitle
	} else if attTitle != "" && attTitle != title {
		parts = append([]string{attTitle}, parts...)
	}
	if card != "" {
		parts = append(parts, card)
	}
	m := model.Message{Title: title, Text: strings.Join(parts, "\n"), Priority: model.WebhookDefaultPriority()}
	// Rocket.Chat and Slack link an attachment's title; the first link opens.
	for _, a := range p.Attachments {
		if hookHTTPURL(a.TitleLink) {
			m.Metadata.ClickURL = a.TitleLink
			break
		}
	}
	if hookRunes(m.Title) > maxTitleRunes {
		m.Text = m.Title + "\n" + m.Text
		m.Title = hookTruncate(m.Title, maxTitleRunes)
	}
	if len(notices) > 0 {
		m.Metadata.FallbackNotices = notices
	}
	return m
}

// slackBlockText collects the readable strings of a block: its text, its
// fields, its title, and the text of its elements (context items, buttons).
func slackBlockText(raw json.RawMessage) []string {
	var b struct {
		Text     json.RawMessage   `json:"text"`
		Title    json.RawMessage   `json:"title"`
		AltText  string            `json:"alt_text"`
		Fields   []json.RawMessage `json:"fields"`
		Elements []json.RawMessage `json:"elements"`
	}
	if json.Unmarshal(raw, &b) != nil {
		return nil
	}
	var out []string
	add := func(r json.RawMessage) {
		if t := strings.TrimSpace(slackTextObject(r)); t != "" {
			out = append(out, t)
		}
	}
	add(b.Title)
	add(b.Text)
	for _, f := range b.Fields {
		add(f)
	}
	for _, e := range b.Elements {
		add(e)
	}
	if len(out) == 0 && strings.TrimSpace(b.AltText) != "" {
		out = append(out, strings.TrimSpace(b.AltText))
	}
	return out
}

// slackTextObject reads a Slack text object ({"type":"mrkdwn","text":"..."}),
// a bare string, or an element's alt_text. Anything else yields no text.
func slackTextObject(raw json.RawMessage) string {
	if len(raw) == 0 {
		return ""
	}
	var s string
	if json.Unmarshal(raw, &s) == nil {
		return s
	}
	var o struct {
		Text    json.RawMessage `json:"text"`
		AltText string          `json:"alt_text"`
	}
	if json.Unmarshal(raw, &o) != nil {
		return ""
	}
	if t := slackTextObject(o.Text); t != "" {
		return t
	}
	return o.AltText
}
