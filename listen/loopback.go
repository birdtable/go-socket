package listen

import (
	"context"
	"fmt"
	"net"
	"net/netip"
	"strings"
)

// lookupFunc is how a name is resolved for LoopbackOnly: one call, under Listen's ctx.
type lookupFunc func(ctx context.Context, host string) ([]netip.Addr, error)

// resolve is the system's own lookup.
func resolve(ctx context.Context, host string) ([]netip.Addr, error) {
	return net.DefaultResolver.LookupNetIP(ctx, "ip", host)
}

// loopbackAddr is addr with its host replaced by the loopback IP to bind, or
// why not: an error wrapping ErrNotLoopback. A name is resolved once and each
// answer must be loopback; IPv4 is chosen first when both are.
func loopbackAddr(ctx context.Context, addr string, lookup lookupFunc) (string, error) {
	host, port, err := net.SplitHostPort(addr)
	if err != nil {
		return "", fmt.Errorf("%w: %q: %w", ErrNotLoopback, addr, err)
	}
	if host == "" {
		return "", fmt.Errorf("%w: %q has no host, which listens on every interface", ErrNotLoopback, addr)
	}
	if ip, err := netip.ParseAddr(host); err == nil {
		if !ip.IsLoopback() {
			return "", fmt.Errorf("%w: %s", ErrNotLoopback, ip)
		}
		return addr, nil
	}
	ips, err := lookup(ctx, strings.TrimSuffix(host, "."))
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
		if ip.Is4() {
			pick = ip
		}
	}
	return net.JoinHostPort(pick.String(), port), nil
}
