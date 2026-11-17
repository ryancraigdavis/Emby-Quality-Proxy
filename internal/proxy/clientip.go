package proxy

import (
	"net/http"
	"net/netip"
	"strings"
)

// Resolver decides which address is the real client, trusting forwarding headers only
// when the TCP peer is a configured proxy.
type Resolver struct {
	Trusted []netip.Prefix
}

func (r Resolver) ClientIP(req *http.Request) netip.Addr {
	peer := peerAddr(req.RemoteAddr)
	if !r.trusts(peer) {
		return peer
	}
	return firstValid(lastForwardedFor(req.Header), parseAddr(req.Header.Get("X-Real-IP")), peer)
}

func (r Resolver) Proto(req *http.Request) string {
	forwarded := strings.ToLower(req.Header.Get("X-Forwarded-Proto"))
	if r.trusts(peerAddr(req.RemoteAddr)) && (forwarded == "http" || forwarded == "https") {
		return forwarded
	}
	if req.TLS != nil {
		return "https"
	}
	return "http"
}

func (r Resolver) trusts(addr netip.Addr) bool {
	for _, prefix := range r.Trusted {
		if prefix.Contains(addr) {
			return true
		}
	}
	return false
}

func peerAddr(remoteAddr string) netip.Addr {
	ap, err := netip.ParseAddrPort(remoteAddr)
	if err != nil {
		return netip.Addr{}
	}
	return ap.Addr().Unmap()
}

// lastForwardedFor returns the right-most X-Forwarded-For entry: the one the trusted
// proxy itself appended, which the original client cannot forge.
func lastForwardedFor(h http.Header) netip.Addr {
	entries := strings.Split(strings.Join(h.Values("X-Forwarded-For"), ","), ",")
	return parseAddr(entries[len(entries)-1])
}

func parseAddr(s string) netip.Addr {
	addr, err := netip.ParseAddr(strings.TrimSpace(s))
	if err != nil {
		return netip.Addr{}
	}
	return addr.Unmap()
}

func firstValid(addrs ...netip.Addr) netip.Addr {
	for _, a := range addrs {
		if a.IsValid() {
			return a
		}
	}
	return netip.Addr{}
}
