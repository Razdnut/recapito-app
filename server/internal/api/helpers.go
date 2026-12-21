package api

import (
	"context"
	"encoding/json"
	"net/http"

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
	s.pubMu.Lock()
	defer s.pubMu.Unlock()
	var saved model.Message
	var err error
	if credential != "" {
		saved, err = s.st.InsertSourceMessage(ctx, m, credential)
	} else {
		saved, err = s.st.InsertMessage(ctx, m)
	}
	if err != nil {
		return model.Message{}, err
	}
	if payload, err := json.Marshal(saved); err == nil {
		s.hub.Publish(hub.Event{Kind: "message", Cursor: saved.Cursor, Payload: payload})
	}
	return saved, nil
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
