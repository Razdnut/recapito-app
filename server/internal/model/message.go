package model

import (
	"errors"
	"strings"
	"time"
)

// Protocol identifies a supported inbound notification protocol.
type Protocol string

const (
	ProtocolNtfy     Protocol = "ntfy"
	ProtocolGotify   Protocol = "gotify"
	ProtocolDiscord  Protocol = "discord"
	ProtocolSlack    Protocol = "slack"
	ProtocolWebhook  Protocol = "webhook"
	ProtocolApprise  Protocol = "apprise"
	ProtocolTelegram Protocol = "telegram"
	// ProtocolRecapito marks messages the server writes itself, such as security alerts.
	ProtocolRecapito Protocol = "recapito"
)

// Valid reports whether p is one of the supported inbound protocols.
func (p Protocol) Valid() bool {
	switch p {
	case ProtocolNtfy, ProtocolGotify, ProtocolDiscord, ProtocolSlack, ProtocolWebhook, ProtocolApprise, ProtocolTelegram, ProtocolRecapito:
		return true
	default:
		return false
	}
}

// SourceInfo identifies the integration that produced a message.
type SourceInfo struct {
	IntegrationID string   `json:"integration_id"`
	Protocol      Protocol `json:"protocol"`
	Name          string   `json:"name,omitempty"`
	Topic         string   `json:"topic,omitempty"`
}

// EmbedField is a single key/value field from a Discord-format embed.
type EmbedField struct {
	Name   string `json:"name"`
	Value  string `json:"value"`
	Inline bool   `json:"inline,omitempty"`
}

// EmbedSummary holds the supported subset of a Discord-format embed.
type EmbedSummary struct {
	Title       string       `json:"title,omitempty"`
	Description string       `json:"description,omitempty"`
	URL         string       `json:"url,omitempty"`
	Color       *int         `json:"color,omitempty"`
	Fields      []EmbedField `json:"fields,omitempty"`
}

// Metadata carries protocol-specific structured fields supported by Recapito.
// Remote URLs (ClickURL, IconURL, EmbedSummary.URL) are never fetched
// automatically by clients; links and remote images require user interaction.
type Metadata struct {
	Tags            []string          `json:"tags,omitempty"`
	ClickURL        string            `json:"click_url,omitempty"`
	IconURL         string            `json:"icon_url,omitempty"`
	Embeds          []EmbedSummary    `json:"embeds,omitempty"`
	FallbackNotices []string          `json:"fallback_notices,omitempty"`
	Extras          map[string]string `json:"extras,omitempty"`
}

// Attachment is a file that came with a message, or the address of one. A file
// has an ID, by which readers download it. An address has a URL, which neither
// the server nor a client opens unless the reader asks for it.
type Attachment struct {
	ID   string `json:"id,omitempty"`
	Name string `json:"name"`
	// Type is an image type only when the content really is that image;
	// anything else is application/octet-stream.
	Type string `json:"type,omitempty"`
	Size int64  `json:"size,omitempty"`
	URL  string `json:"url,omitempty"`
	Data []byte `json:"-"` // set only while the message is being stored
}

// The styles a stretch of a message's text can have.
const (
	StyleBold      = "bold"
	StyleItalic    = "italic"
	StyleUnderline = "underline"
	StyleStrike    = "strike"
	StyleCode      = "code"
)

// TextStyle styles Text from Start up to End, counted in UTF-16 code units, as
// JavaScript and Kotlin strings are.
type TextStyle struct {
	Style string `json:"style"`
	Start int    `json:"start"`
	End   int    `json:"end"`
}

// Message is Recapito's internal representation of a received notification.
// Text and Title are always stored and rendered as plain text, never HTML;
// Styles says which parts of Text its sender wrote in bold, italic and so on.
type Message struct {
	ID         string      `json:"id"`
	Cursor     int64       `json:"cursor,omitempty"`
	Source     SourceInfo  `json:"source"`
	ReceivedAt time.Time   `json:"received_at"`
	Title      string      `json:"title,omitempty"`
	Text       string      `json:"text"`
	Styles     []TextStyle `json:"styles,omitempty"`
	Priority   Priority    `json:"priority"`
	Metadata   Metadata    `json:"metadata,omitempty"`

	Attachments []Attachment `json:"attachments,omitempty"`
}

// Validate checks required invariants on a normalized Message.
func (m Message) Validate() error {
	if strings.TrimSpace(m.ID) == "" {
		return errors.New("message id is required")
	}
	if strings.TrimSpace(m.Source.IntegrationID) == "" {
		return errors.New("source integration_id is required")
	}
	if !m.Source.Protocol.Valid() {
		return errors.New("unsupported source protocol")
	}
	if m.ReceivedAt.IsZero() {
		return errors.New("received_at is required")
	}
	if !m.Priority.Mapped.Valid() {
		return errors.New("invalid mapped priority")
	}
	if m.Priority.MappedRank != m.Priority.Mapped.Rank() {
		return errors.New("mapped_rank does not match mapped priority")
	}
	if strings.TrimSpace(m.Title) == "" && strings.TrimSpace(m.Text) == "" && len(m.Metadata.Embeds) == 0 {
		return errors.New("message must contain title, text, or at least one embed")
	}
	return nil
}
