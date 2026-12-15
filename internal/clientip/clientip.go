package clientip

import (
	"net"
	"net/netip"
	"strings"

	"github.com/jangkau-solusi-digital/titen/errs"
)

// Resolve returns the TCP peer (remoteAddr, host:port or a bare host), unless the peer is a trusted proxy: then the
// X-Forwarded-For values are walked from the right, skipping trusted hops, and the first untrusted address is the
// client. xff is only called for a trusted peer, so without trusted proxies the header is never read and a client
// can't pick its own IP to dodge rate limits or poison logs.
func Resolve(remoteAddr string, trusted []netip.Prefix, xff func() []string) string {
	peer := remoteAddr
	if host, _, err := net.SplitHostPort(peer); err == nil {
		peer = host
	}

	if len(trusted) == 0 {
		return peer
	}

	addr, err := netip.ParseAddr(peer)
	if err != nil || !isTrusted(addr, trusted) {
		return peer
	}

	return forwardedClient(xff(), peer, trusted)
}

// ParsePrefixes parses CIDRs or single IPs ("10.0.0.0/8", "192.168.1.7", "::1"); single IPs become /32 or /128.
func ParsePrefixes(cidrs []string) ([]netip.Prefix, error) {
	out := make([]netip.Prefix, 0, len(cidrs))

	for _, s := range cidrs {
		p, err := parsePrefix(s)
		if err != nil {
			return nil, errs.Wrap(err, "invalid trusted proxy %q", s)
		}

		out = append(out, p)
	}

	return out, nil
}

// forwardedClient walks the X-Forwarded-For hops right to left and returns the first untrusted one. Entries left
// of it were written by the client and can't be believed.
func forwardedClient(headers []string, peer string, trusted []netip.Prefix) string {
	client := peer

	for i := len(headers) - 1; i >= 0; i-- {
		hops := strings.Split(headers[i], ",")
		for j := len(hops) - 1; j >= 0; j-- {
			a, err := netip.ParseAddr(strings.TrimSpace(hops[j]))
			if err != nil {
				return client // garbage in the chain: stop at the last address we could verify
			}

			client = a.Unmap().String()
			if !isTrusted(a, trusted) {
				return client
			}
		}
	}

	return client
}

func isTrusted(a netip.Addr, trusted []netip.Prefix) bool {
	a = a.Unmap()
	for _, p := range trusted {
		if p.Contains(a) {
			return true
		}
	}

	return false
}

func parsePrefix(s string) (netip.Prefix, error) {
	s = strings.TrimSpace(s)
	if strings.Contains(s, "/") {
		p, err := netip.ParsePrefix(s)
		return p.Masked(), err
	}

	a, err := netip.ParseAddr(s)
	if err != nil {
		return netip.Prefix{}, err
	}

	a = a.Unmap()

	return netip.PrefixFrom(a, a.BitLen()), nil
}
