package model

import (
	"fmt"
	"strconv"
	"strings"
)

// MappedPriority is Recapito's 5-level internal priority scale.
type MappedPriority string

const (
	PriorityMin     MappedPriority = "min"
	PriorityLow     MappedPriority = "low"
	PriorityDefault MappedPriority = "default"
	PriorityHigh    MappedPriority = "high"
	PriorityUrgent  MappedPriority = "urgent"
)

// Valid reports whether p is a known mapped priority.
func (p MappedPriority) Valid() bool {
	return p.Rank() > 0
}

// Rank returns the 1..5 numeric rank of the mapped priority, or 0 if invalid.
func (p MappedPriority) Rank() int {
	switch p {
	case PriorityMin:
		return 1
	case PriorityLow:
		return 2
	case PriorityDefault:
		return 3
	case PriorityHigh:
		return 4
	case PriorityUrgent:
		return 5
	default:
		return 0
	}
}

// PriorityScale identifies the source protocol's native priority scale.
type PriorityScale string

const (
	ScaleNtfy   PriorityScale = "ntfy"
	ScaleGotify PriorityScale = "gotify"
	ScaleNone   PriorityScale = "none"
)

// OriginalPriority preserves the source protocol's native priority value.
type OriginalPriority struct {
	Scale PriorityScale `json:"scale"`
	Value *int          `json:"value,omitempty"`
	Raw   string        `json:"raw,omitempty"`
}

// Priority holds both the source's original priority and Recapito's mapped level.
// Lossy is true whenever distinct original values collapse to the same mapped level.
type Priority struct {
	Original   OriginalPriority `json:"original"`
	Mapped     MappedPriority   `json:"mapped"`
	MappedRank int              `json:"mapped_rank"`
	Lossy      bool             `json:"lossy"`
}

// ParseNtfyPriority parses an ntfy priority value (1-5 or documented aliases:
// min, low, default, high, max, urgent). An empty string resolves to ntfy's
// default priority (3).
func ParseNtfyPriority(raw string) (Priority, error) {
	trimmed := strings.TrimSpace(raw)
	if trimmed == "" {
		return MapNtfyPriority(3, "")
	}

	lower := strings.ToLower(trimmed)
	switch lower {
	case "1", "min":
		return MapNtfyPriority(1, trimmed)
	case "2", "low":
		return MapNtfyPriority(2, trimmed)
	case "3", "default":
		return MapNtfyPriority(3, trimmed)
	case "4", "high":
		return MapNtfyPriority(4, trimmed)
	case "5", "max", "urgent":
		return MapNtfyPriority(5, trimmed)
	default:
		return Priority{}, fmt.Errorf("invalid ntfy priority %q: expected 1-5 or min/low/default/high/max/urgent", raw)
	}
}

// MapNtfyPriority maps a numeric ntfy priority (1-5) to Recapito's internal scale.
func MapNtfyPriority(value int, raw string) (Priority, error) {
	var mapped MappedPriority
	switch value {
	case 1:
		mapped = PriorityMin
	case 2:
		mapped = PriorityLow
	case 3:
		mapped = PriorityDefault
	case 4:
		mapped = PriorityHigh
	case 5:
		mapped = PriorityUrgent
	default:
		return Priority{}, fmt.Errorf("invalid ntfy priority %d: must be between 1 and 5", value)
	}

	v := value
	origRaw := raw
	if origRaw == strconv.Itoa(value) {
		origRaw = ""
	}
	return Priority{
		Original: OriginalPriority{
			Scale: ScaleNtfy,
			Value: &v,
			Raw:   origRaw,
		},
		Mapped:     mapped,
		MappedRank: mapped.Rank(),
		Lossy:      false,
	}, nil
}

// MapGotifyPriority maps a Gotify priority (0-10) to Recapito's 5-level scale.
// Because Gotify has 11 levels (0-10) and Recapito has 5, Lossy is always true
// and the original integer is preserved in Original.Value.
func MapGotifyPriority(value int) (Priority, error) {
	if value < 0 || value > 10 {
		return Priority{}, fmt.Errorf("invalid gotify priority %d: must be between 0 and 10", value)
	}

	var mapped MappedPriority
	switch {
	case value == 0:
		mapped = PriorityMin
	case value <= 3:
		mapped = PriorityLow
	case value <= 6:
		mapped = PriorityDefault
	case value <= 8:
		mapped = PriorityHigh
	default:
		mapped = PriorityUrgent
	}

	v := value
	return Priority{
		Original: OriginalPriority{
			Scale: ScaleGotify,
			Value: &v,
		},
		Mapped:     mapped,
		MappedRank: mapped.Rank(),
		Lossy:      true,
	}, nil
}

// WebhookDefaultPriority returns the priority for protocols without a native
// priority field (Discord and Slack webhook formats).
func WebhookDefaultPriority() Priority {
	return Priority{
		Original: OriginalPriority{
			Scale: ScaleNone,
		},
		Mapped:     PriorityDefault,
		MappedRank: PriorityDefault.Rank(),
		Lossy:      false,
	}
}
