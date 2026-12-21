package api

import (
	"errors"
	"io"
	"net/http"
	"net/url"
	"strconv"
	"strings"
	"time"
	"unicode/utf8"

	"recapito/server/internal/model"
	"recapito/server/internal/secret"
	"recapito/server/internal/store"
)

// hookStyle holds how one webhook protocol words its answers. Discord answers
// with JSON objects and Slack with bare words, and senders parse those answers,
// so each receiver writes its own.
type hookStyle struct {
	protocol string
	// fail writes an error answer. detail lists unsupported features when non-empty.
	fail func(w http.ResponseWriter, status int, kind hookError, detail []string)
}

// hookError is the reason an answer is an error, mapped to each protocol's own words.
type hookError int

const (
	errBadSecret hookError = iota
	errDisabled
	errTooLarge
	errBadBody
	errBadType
	errEmpty
	errTooLong
	errBadValue
	errUnsupported
	errRateLimited
	errStorage
	errInternal
)

// hookIntegration authenticates a webhook request by the secret path segment,
// which is the integration's source credential. An unknown secret, a secret of
// another protocol and a malformed secret answer identically so a probe learns
// nothing about which credentials exist. It returns false after answering.
func (s *Server) hookIntegration(w http.ResponseWriter, r *http.Request, st hookStyle) (store.Integration, string, bool) {
	tok := r.PathValue("secret")
	reject := func() (store.Integration, string, bool) {
		if ok, wait := s.authFail.Allow(s.clientIP(r)); !ok {
			w.Header().Set("Retry-After", retrySeconds(wait))
			st.fail(w, http.StatusTooManyRequests, errRateLimited, nil)
			return store.Integration{}, "", false
		}
		st.fail(w, statusForBadSecret(st.protocol), errBadSecret, nil)
		return store.Integration{}, "", false
	}
	if !secret.HasPrefix(tok, secret.PrefixSource) {
		return reject()
	}
	integ, err := s.st.IntegrationByCredential(r.Context(), tok)
	if err != nil {
		if errors.Is(err, store.ErrNotFound) {
			return reject()
		}
		s.hookStorageError(w, "hook lookup", err, st)
		return store.Integration{}, "", false
	}
	if integ.Protocol != st.protocol {
		return reject()
	}
	if !integ.Enabled {
		st.fail(w, http.StatusForbidden, errDisabled, nil)
		return store.Integration{}, "", false
	}
	if ok, wait := s.sourceRL.Allow(integ.ID); !ok {
		w.Header().Set("Retry-After", retrySeconds(wait))
		st.fail(w, http.StatusTooManyRequests, errRateLimited, nil)
		return store.Integration{}, "", false
	}
	return integ, tok, true
}

func statusForBadSecret(protocol string) int {
	if protocol == "slack" {
		return http.StatusForbidden
	}
	return http.StatusUnauthorized
}

func retrySeconds(wait time.Duration) string {
	return strconv.Itoa(int((wait + time.Second - 1) / time.Second))
}

// hookStorageError answers a failed store call in the protocol's own words,
// keeping the retryable 503 for storage that cannot take the write.
func (s *Server) hookStorageError(w http.ResponseWriter, op string, err error, st hookStyle) {
	s.log.Error("storage error", "op", op, "err", err.Error())
	if store.IsUnavailable(err) {
		w.Header().Set("Retry-After", "5")
		st.fail(w, http.StatusServiceUnavailable, errStorage, nil)
		return
	}
	st.fail(w, http.StatusInternalServerError, errInternal, nil)
}

// hookPublish saves msg for the integration and answers a failure itself. The
// credential is re-checked inside the write, so a rotation between the lookup
// and the commit cannot let a stale secret through.
func (s *Server) hookPublish(w http.ResponseWriter, r *http.Request, msg model.Message, tok string, st hookStyle) (model.Message, bool) {
	saved, err := s.publish(r.Context(), msg, tok)
	if err == nil {
		return saved, true
	}
	switch {
	case errors.Is(err, store.ErrNotFound):
		st.fail(w, statusForBadSecret(st.protocol), errBadSecret, nil)
	case errors.Is(err, store.ErrInvalid):
		st.fail(w, http.StatusBadRequest, errEmpty, nil)
	default:
		s.hookStorageError(w, "hook store", err, st)
	}
	return model.Message{}, false
}

// hookBody reads the whole body under the size limit. It answers 413 or 400
// itself and returns false on failure.
func (s *Server) hookBody(w http.ResponseWriter, r *http.Request, st hookStyle) ([]byte, bool) {
	if r.ContentLength > s.cfg.MaxBodyBytes {
		st.fail(w, http.StatusRequestEntityTooLarge, errTooLarge, nil)
		return nil, false
	}
	b, err := io.ReadAll(http.MaxBytesReader(w, r.Body, s.cfg.MaxBodyBytes))
	if err != nil {
		var mbe *http.MaxBytesError
		if errors.As(err, &mbe) {
			st.fail(w, http.StatusRequestEntityTooLarge, errTooLarge, nil)
		} else {
			st.fail(w, http.StatusBadRequest, errBadBody, nil)
		}
		return nil, false
	}
	return b, true
}

// hookHTTPURL reports whether raw is an absolute http or https URL. Other
// schemes (javascript:, data:, file:, intent:) never reach a stored message.
func hookHTTPURL(raw string) bool {
	u, err := url.Parse(raw)
	if err != nil || u.Host == "" {
		return false
	}
	return u.Scheme == "http" || u.Scheme == "https"
}

func hookRunes(s string) int { return utf8.RuneCountInString(s) }

func hookTruncate(s string, max int) string {
	if hookRunes(s) <= max {
		return s
	}
	r := []rune(s)
	return strings.TrimSpace(string(r[:max-1])) + "…"
}
