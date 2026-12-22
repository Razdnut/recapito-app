package model

import (
	"testing"
	"time"
)

// Intent: Piece 1 documented priority table (ntfy 1-5 and aliases, Gotify 0-10
// lossy mapping with original value preserved, webhook formats none -> default).
func TestParseNtfyPriority(t *testing.T) {
	cases := []struct {
		input      string
		wantVal    int
		wantMapped MappedPriority
		wantRank   int
		wantRaw    string
	}{
		{"", 3, PriorityDefault, 3, ""},
		{"1", 1, PriorityMin, 1, ""},
		{"min", 1, PriorityMin, 1, "min"},
		{"2", 2, PriorityLow, 2, ""},
		{"LOW", 2, PriorityLow, 2, "LOW"},
		{"3", 3, PriorityDefault, 3, ""},
		{"default", 3, PriorityDefault, 3, "default"},
		{"4", 4, PriorityHigh, 4, ""},
		{"high", 4, PriorityHigh, 4, "high"},
		{"5", 5, PriorityUrgent, 5, ""},
		{"max", 5, PriorityUrgent, 5, "max"},
		{"urgent", 5, PriorityUrgent, 5, "urgent"},
	}

	for _, tc := range cases {
		got, err := ParseNtfyPriority(tc.input)
		if err != nil {
			t.Fatalf("ParseNtfyPriority(%q) unexpected error: %v", tc.input, err)
		}
		if got.Original.Scale != ScaleNtfy {
			t.Errorf("ParseNtfyPriority(%q) scale = %q, want %q", tc.input, got.Original.Scale, ScaleNtfy)
		}
		if got.Original.Value == nil || *got.Original.Value != tc.wantVal {
			t.Errorf("ParseNtfyPriority(%q) original value = %v, want %d", tc.input, got.Original.Value, tc.wantVal)
		}
		if got.Original.Raw != tc.wantRaw {
			t.Errorf("ParseNtfyPriority(%q) raw = %q, want %q", tc.input, got.Original.Raw, tc.wantRaw)
		}
		if got.Mapped != tc.wantMapped || got.MappedRank != tc.wantRank {
			t.Errorf("ParseNtfyPriority(%q) mapped = (%q, %d), want (%q, %d)", tc.input, got.Mapped, got.MappedRank, tc.wantMapped, tc.wantRank)
		}
		if got.Lossy {
			t.Errorf("ParseNtfyPriority(%q) lossy = true, want false", tc.input)
		}
	}

	for _, invalid := range []string{"0", "6", "-1", "critical", "medium"} {
		if _, err := ParseNtfyPriority(invalid); err == nil {
			t.Errorf("ParseNtfyPriority(%q) expected error, got nil", invalid)
		}
	}
}

// Intent: Piece 1 Gotify 0-10 priority table preserving original value and marking
// the conversion as lossy.
func TestMapGotifyPriority(t *testing.T) {
	cases := []struct {
		input      int
		wantMapped MappedPriority
		wantRank   int
	}{
		{0, PriorityMin, 1},
		{1, PriorityLow, 2},
		{2, PriorityLow, 2},
		{3, PriorityLow, 2},
		{4, PriorityDefault, 3},
		{5, PriorityDefault, 3},
		{6, PriorityDefault, 3},
		{7, PriorityHigh, 4},
		{8, PriorityHigh, 4},
		{9, PriorityUrgent, 5},
		{10, PriorityUrgent, 5},
	}

	for _, tc := range cases {
		got := MapGotifyPriority(tc.input)
		if got.Original.Scale != ScaleGotify {
			t.Errorf("MapGotifyPriority(%d) scale = %q, want %q", tc.input, got.Original.Scale, ScaleGotify)
		}
		if got.Original.Value == nil || *got.Original.Value != tc.input {
			t.Errorf("MapGotifyPriority(%d) original value = %v, want %d", tc.input, got.Original.Value, tc.input)
		}
		if got.Mapped != tc.wantMapped || got.MappedRank != tc.wantRank {
			t.Errorf("MapGotifyPriority(%d) mapped = (%q, %d), want (%q, %d)", tc.input, got.Mapped, got.MappedRank, tc.wantMapped, tc.wantRank)
		}
		if !got.Lossy {
			t.Errorf("MapGotifyPriority(%d) lossy = false, want true", tc.input)
		}
	}

	// Gotify stores any integer: outside 0-10 the nearest level applies and the original stays.
	for value, want := range map[int]MappedPriority{-1: PriorityMin, 11: PriorityUrgent, 100: PriorityUrgent} {
		got := MapGotifyPriority(value)
		if got.Mapped != want || got.MappedRank != want.Rank() || *got.Original.Value != value {
			t.Errorf("MapGotifyPriority(%d) = %+v, want %s with the original kept", value, got, want)
		}
	}
}

// Intent: Piece 1 webhook formats have no native priority and map to default
// with scale=none.
func TestWebhookDefaultPriority(t *testing.T) {
	got := WebhookDefaultPriority()
	if got.Original.Scale != ScaleNone || got.Original.Value != nil {
		t.Fatalf("WebhookDefaultPriority() original = %+v, want scale=none value=nil", got.Original)
	}
	if got.Mapped != PriorityDefault || got.MappedRank != 3 || got.Lossy {
		t.Fatalf("WebhookDefaultPriority() = %+v, want default/3/non-lossy", got)
	}
}

// Intent: Piece 1 internal message model invariants (id, source, time, content,
// priority consistency).
func TestMessageValidate(t *testing.T) {
	valid := Message{
		ID: "msg-01",
		Source: SourceInfo{
			IntegrationID: "int-ntfy-1",
			Protocol:      ProtocolNtfy,
			Name:          "Uptime Kuma",
			Topic:         "alerts",
		},
		ReceivedAt: time.Date(2026, 12, 21, 9, 0, 0, 0, time.UTC),
		Title:      "Backup complete",
		Text:       "Nightly snapshot finished.",
		Priority:   WebhookDefaultPriority(),
	}
	if err := valid.Validate(); err != nil {
		t.Fatalf("valid message rejected: %v", err)
	}

	missingID := valid
	missingID.ID = ""
	if err := missingID.Validate(); err == nil {
		t.Error("expected error for missing message id")
	}

	badProto := valid
	badProto.Source.Protocol = "unknown"
	if err := badProto.Validate(); err == nil {
		t.Error("expected error for unsupported protocol")
	}

	emptyBody := valid
	emptyBody.Title = ""
	emptyBody.Text = "   "
	if err := emptyBody.Validate(); err == nil {
		t.Error("expected error for message with no title, text, or embeds")
	}

	rankMismatch := valid
	rankMismatch.Priority.MappedRank = 5
	if err := rankMismatch.Validate(); err == nil {
		t.Error("expected error for mapped_rank mismatch")
	}
}
