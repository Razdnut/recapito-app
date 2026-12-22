package store

import (
	"context"
	"database/sql"
	"encoding/json"
	"errors"
	"fmt"
	"strings"
	"time"
)

// Mapping says which fields of a webhook payload fill a message. Each entry is a
// path such as "alerts.0.labels.alertname", or several separated by "|" of
// which the first present is used. Empty entries are detected automatically.
type Mapping struct {
	Title    string `json:"title,omitempty"`
	Text     string `json:"text,omitempty"`
	Priority string `json:"priority,omitempty"`
	Link     string `json:"link,omitempty"`
}

const maxMappingPath = 200

// SetMapping replaces the field mapping of a webhook integration.
func (s *Store) SetMapping(ctx context.Context, id string, m Mapping) (Integration, error) {
	for _, p := range []*string{&m.Title, &m.Text, &m.Priority, &m.Link} {
		*p = strings.TrimSpace(*p)
		if len(*p) > maxMappingPath {
			return Integration{}, fmt.Errorf("%w: a field path is limited to %d bytes", ErrInvalid, maxMappingPath)
		}
	}
	value := ""
	if m != (Mapping{}) {
		b, err := json.Marshal(m)
		if err != nil {
			return Integration{}, err
		}
		value = string(b)
	}
	res, err := s.db.ExecContext(ctx, "UPDATE integrations SET mapping = ? WHERE id = ? AND protocol = 'webhook'", value, id)
	if err != nil {
		return Integration{}, err
	}
	if n, _ := res.RowsAffected(); n == 0 {
		return Integration{}, ErrNotFound
	}
	return s.Integration(ctx, id)
}

// Sample is the last payload a webhook integration received.
type Sample struct {
	ReceivedAt  time.Time
	ContentType string
	Body        string
}

// SaveSample keeps body as the integration's last payload, replacing the one before.
func (s *Store) SaveSample(ctx context.Context, integrationID, contentType, body string) error {
	_, err := s.db.ExecContext(ctx, `INSERT INTO webhook_samples(integration_id, received_at, content_type, body) VALUES (?,?,?,?)
		ON CONFLICT(integration_id) DO UPDATE SET received_at = excluded.received_at, content_type = excluded.content_type, body = excluded.body`,
		integrationID, s.nowMS(), contentType, body)
	return err
}

// Sample returns the integration's last payload, if it has not expired.
func (s *Store) Sample(ctx context.Context, integrationID string) (Sample, error) {
	set, err := s.Settings(ctx)
	if err != nil {
		return Sample{}, err
	}
	var out Sample
	var at int64
	cutoff := s.now().Add(-time.Duration(set.RetentionHours) * time.Hour)
	err = s.db.QueryRowContext(ctx, "SELECT received_at, content_type, body FROM webhook_samples WHERE integration_id = ? AND received_at >= ?",
		integrationID, s.ms(cutoff)).Scan(&at, &out.ContentType, &out.Body)
	if errors.Is(err, sql.ErrNoRows) {
		return Sample{}, ErrNotFound
	}
	out.ReceivedAt = s.at(at)
	return out, err
}
