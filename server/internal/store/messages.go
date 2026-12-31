package store

import (
	"context"
	"database/sql"
	"encoding/json"
	"errors"
	"fmt"
	"slices"
	"strconv"
	"strings"
	"time"

	"recapito/server/internal/model"
	"recapito/server/internal/secret"
)

// Settings holds the admin-tunable storage policy.
type Settings struct {
	RetentionHours  int   `json:"retention_hours"`
	MaxStorageBytes int64 `json:"max_storage_bytes"`
	// MaxAttachmentBytes is the largest file kept with a message; 0 keeps none.
	MaxAttachmentBytes int64 `json:"max_attachment_bytes"`
}

// Defaults and bounds for Settings.
const (
	DefaultRetentionHours  = 24 * 7
	MaxRetentionHours      = 24 * 365
	DefaultMaxStorageBytes = 256 << 20
	MinMaxStorageBytes     = 1 << 20

	DefaultMaxAttachmentBytes = 10 << 20
	MaxMaxAttachmentBytes     = 25 << 20 // what one request can carry
)

// Settings returns the current policy.
func (s *Store) Settings(ctx context.Context) (Settings, error) {
	return s.settings(ctx, s.db)
}

type queryer interface {
	QueryRowContext(ctx context.Context, query string, args ...any) *sql.Row
}

func (s *Store) settings(ctx context.Context, q queryer) (Settings, error) {
	out := Settings{RetentionHours: DefaultRetentionHours, MaxStorageBytes: DefaultMaxStorageBytes, MaxAttachmentBytes: DefaultMaxAttachmentBytes}
	var v string
	if err := q.QueryRowContext(ctx, "SELECT value FROM settings WHERE key = 'retention_hours'").Scan(&v); err == nil {
		if n, err := strconv.Atoi(v); err == nil && n > 0 {
			out.RetentionHours = n
		}
	} else if !errors.Is(err, sql.ErrNoRows) {
		return out, err
	}
	if err := q.QueryRowContext(ctx, "SELECT value FROM settings WHERE key = 'max_storage_bytes'").Scan(&v); err == nil {
		if n, err := strconv.ParseInt(v, 10, 64); err == nil && n > 0 {
			out.MaxStorageBytes = n
		}
	} else if !errors.Is(err, sql.ErrNoRows) {
		return out, err
	}
	if err := q.QueryRowContext(ctx, "SELECT value FROM settings WHERE key = 'max_attachment_bytes'").Scan(&v); err == nil {
		if n, err := strconv.ParseInt(v, 10, 64); err == nil && n >= 0 {
			out.MaxAttachmentBytes = n
		}
	} else if !errors.Is(err, sql.ErrNoRows) {
		return out, err
	}
	return out, nil
}

// UpdateSettings validates and stores the policy, then prunes to it.
func (s *Store) UpdateSettings(ctx context.Context, retentionHours *int, maxStorage, maxAttachment *int64) (Settings, error) {
	if retentionHours != nil && (*retentionHours < 1 || *retentionHours > MaxRetentionHours) {
		return Settings{}, fmt.Errorf("%w: retention_hours must be between 1 and %d", ErrInvalid, MaxRetentionHours)
	}
	if maxStorage != nil && *maxStorage < MinMaxStorageBytes {
		return Settings{}, fmt.Errorf("%w: max_storage_bytes must be at least %d", ErrInvalid, MinMaxStorageBytes)
	}
	if maxAttachment != nil && (*maxAttachment < 0 || *maxAttachment > MaxMaxAttachmentBytes) {
		return Settings{}, fmt.Errorf("%w: max_attachment_bytes must be between 0 and %d", ErrInvalid, MaxMaxAttachmentBytes)
	}
	tx, err := s.db.BeginTx(ctx, nil)
	if err != nil {
		return Settings{}, err
	}
	defer tx.Rollback()
	put := func(k, v string) error {
		_, err := tx.ExecContext(ctx, "INSERT INTO settings(key, value) VALUES (?,?) ON CONFLICT(key) DO UPDATE SET value = excluded.value", k, v)
		return err
	}
	if retentionHours != nil {
		if err := put("retention_hours", strconv.Itoa(*retentionHours)); err != nil {
			return Settings{}, err
		}
	}
	if maxStorage != nil {
		if err := put("max_storage_bytes", strconv.FormatInt(*maxStorage, 10)); err != nil {
			return Settings{}, err
		}
	}
	if maxAttachment != nil {
		if err := put("max_attachment_bytes", strconv.FormatInt(*maxAttachment, 10)); err != nil {
			return Settings{}, err
		}
	}
	// Prune under the new policy in the same transaction: either the policy
	// changes and the excess is gone, or neither happens.
	if _, err := s.pruneTx(ctx, tx); err != nil {
		return Settings{}, err
	}
	set, err := s.settings(ctx, tx)
	if err != nil {
		return Settings{}, err
	}
	return set, tx.Commit()
}

// InsertMessage assigns id, cursor and received time, validates, and commits
// the message before returning. Callers must not acknowledge a sender until it
// returns without error. It also enforces the storage limit in the same
// transaction, never evicting the message just stored.
func (s *Store) InsertMessage(ctx context.Context, m model.Message) (model.Message, error) {
	return s.insertMessage(ctx, m, "")
}

// InsertSourceMessage is InsertMessage for a message published with a source
// credential. The credential and the integration's enabled flag are checked
// inside the write transaction, so a request that passed authentication before
// a rotation, disable or delete cannot commit after it; it gets ErrNotFound.
func (s *Store) InsertSourceMessage(ctx context.Context, m model.Message, credential string) (model.Message, error) {
	return s.insertMessage(ctx, m, secret.HashToken(credential))
}

func (s *Store) insertMessage(ctx context.Context, m model.Message, credentialHash string) (model.Message, error) {
	id, err := secret.NewID("msg_")
	if err != nil {
		return model.Message{}, err
	}
	m.ID = id
	m.Cursor = 0
	m.ReceivedAt = s.now()
	if err := m.Validate(); err != nil {
		return model.Message{}, fmt.Errorf("%w: %v", ErrInvalid, err)
	}
	size := int64(0)
	m.Attachments = slices.Clone(m.Attachments)
	for i := range m.Attachments {
		a := &m.Attachments[i]
		if a.URL != "" {
			continue
		}
		if a.ID, err = secret.NewID("att_"); err != nil {
			return model.Message{}, err
		}
		a.Size = int64(len(a.Data))
		size += a.Size
	}
	body, err := json.Marshal(m)
	if err != nil {
		return model.Message{}, err
	}
	tx, err := s.db.BeginTx(ctx, nil)
	if err != nil {
		return model.Message{}, err
	}
	defer tx.Rollback()
	// The server's own messages belong to no integration.
	system := m.Source.Protocol == model.ProtocolRecapito && credentialHash == ""
	upd := "UPDATE integrations SET last_received_at = ? WHERE id = ?"
	updArgs := []any{s.ms(m.ReceivedAt), m.Source.IntegrationID}
	if credentialHash != "" {
		upd += " AND credential_hash = ? AND enabled = 1"
		updArgs = append(updArgs, credentialHash)
	}
	if !system {
		ur, err := tx.ExecContext(ctx, upd, updArgs...)
		if err != nil {
			return model.Message{}, err
		}
		if n, _ := ur.RowsAffected(); n == 0 {
			return model.Message{}, ErrNotFound
		}
	}
	res, err := tx.ExecContext(ctx, `INSERT INTO messages(id, integration_id, protocol, received_at, priority_rank, title, text, body_json, size)
		VALUES (?,?,?,?,?,?,?,?,?)`, m.ID, m.Source.IntegrationID, string(m.Source.Protocol), s.ms(m.ReceivedAt),
		m.Priority.MappedRank, m.Title, m.Text, string(body), size+int64(len(body)))
	if err != nil {
		return model.Message{}, err
	}
	m.Cursor, err = res.LastInsertId()
	if err != nil {
		return model.Message{}, err
	}
	if err := insertAttachments(ctx, tx, m); err != nil {
		return model.Message{}, err
	}
	set, err := s.settings(ctx, tx)
	if err != nil {
		return model.Message{}, err
	}
	if _, err := trimToSize(ctx, tx, set.MaxStorageBytes, m.Cursor); err != nil {
		return model.Message{}, err
	}
	if err := tx.Commit(); err != nil {
		return model.Message{}, err
	}
	return m, nil
}

type execer interface {
	QueryRowContext(ctx context.Context, query string, args ...any) *sql.Row
	QueryContext(ctx context.Context, query string, args ...any) (*sql.Rows, error)
	ExecContext(ctx context.Context, query string, args ...any) (sql.Result, error)
}

// trimToSize deletes messages until the retained total fits limit, never
// touching keep. A source that holds more than half of the space pays first,
// with its own oldest messages, so one that floods the server cannot erase the
// others' history; after that the oldest messages go, whoever sent them. The
// totals come from message_stats and source_stats and only the oldest rows
// needed are read, so an insert under the limit costs one small query.
func trimToSize(ctx context.Context, e execer, limit, keep int64) (int64, error) {
	var total int64
	if err := e.QueryRowContext(ctx, "SELECT total_bytes FROM message_stats WHERE id = 1").Scan(&total); err != nil {
		return 0, err
	}
	excess := total - limit
	if excess <= 0 {
		return 0, nil
	}
	big, err := sourcesOver(ctx, e, limit/2)
	if err != nil {
		return 0, err
	}
	var removed int64
	for _, src := range big {
		n, freed, err := evict(ctx, e, src.id, min(excess, src.bytes-limit/2), keep)
		if err != nil {
			return 0, err
		}
		removed, excess = removed+n, excess-freed
	}
	n, _, err := evict(ctx, e, "", excess, keep)
	return removed + n, err
}

type sourceBytes struct {
	id    string
	bytes int64
}

// sourcesOver lists the sources whose messages take more than share bytes, largest first.
func sourcesOver(ctx context.Context, e execer, share int64) ([]sourceBytes, error) {
	rows, err := e.QueryContext(ctx, "SELECT integration_id, total_bytes FROM source_stats WHERE total_bytes > ? ORDER BY total_bytes DESC", share)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	var out []sourceBytes
	for rows.Next() {
		var s sourceBytes
		if err := rows.Scan(&s.id, &s.bytes); err != nil {
			return nil, err
		}
		out = append(out, s)
	}
	return out, rows.Err()
}

// evict deletes the oldest messages of one source, or of all when source is
// empty, until at least need bytes are free. It records how far it went, which
// is how a client that was away learns that it missed something.
func evict(ctx context.Context, e execer, source string, need, keep int64) (removed, freed int64, err error) {
	where, args := "cursor <> ?", []any{keep}
	if source != "" {
		where, args = where+" AND integration_id = ?", append(args, source)
	}
	with := func(cursor int64) []any { return append(args[:len(args):len(args)], cursor) }
	var cut int64
	for freed < need {
		rows, err := e.QueryContext(ctx, "SELECT cursor, size FROM messages WHERE "+where+" AND cursor > ? ORDER BY cursor LIMIT 256", with(cut)...)
		if err != nil {
			return 0, 0, err
		}
		n := 0
		for freed < need && rows.Next() {
			var cur, size int64
			if err := rows.Scan(&cur, &size); err != nil {
				rows.Close()
				return 0, 0, err
			}
			cut, freed, n = cur, freed+size, n+1
		}
		iterErr := rows.Err()
		rows.Close()
		if iterErr != nil {
			return 0, 0, iterErr
		}
		if n == 0 {
			break
		}
	}
	if cut == 0 {
		return 0, 0, nil
	}
	res, err := e.ExecContext(ctx, "DELETE FROM messages WHERE "+where+" AND cursor <= ?", with(cut)...)
	if err != nil {
		return 0, 0, err
	}
	if _, err := e.ExecContext(ctx, "UPDATE message_stats SET evicted_cursor = MAX(evicted_cursor, ?) WHERE id = 1", cut); err != nil {
		return 0, 0, err
	}
	removed, err = res.RowsAffected()
	return removed, freed, err
}

// Prune deletes messages older than the retention window or over the storage
// limit and returns how many were removed.
func (s *Store) Prune(ctx context.Context) (int64, error) {
	tx, err := s.db.BeginTx(ctx, nil)
	if err != nil {
		return 0, err
	}
	defer tx.Rollback()
	n, err := s.pruneTx(ctx, tx)
	if err != nil {
		return 0, err
	}
	return n, tx.Commit()
}

// pruneTx reads the policy and applies it inside tx, so the policy that
// deletes is the one that is committed with the deletion.
func (s *Store) pruneTx(ctx context.Context, tx *sql.Tx) (int64, error) {
	set, err := s.settings(ctx, tx)
	if err != nil {
		return 0, err
	}
	cutoff := s.now().Add(-time.Duration(set.RetentionHours) * time.Hour)
	res, err := tx.ExecContext(ctx, "DELETE FROM messages WHERE received_at < ?", s.ms(cutoff))
	if err != nil {
		return 0, err
	}
	n, _ := res.RowsAffected()
	if _, err := tx.ExecContext(ctx, "DELETE FROM webhook_samples WHERE received_at < ?", s.ms(cutoff)); err != nil {
		return 0, err
	}
	trimmed, err := trimToSize(ctx, tx, set.MaxStorageBytes, -1)
	if err != nil {
		return 0, err
	}
	return n + trimmed, nil
}

// MessageFilter selects messages for List.
type MessageFilter struct {
	AfterCursor   int64
	BeforeCursor  int64 // 0 means unset; mutually exclusive with AfterCursor
	Limit         int
	IntegrationID string
	Protocol      string
	MinRank       int
	Query         string
	ReceivedSince time.Time // zero means unset
}

// MessagePage is one page of List results.
type MessagePage struct {
	Messages        []model.Message
	HasMore         bool
	GapDetected     bool
	OldestAvailable int64
	LatestCursor    int64
}

// Bounds returns the oldest retained cursor (latest+1 when empty) and the latest assigned cursor.
func (s *Store) Bounds(ctx context.Context) (oldest, latest int64, err error) {
	var min sql.NullInt64
	if err = s.db.QueryRowContext(ctx, "SELECT MIN(cursor) FROM messages").Scan(&min); err != nil {
		return
	}
	err = s.db.QueryRowContext(ctx, "SELECT COALESCE((SELECT seq FROM sqlite_sequence WHERE name = 'messages'), 0)").Scan(&latest)
	if err != nil {
		return
	}
	if min.Valid {
		oldest = min.Int64
	} else {
		oldest = latest + 1
	}
	return
}

// List returns messages matching f. Pages ascend by cursor (catch-up) unless BeforeCursor is set, which pages descending (history).
func (s *Store) List(ctx context.Context, f MessageFilter) (MessagePage, error) {
	if f.Limit <= 0 {
		f.Limit = 50
	}
	if f.Limit > 200 {
		f.Limit = 200
	}
	var where []string
	var args []any
	asc := f.BeforeCursor == 0
	if f.AfterCursor > 0 {
		where, args = append(where, "cursor > ?"), append(args, f.AfterCursor)
	}
	if f.BeforeCursor > 0 {
		where, args = append(where, "cursor < ?"), append(args, f.BeforeCursor)
	}
	if !f.ReceivedSince.IsZero() {
		where, args = append(where, "received_at >= ?"), append(args, s.ms(f.ReceivedSince))
	}
	if f.IntegrationID != "" {
		where, args = append(where, "integration_id = ?"), append(args, f.IntegrationID)
	}
	if f.Protocol != "" {
		where, args = append(where, "protocol = ?"), append(args, f.Protocol)
	}
	if f.MinRank > 0 {
		where, args = append(where, "priority_rank >= ?"), append(args, f.MinRank)
	}
	if q := strings.TrimSpace(f.Query); q != "" {
		where = append(where, "instr(lower(title || char(10) || text), lower(?)) > 0")
		args = append(args, q)
	}
	query := "SELECT cursor, body_json FROM messages"
	if len(where) > 0 {
		query += " WHERE " + strings.Join(where, " AND ")
	}
	if asc {
		query += " ORDER BY cursor ASC"
	} else {
		query += " ORDER BY cursor DESC"
	}
	query += " LIMIT ?"
	args = append(args, f.Limit+1)
	rows, err := s.db.QueryContext(ctx, query, args...)
	if err != nil {
		return MessagePage{}, err
	}
	defer rows.Close()
	page := MessagePage{Messages: []model.Message{}}
	for rows.Next() {
		var cur int64
		var body string
		if err := rows.Scan(&cur, &body); err != nil {
			return MessagePage{}, err
		}
		var m model.Message
		if err := json.Unmarshal([]byte(body), &m); err != nil {
			return MessagePage{}, err
		}
		m.Cursor = cur
		page.Messages = append(page.Messages, m)
	}
	if err := rows.Err(); err != nil {
		return MessagePage{}, err
	}
	if len(page.Messages) > f.Limit {
		page.HasMore = true
		page.Messages = page.Messages[:f.Limit]
	}
	if page.OldestAvailable, page.LatestCursor, err = s.Bounds(ctx); err != nil {
		return MessagePage{}, err
	}
	page.GapDetected, err = s.Gap(ctx, f.AfterCursor, page.OldestAvailable)
	return page, err
}

// Gap reports whether messages after cursor after are gone: the oldest one left
// is not the next, or the space limit removed a later one from between others.
func (s *Store) Gap(ctx context.Context, after, oldest int64) (bool, error) {
	if after <= 0 {
		return false, nil
	}
	if after < oldest-1 {
		return true, nil
	}
	var evicted int64
	err := s.db.QueryRowContext(ctx, "SELECT evicted_cursor FROM message_stats WHERE id = 1").Scan(&evicted)
	return after < evicted, err
}

// CursorByID returns the cursor of the stored message with the given id.
func (s *Store) CursorByID(ctx context.Context, id string) (int64, error) {
	var cur int64
	err := s.db.QueryRowContext(ctx, "SELECT cursor FROM messages WHERE id = ?", id).Scan(&cur)
	if errors.Is(err, sql.ErrNoRows) {
		return 0, ErrNotFound
	}
	return cur, err
}

// DeleteMessage removes one message and returns its cursor.
func (s *Store) DeleteMessage(ctx context.Context, id string) (int64, error) {
	var cur int64
	err := s.db.QueryRowContext(ctx, "DELETE FROM messages WHERE id = ? RETURNING cursor", id).Scan(&cur)
	if errors.Is(err, sql.ErrNoRows) {
		return 0, ErrNotFound
	}
	return cur, err
}

// ClearMessages removes all stored messages, and the webhook payloads they came from.
func (s *Store) ClearMessages(ctx context.Context) error {
	tx, err := s.db.BeginTx(ctx, nil)
	if err != nil {
		return err
	}
	defer tx.Rollback()
	for _, q := range []string{"DELETE FROM messages", "DELETE FROM webhook_samples"} {
		if _, err := tx.ExecContext(ctx, q); err != nil {
			return err
		}
	}
	return tx.Commit()
}
