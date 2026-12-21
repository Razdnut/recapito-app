package api

import (
	"errors"
	"io"
	"net/http"
	"net/url"
	"strconv"
	"time"
	"unicode/utf8"

	"recapito/server/internal/store"
)

var errBodyTooLarge = errors.New("body too large")

// readBody reads a whole receiver request body under the configured limit.
// Reading to the end makes the limit cover chunked bodies too.
func (s *Server) readBody(w http.ResponseWriter, r *http.Request) ([]byte, error) {
	if r.ContentLength > s.cfg.MaxBodyBytes {
		return nil, errBodyTooLarge
	}
	b, err := io.ReadAll(http.MaxBytesReader(w, r.Body, s.cfg.MaxBodyBytes))
	if err != nil {
		var mbe *http.MaxBytesError
		if errors.As(err, &mbe) {
			return nil, errBodyTooLarge
		}
		return nil, err
	}
	return b, nil
}

// isTooLarge reports whether err came from exceeding the body limit.
func isTooLarge(err error) bool {
	var mbe *http.MaxBytesError
	return errors.Is(err, errBodyTooLarge) || errors.As(err, &mbe)
}

// safeHTTPURL reports whether raw is an absolute http or https URL. Click
// links must never carry javascript:, data:, file: or intent: schemes.
func safeHTTPURL(raw string) bool {
	if len(raw) > 2048 {
		return false
	}
	u, err := url.Parse(raw)
	if err != nil {
		return false
	}
	return (u.Scheme == "http" || u.Scheme == "https") && u.Host != ""
}

func validText(s string) bool { return utf8.ValidString(s) }

// failFunc writes a protocol-shaped error: each receiver answers in the error
// format its own senders already parse.
type failFunc func(w http.ResponseWriter, status int, msg string)

// receiverRateLimited answers 429 with Retry-After in the receiver's shape.
func receiverRateLimited(w http.ResponseWriter, wait time.Duration, fail failFunc) {
	w.Header().Set("Retry-After", strconv.Itoa(int((wait+time.Second-1)/time.Second)))
	fail(w, http.StatusTooManyRequests, "too many requests, try again later")
}

// receiverStoreError answers a failed storage write: storage that cannot take
// it now is a retryable 503 so the sender retries, anything else a 500.
func (s *Server) receiverStoreError(w http.ResponseWriter, op string, err error, fail failFunc) {
	s.log.Error("storage error", "op", op, "err", err.Error())
	if store.IsUnavailable(err) {
		w.Header().Set("Retry-After", "5")
		fail(w, http.StatusServiceUnavailable, "storage is temporarily unavailable, try again later")
		return
	}
	fail(w, http.StatusInternalServerError, "internal error")
}
