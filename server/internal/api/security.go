package api

import (
	"context"
	"fmt"
	"net/http"
	"net/netip"
	"sync"
	"time"

	"recapito/server/internal/model"
)

// Security events: one log line each, with the client's address, so an attack
// can be seen and tools that block addresses have something to read. The three
// that matter to a person also reach the phones as a message.

const (
	eventLogin              = "login"
	eventLoginFailed        = "login_failed"
	eventLoginThrottled     = "login_throttled"
	eventCredentialRejected = "credential_rejected"
	eventThrottled          = "credential_throttled"
	eventDevicePaired       = "device_paired"
)

const (
	// failureAlertCount failed attempts within failureWindowLen raise one alert,
	// and no other follows for failureAlertPause.
	failureAlertCount = 20
	failureWindowLen  = 10 * time.Minute
	failureAlertPause = 6 * time.Hour
)

// failureWindow counts failed attempts from all addresses together.
type failureWindow struct {
	mu      sync.Mutex
	start   time.Time
	count   int
	alerted time.Time
}

// add counts one failure and reports whether it is the one to alert on.
func (f *failureWindow) add(now time.Time) bool {
	f.mu.Lock()
	defer f.mu.Unlock()
	if now.Sub(f.start) > failureWindowLen {
		f.start, f.count = now, 0
	}
	f.count++
	if f.count < failureAlertCount || !f.alerted.IsZero() && now.Sub(f.alerted) < failureAlertPause {
		return false
	}
	f.alerted = now
	return true
}

// securityEvent logs an event with the client's address and the route pattern,
// never the URL, which can hold a secret.
func (s *Server) securityEvent(r *http.Request, event string) {
	s.log.Warn("security", "event", event, "ip", s.shownIP(r), "route", r.Pattern)
}

// securityFailure logs a failed attempt and alerts the phones when they pile up.
func (s *Server) securityFailure(r *http.Request, event string) {
	s.securityEvent(r, event)
	if s.failures.add(s.now()) {
		s.securityAlert(r.Context(), model.PriorityHigh, "Repeated failed access attempts",
			fmt.Sprintf("%d attempts with a wrong password or key in the last %d minutes, the latest from %s. It may be an attack, or a sender that still uses an old key. The server log lists every address.",
				failureAlertCount, int(failureWindowLen/time.Minute), s.shownIP(r)))
	}
}

// checkFailed charges a failed credential check to the client's budget. Only a
// request that presented a credential is a security event: opening the sign-in
// page or a scanner asking for a random path is not an attempt.
func (s *Server) checkFailed(r *http.Request, presented bool) (ok bool, wait time.Duration) {
	ok, wait = s.authFail.Allow(s.clientKey(r))
	if presented {
		event := eventCredentialRejected
		if !ok {
			event = eventThrottled
		}
		s.securityFailure(r, event)
	}
	return ok, wait
}

// shownIP is the client's address for people and logs. The older forwarded
// switch passes on whatever the header held, so only a real address is shown.
func (s *Server) shownIP(r *http.Request) string {
	a, err := netip.ParseAddr(s.clientIP(r))
	if err != nil {
		return "unknown"
	}
	return a.String()
}

// securityAlert stores a message from the server itself. A failure is logged
// and must not stop the request that caused it.
func (s *Server) securityAlert(ctx context.Context, level model.MappedPriority, title, text string) {
	if !s.cfg.SecurityAlerts {
		return
	}
	prio := model.WebhookDefaultPriority()
	prio.Mapped, prio.MappedRank = level, level.Rank()
	// The client may hang up; the alert is for someone else.
	_, err := s.publish(context.WithoutCancel(ctx), model.Message{
		Source:   model.SourceInfo{IntegrationID: "recapito", Protocol: model.ProtocolRecapito, Name: "Recapito"},
		Title:    title,
		Text:     text,
		Priority: prio,
	}, "")
	if err != nil {
		s.log.Error("storage error", "op", "security alert", "err", err.Error())
	}
}
