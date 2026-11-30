package listen

import (
	"context"
	"fmt"
	"net"
	"net/netip"
	"strings"
	"unicode/utf8"
)

// lookupFunc is how a name is resolved for LoopbackOnly: one call, under Listen's ctx.
type lookupFunc func(ctx context.Context, host string) ([]netip.Addr, error)

func resolve(ctx context.Context, host string) ([]netip.Addr, error) {
	return net.DefaultResolver.LookupNetIP(ctx, "ip", host)
}

// loopbackAddr is addr with its host replaced by the loopback IP to bind, or
// an error wrapping ErrNotLoopback. Only localhost is resolved, once.
func loopbackAddr(ctx context.Context, addr string, lookup lookupFunc) (string, error) {
	host, port, err := net.SplitHostPort(addr)
	if err != nil {
		return "", fmt.Errorf("%w: %q: %w", ErrNotLoopback, addr, err)
	}
	if ip, err := netip.ParseAddr(host); err == nil {
		if !ip.IsLoopback() {
			return "", fmt.Errorf("%w: %s", ErrNotLoopback, ip)
		}
		return addr, nil
	}
	// Any other name, and an empty host, is refused before a lookup; localhost by ASCII alone (not the long s).
	if strings.IndexFunc(host, func(r rune) bool { return r >= utf8.RuneSelf }) >= 0 || !strings.EqualFold(strings.TrimSuffix(host, "."), "localhost") {
		return "", fmt.Errorf("%w: %q is not a loopback IP or localhost", ErrNotLoopback, host)
	}
	ips, err := lookup(ctx, "localhost")
	if err != nil {
		return "", fmt.Errorf("%w: %q does not resolve: %w", ErrNotLoopback, host, err)
	}
	if len(ips) == 0 {
		return "", fmt.Errorf("%w: %q resolves to nothing", ErrNotLoopback, host)
	}
	pick := ips[0].Unmap()
	for _, ip := range ips {
		ip = ip.Unmap()
		if !ip.IsLoopback() {
			return "", fmt.Errorf("%w: %q resolves to %s", ErrNotLoopback, host, ip)
		}
		if ip.Is4() && !pick.Is4() {
			pick = ip
		}
	}
	return net.JoinHostPort(pick.String(), port), nil
}
