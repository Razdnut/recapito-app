package api

import (
	"fmt"
	"net"
	"net/http"
	"net/netip"
	"strings"
)

// privateRanges is what "private" stands for in RECAPITO_TRUSTED_PROXIES:
// loopback plus the RFC 1918 and RFC 4193 ranges that Docker networks, LANs
// and tunnels such as Pangolin's site connector use.
var privateRanges = []string{"127.0.0.0/8", "::1/128", "10.0.0.0/8", "172.16.0.0/12", "192.168.0.0/16", "fc00::/7"}

// ParseTrustedProxies reads a list of addresses and CIDR ranges separated by
// commas or spaces; the word "private" adds loopback and the private ranges.
func ParseTrustedProxies(s string) ([]netip.Prefix, error) {
	var out []netip.Prefix
	for _, f := range strings.FieldsFunc(s, func(r rune) bool { return r == ',' || r == ' ' || r == '\t' || r == '\n' }) {
		if strings.EqualFold(f, "private") {
			for _, p := range privateRanges {
				out = append(out, netip.MustParsePrefix(p))
			}
			continue
		}
		if strings.Contains(f, "/") {
			p, err := netip.ParsePrefix(f)
			if err != nil {
				return nil, fmt.Errorf("%q is not a CIDR range", f)
			}
			out = append(out, p.Masked())
			continue
		}
		a, err := netip.ParseAddr(f)
		if err != nil {
			return nil, fmt.Errorf("%q is not an IP address, CIDR range or \"private\"", f)
		}
		a = a.Unmap()
		out = append(out, netip.PrefixFrom(a, a.BitLen()))
	}
	return out, nil
}

func (s *Server) isTrustedProxy(a netip.Addr) bool {
	for _, p := range s.cfg.TrustedProxies {
		if p.Contains(a) {
			return true
		}
	}
	return false
}

func peerAddr(r *http.Request) (netip.Addr, bool) {
	ap, err := netip.ParseAddrPort(r.RemoteAddr)
	if err != nil {
		return netip.Addr{}, false
	}
	return ap.Addr().Unmap(), true
}

// fromTrustedProxy reports whether the request's TCP peer may set forwarded headers.
func (s *Server) fromTrustedProxy(r *http.Request) bool {
	if len(s.cfg.TrustedProxies) == 0 {
		return s.cfg.TrustForwardedFor
	}
	peer, ok := peerAddr(r)
	return ok && s.isTrustedProxy(peer)
}

// clientIP is the address a request comes from, for the per-address limits and
// the security log.
//
// With trusted proxies, X-Forwarded-For is read from right to left, skipping
// every trusted proxy, and the first other address is the client: entries to
// its left were written by the client itself and can be anything. An entry
// that does not parse ends the walk at the nearest proxy, so a garbled header
// can never move a client onto someone else's budget.
func (s *Server) clientIP(r *http.Request) string {
	if len(s.cfg.TrustedProxies) == 0 {
		if s.cfg.TrustForwardedFor {
			// Older single-proxy mode: the last entry, from any peer.
			if xff := r.Header.Get("X-Forwarded-For"); xff != "" {
				parts := strings.Split(xff, ",")
				if ip := strings.TrimSpace(parts[len(parts)-1]); ip != "" {
					return ip
				}
			}
		}
		host, _, err := net.SplitHostPort(r.RemoteAddr)
		if err != nil {
			return r.RemoteAddr
		}
		return host
	}
	peer, ok := peerAddr(r)
	if !ok {
		return r.RemoteAddr
	}
	if !s.isTrustedProxy(peer) {
		return peer.String()
	}
	var hops []string
	for _, v := range r.Header.Values("X-Forwarded-For") {
		hops = append(hops, strings.Split(v, ",")...)
	}
	nearest := peer
	for i := len(hops) - 1; i >= 0; i-- {
		a, ok := parseHop(strings.TrimSpace(hops[i]))
		if !ok {
			break
		}
		if !s.isTrustedProxy(a) {
			return a.String()
		}
		nearest = a
	}
	return nearest.String()
}

// clientKey is what the per-address limits count against: the client's address,
// or its /64 network for IPv6. One IPv6 connection usually holds a whole /64,
// so counting single addresses would give one client an endless budget.
func (s *Server) clientKey(r *http.Request) string {
	ip := s.clientIP(r)
	a, err := netip.ParseAddr(ip)
	if err != nil || !a.Unmap().Is6() {
		return ip
	}
	p, err := a.WithZone("").Prefix(64)
	if err != nil {
		return ip
	}
	return p.String()
}

// parseHop accepts a bare address, as proxies write it, or one with a port.
func parseHop(h string) (netip.Addr, bool) {
	if a, err := netip.ParseAddr(h); err == nil {
		return a.Unmap(), true
	}
	if ap, err := netip.ParseAddrPort(h); err == nil {
		return ap.Addr().Unmap(), true
	}
	return netip.Addr{}, false
}

// forwardedHTTPS reports whether a trusted proxy received the request over
// HTTPS. A proxy chain may list one scheme per hop; the first is the client's.
func (s *Server) forwardedHTTPS(r *http.Request) bool {
	if !s.fromTrustedProxy(r) {
		return false
	}
	first, _, _ := strings.Cut(r.Header.Get("X-Forwarded-Proto"), ",")
	return strings.EqualFold(strings.TrimSpace(first), "https")
}
