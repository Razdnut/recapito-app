package api

import (
	"encoding/json"
	"fmt"
	"net/http"
	"strconv"
	"time"

	"recapito/server/internal/store"
)

// streamWriteTimeout bounds one frame write so a stalled client cannot hold a stream slot.
const streamWriteTimeout = 15 * time.Second

func (s *Server) handleStream(w http.ResponseWriter, r *http.Request) {
	rd, ok := s.readerAuth(w, r)
	if !ok {
		return
	}
	var after int64
	raw := r.URL.Query().Get("after_cursor")
	if raw == "" {
		raw = r.Header.Get("Last-Event-ID")
	}
	hasAfter := raw != ""
	if hasAfter {
		var err error
		if after, err = strconv.ParseInt(raw, 10, 64); err != nil || after < 0 {
			writeError(w, http.StatusBadRequest, "invalid_cursor", "Cursor must be a non-negative integer.")
			return
		}
	}
	release, ok := s.streams.Acquire(rd.key)
	if !ok {
		w.Header().Set("Retry-After", "30")
		writeError(w, http.StatusTooManyRequests, "too_many_connections", "Too many open event streams.")
		return
	}
	defer release()

	// Register before the first authorization re-check: a revocation that lands
	// after this point finds the subscriber and closes it, and one that landed
	// before is caught by the check, so no stream can slip through between them.
	// Subscribing and reading the latest cursor happen under the lock that orders
	// commits with their announcements, so every message above that cursor is
	// announced to this subscription and none below it is.
	s.pubMu.Lock()
	sub := s.hub.Subscribe(rd.deviceID)
	oldest, latest, boundsErr := s.st.Bounds(r.Context())
	gap := false
	if boundsErr == nil {
		gap, boundsErr = s.st.Gap(r.Context(), after, oldest)
	}
	// The integrations that exist now, for a phone that was away when one was
	// deleted; a later deletion is announced to this subscription.
	integrations := []string{}
	if boundsErr == nil {
		var list []store.Integration
		list, boundsErr = s.st.Integrations(r.Context())
		for _, i := range list {
			integrations = append(integrations, i.ID)
		}
	}
	s.pubMu.Unlock()
	defer s.hub.Unsubscribe(sub)
	if !s.stillAuthorized(r, rd) {
		s.denyAuth(w, r, false)
		return
	}

	rc := http.NewResponseController(w)
	// The server's read and write timeouts must not end a long-lived stream;
	// each frame sets its own write deadline instead.
	_ = rc.SetReadDeadline(time.Time{})
	hdr := w.Header()
	hdr.Set("Content-Type", "text/event-stream")
	hdr.Set("X-Accel-Buffering", "no")
	w.WriteHeader(http.StatusOK)

	// The subscription above predates the replay, so a message stored during it is not missed;
	// duplicates are skipped by cursor.
	send := func(id int64, event string, data []byte) bool {
		_ = rc.SetWriteDeadline(time.Now().Add(streamWriteTimeout))
		var err error
		if id > 0 {
			_, err = fmt.Fprintf(w, "id: %d\nevent: %s\ndata: %s\n\n", id, event, data)
		} else {
			_, err = fmt.Fprintf(w, "event: %s\ndata: %s\n\n", event, data)
		}
		return err == nil && rc.Flush() == nil
	}

	if boundsErr != nil {
		return
	}
	ready, _ := json.Marshal(map[string]any{
		"type": "ready", "server_time": s.now().Format(time.RFC3339), "latest_cursor": latest, "gap_detected": gap,
		"heartbeat_seconds": int(s.cfg.HeartbeatInterval / time.Second), "integration_ids": integrations,
	})
	if !send(0, "ready", ready) {
		return
	}
	lastSent := after
	if !hasAfter {
		lastSent = latest
	}
	// Replay stops at the cursor that was latest after subscribing. Everything
	// stored later is in the subscription queue, and that queue is the only
	// source for it, so a clear or delete announced after a message can never
	// overtake a replayed message it should have followed.
	replaying := hasAfter
	for replaying {
		page, err := s.st.List(r.Context(), store.MessageFilter{AfterCursor: lastSent, Limit: 200})
		if err != nil {
			return
		}
		for _, m := range page.Messages {
			if m.Cursor > latest {
				replaying = false
				break
			}
			// Authorization is re-checked before every frame, so a session that
			// ends mid-replay reads nothing more.
			select {
			case <-sub.Done:
				return
			default:
			}
			if !s.stillAuthorized(r, rd) {
				return
			}
			data, _ := json.Marshal(m)
			if !send(m.Cursor, "message", data) {
				return
			}
			lastSent = m.Cursor
		}
		if !page.HasMore {
			break
		}
	}

	tick := time.NewTicker(s.cfg.HeartbeatInterval)
	defer tick.Stop()
	for {
		select {
		case <-r.Context().Done():
			return
		case <-sub.Done:
			return
		case e := <-sub.C:
			// Authorization is checked per event: a revoked device or ended
			// session never receives a frame sent after the revocation.
			if !s.stillAuthorized(r, rd) {
				return
			}
			if e.Kind == "message" {
				if e.Cursor <= lastSent {
					continue
				}
				lastSent = e.Cursor
				if !send(e.Cursor, "message", e.Payload) {
					return
				}
				continue
			}
			if !send(0, e.Kind, e.Payload) {
				return
			}
		case <-tick.C:
			// Re-check the credential so a revoked device or expired session
			// ends even if the revocation event was missed.
			if !s.stillAuthorized(r, rd) {
				return
			}
			hb := fmt.Sprintf(`{"type":"heartbeat","server_time":%q}`, s.now().Format(time.RFC3339))
			if !send(0, "heartbeat", []byte(hb)) {
				return
			}
		}
	}
}

func (s *Server) stillAuthorized(r *http.Request, rd reader) bool {
	if rd.deviceID != "" {
		_, err := s.st.DeviceByCredential(r.Context(), bearer(r))
		return err == nil
	}
	c, err := r.Cookie(sessionCookie)
	if err != nil {
		return false
	}
	_, err = s.st.SessionByToken(r.Context(), c.Value)
	return err == nil
}
