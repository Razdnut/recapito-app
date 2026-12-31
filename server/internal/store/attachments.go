package store

import (
	"context"
	"database/sql"
	"errors"

	"recapito/server/internal/model"
)

// attachmentChunk is how much of a file one row holds.
const attachmentChunk = 256 << 10

func insertAttachments(ctx context.Context, tx *sql.Tx, m model.Message) error {
	for i := range m.Attachments {
		a := &m.Attachments[i]
		if a.ID == "" {
			continue
		}
		if _, err := tx.ExecContext(ctx, "INSERT INTO attachments(id, message_id, name, content_type, size) VALUES (?,?,?,?,?)",
			a.ID, m.ID, a.Name, a.Type, a.Size); err != nil {
			return err
		}
		for seq, rest := 0, a.Data; len(rest) > 0; seq++ {
			n := min(len(rest), attachmentChunk)
			if _, err := tx.ExecContext(ctx, "INSERT INTO attachment_chunks(attachment_id, seq, data) VALUES (?,?,?)", a.ID, seq, rest[:n]); err != nil {
				return err
			}
			rest = rest[n:]
		}
		a.Data = nil
	}
	return nil
}

// Attachment describes a stored file, without its content.
func (s *Store) Attachment(ctx context.Context, id string) (model.Attachment, error) {
	a := model.Attachment{ID: id}
	err := s.db.QueryRowContext(ctx, "SELECT name, content_type, size FROM attachments WHERE id = ?", id).Scan(&a.Name, &a.Type, &a.Size)
	if errors.Is(err, sql.ErrNoRows) {
		return a, ErrNotFound
	}
	return a, err
}

// AttachmentChunk returns one piece of a stored file, numbered from 0. Past the
// last piece, or once the message is gone, it returns ErrNotFound.
func (s *Store) AttachmentChunk(ctx context.Context, id string, seq int) ([]byte, error) {
	var data []byte
	err := s.db.QueryRowContext(ctx, "SELECT data FROM attachment_chunks WHERE attachment_id = ? AND seq = ?", id, seq).Scan(&data)
	if errors.Is(err, sql.ErrNoRows) {
		return nil, ErrNotFound
	}
	return data, err
}
