package api

import (
	"context"
	"encoding/json"
	"fmt"
	"net/http"
	"slices"

	"recapito/server/internal/hub"
	"recapito/server/internal/model"
	"recapito/server/internal/store"
)

// publish stores m and only then announces it to connected streams, so no
// client ever sees a message that a crash could lose. A non-empty credential
// makes the store re-check the source credential inside the write. pubMu keeps
// commit order and announcement order identical; otherwise a lower cursor could
// reach a stream after a higher one and be skipped as already seen.
func (s *Server) publish(ctx context.Context, m model.Message, credential string) (model.Message, error) {
	m.Metadata.FallbackNotices = capNotices(m.Metadata.FallbackNotices)
	s.pubMu.Lock()
	defer s.pubMu.Unlock()
	insert := func() (model.Message, error) {
		if credential != "" {
			return s.st.InsertSourceMessage(ctx, m, credential)
		}
		return s.st.InsertMessage(ctx, m)
	}
	saved, err := insert()
	if err != nil && len(m.Attachments) > 0 && store.IsFull(err) {
		// The text may still fit, and it matters more than the files.
		m.Metadata.FallbackNotices = append(m.Metadata.FallbackNotices, "files were not stored: the server's disk is full")
		m.Attachments = slices.DeleteFunc(slices.Clone(m.Attachments), func(a model.Attachment) bool { return a.URL == "" })
		saved, err = insert()
	}
	if err != nil {
		return model.Message{}, err
	}
	if payload, err := json.Marshal(saved); err == nil {
		s.hub.Publish(hub.Event{Kind: "message", Cursor: saved.Cursor, Payload: payload})
	}
	return saved, nil
}

const (
	maxNotices     = 20
	maxNoticeRunes = 300
)

// capNotices bounds what Recapito itself adds to a message. A receiver may note
// every part it skips, which could make a small request many times larger in storage.
func capNotices(in []string) []string {
	if len(in) == 0 {
		return in
	}
	out := make([]string, 0, min(len(in), maxNotices+1))
	for i, n := range in {
		if i == maxNotices {
			out = append(out, fmt.Sprintf("and %d more notices", len(in)-maxNotices))
			break
		}
		out = append(out, hookTruncate(n, maxNoticeRunes))
	}
	return out
}

// internalError answers a failed storage operation. Storage that cannot take
// the write now (full, read-only, locked) is a retryable 503 so senders try
// again; everything else is a 500. Only the operation name and error text are
// logged, which never contain request bodies or credentials.
func (s *Server) internalError(w http.ResponseWriter, op string, err error) {
	s.log.Error("storage error", "op", op, "err", err.Error())
	if store.IsUnavailable(err) {
		w.Header().Set("Retry-After", "5")
		writeError(w, http.StatusServiceUnavailable, "storage_unavailable", "Storage is temporarily unavailable. Try again later.")
		return
	}
	writeError(w, http.StatusInternalServerError, "internal", "Internal error.")
}
