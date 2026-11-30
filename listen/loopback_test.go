package listen

import (
	"context"
	"errors"
	"fmt"
	"io"
	"net"
	"net/http"
	"net/netip"
	"strings"
	"testing"
	"time"
)

// planted makes Listen's one lookup of a name answer addrs, and counts the lookups. Nothing here runs in
// parallel with another test that plants: the lookup is the package's, one at a time.
func planted(t *testing.T, addrs ...string) *int {
	t.Helper()
	var asked int
	old := lookupIP
	lookupIP = func(_ context.Context, _ string) ([]netip.Addr, error) {
		asked++
		var out []netip.Addr
		for _, a := range addrs {
			out = append(out, netip.MustParseAddr(a))
		}
		return out, nil
	}
	t.Cleanup(func() { lookupIP = old })
	return &asked
}

// A port nothing listens on now, to name in an address Listen must refuse: after the refusal, binding it
// still works, so Listen bound nothing.
func freePort(t *testing.T) string {
	t.Helper()
	l, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	_, port, _ := net.SplitHostPort(l.Addr().String())
	if err := l.Close(); err != nil {
		t.Fatal(err)
	}
	return port
}

// LoopbackOnly refuses a TCP address that is not loopback, by an error that wraps ErrNotLoopback, and binds
// nothing: an address on every interface, a private address, no host at all, and a name that resolves to a
// private address.
//
// What it costs when this fails: a program that meant to be reachable from this machine alone is reachable
// from the network.
func TestLoopbackOnlyRefusesAnAddressThatIsNotLoopbackAndBindsNothing(t *testing.T) { //nolint:paralleltest // plants the package's lookup
	planted(t, "192.168.1.10")
	port := freePort(t)
	for _, host := range []string{"0.0.0.0", "192.168.1.10", "", "[::]", "shop.example"} {
		addr := host + ":" + port
		l, err := Listen(soon(t), addr, LoopbackOnly())
		if !errors.Is(err, ErrNotLoopback) || l != nil {
			t.Errorf("Listen(%q, LoopbackOnly()) = %v, %v, and want ErrNotLoopback", addr, l, err)
		}
		probe, perr := net.Listen("tcp", "127.0.0.1:"+port)
		if perr != nil {
			t.Errorf("after the refusal of %q the port is taken: %v", addr, perr)
			continue
		}
		_ = probe.Close()
	}
	// No host at all listens on every interface, whatever a lookup of "" would say.
	planted(t, "127.0.0.1")
	if _, err := Listen(soon(t), ":"+port, LoopbackOnly()); !errors.Is(err, ErrNotLoopback) {
		t.Errorf("an address with no host: %v, and want ErrNotLoopback", err)
	}
	// A name any of whose answers is not loopback is refused, whatever its first answer is.
	planted(t, "127.0.0.1", "192.168.1.10")
	if _, err := Listen(soon(t), "mixed.example:"+port, LoopbackOnly()); !errors.Is(err, ErrNotLoopback) {
		t.Errorf("a name answering loopback and a private address: %v, and want ErrNotLoopback", err)
	}
}

// A name is resolved once, and the listener is bound to the IP that was checked, IPv4 first when both are
// loopback; a loopback IP in the address needs no lookup.
//
// What it costs when this fails: a second lookup can land on another address than the one checked.
func TestLoopbackOnlyResolvesANameOnceAndBindsTheCheckedIP(t *testing.T) { //nolint:paralleltest // plants the package's lookup
	asked := planted(t, "::1", "127.0.0.1")
	l, err := Listen(soon(t), "localhost:0", LoopbackOnly())
	if err != nil {
		t.Fatal(err)
	}
	defer l.Close()
	if got := l.Addr().(*net.TCPAddr).IP.String(); got != "127.0.0.1" {
		t.Errorf("bound %s, and want 127.0.0.1, the IPv4 one first", got)
	}
	if *asked != 1 {
		t.Errorf("the name was looked up %d times, and want once", *asked)
	}
	// Any name, not localhost alone, is bound at the IP that was checked and not at the name.
	named, err := Listen(soon(t), "app.example:0", LoopbackOnly())
	if err != nil {
		t.Fatalf("a name that resolves to loopback: %v", err)
	}
	if got := named.Addr().(*net.TCPAddr).IP.String(); got != "127.0.0.1" {
		t.Errorf("a name was bound at %s, and want the checked 127.0.0.1", got)
	}
	_ = named.Close()
	for _, addr := range []string{"127.0.0.1:0", "[::1]:0"} {
		before := *asked
		l, err := Listen(soon(t), addr, LoopbackOnly())
		if err != nil {
			t.Fatalf("Listen(%q, LoopbackOnly()): %v", addr, err)
		}
		if got := l.Addr().(*net.TCPAddr).IP.String(); !strings.HasPrefix(addr, "["+got+"]") && !strings.HasPrefix(addr, got+":") {
			t.Errorf("Listen(%q) bound %s", addr, got)
		}
		_ = l.Close()
		if *asked != before {
			t.Errorf("Listen(%q) looked a name up, and an IP has none to look up", addr)
		}
	}
}

// LoopbackOnly on a socket's path or a pipe's name changes nothing: those are local by construction.
//
// What it costs when this fails: the option refuses, or changes, a listener that never was on the network.
func TestLoopbackOnlyChangesNothingForASocketPathOrAPipeName(t *testing.T) {
	t.Parallel()
	l, err := Listen(soon(t), local(t), LoopbackOnly())
	if err != nil {
		t.Fatal(err)
	}
	defer l.Close()
	if !l.Local() {
		t.Error("the listener is not a local one")
	}
	go func() {
		if c, err := l.Accept(); err == nil {
			_ = c.Close()
		}
	}()
	c, err := dialLocal(soon(t), l.Name())
	if err != nil {
		t.Fatalf("a client cannot reach the local listener: %v", err)
	}
	_ = c.Close()
}

// A TCP address given SocketMode, as today, binds with no error: the socket options stay ignored there.
//
// What it costs when this fails: a program that passes a socket option with a TCP address, as the library
// allows, is refused by an upgrade.
func TestASocketOptionWithATCPAddressIsStillIgnored(t *testing.T) {
	t.Parallel()
	l, err := Listen(soon(t), "127.0.0.1:0", SocketMode(0o660), SocketGroup("nobody"), ReplaceEvenIfBusy())
	if err != nil {
		t.Fatalf("Listen with socket options and a TCP address: %v", err)
	}
	_ = l.Close()
}

// Serve's ReadTimeout closes a connection that sends its headers at once and its body slowly, past the
// timeout; MaxHeaderBytes answers 431 to a request with a header over it; each below zero is refused by
// name, before serving, with the listener left open.
//
// What it costs when this fails: a program's server waits on a slow body without end, or reads a header of
// any size.
func TestServeReadTimeoutAndMaxHeaderBytesAreTheCallers(t *testing.T) {
	t.Parallel()
	t.Run("ReadTimeout", func(t *testing.T) {
		t.Parallel()
		l := tcp(t)
		done := serving(t.Context(), l, http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			_, _ = io.Copy(io.Discard, r.Body)
		}), spanned(Options{ReadTimeout: 200 * time.Millisecond}))
		c, err := dial(t, "tcp", l.Addr().String())
		if err != nil {
			t.Fatal(err)
		}
		defer c.Close()
		if _, err := io.WriteString(c, "POST / HTTP/1.1\r\nHost: x\r\nContent-Length: 100\r\n\r\n"); err != nil {
			t.Fatal(err)
		}
		stop := time.After(10 * time.Second)
		for sent := 0; sent < 100; sent++ {
			select {
			case <-stop:
				t.Fatal("the body was still taken after ten seconds")
			case <-time.After(100 * time.Millisecond):
			}
			if _, err := io.WriteString(c, "x"); err != nil {
				break
			}
			if sent > 40 {
				t.Fatal("the server took a body sent one byte in 100 ms past ReadTimeout's 200 ms")
			}
		}
		if d := closedAfter(t, c); d > 5*time.Second {
			t.Errorf("the connection stayed %v after its body was cut off", d)
		}
		t.Cleanup(func() { <-done })
	})
	t.Run("MaxHeaderBytes", func(t *testing.T) {
		t.Parallel()
		l := tcp(t)
		done := serving(t.Context(), l, http.NotFoundHandler(), spanned(Options{MaxHeaderBytes: 16 << 10}))
		c, err := dial(t, "tcp", l.Addr().String())
		if err != nil {
			t.Fatal(err)
		}
		defer c.Close()
		req := fmt.Sprintf("GET / HTTP/1.1\r\nHost: x\r\nX-Big: %s\r\n\r\n", strings.Repeat("a", 32<<10))
		go func() { _, _ = io.WriteString(c, req) }()
		_ = c.SetReadDeadline(time.Now().Add(10 * time.Second))
		b := make([]byte, 64)
		n, _ := c.Read(b)
		if !strings.Contains(string(b[:n]), " 431 ") {
			t.Errorf("a 32 KiB header was answered %q, and want 431", b[:n])
		}
		t.Cleanup(func() { <-done })
	})
	t.Run("refused below zero", func(t *testing.T) {
		t.Parallel()
		for name, o := range map[string]Options{
			"Options.ReadTimeout":    spanned(Options{ReadTimeout: -1}),
			"Options.MaxHeaderBytes": spanned(Options{MaxHeaderBytes: -1}),
		} {
			l := tcp(t)
			ctx, cancel := context.WithTimeout(context.Background(), 2*time.Second)
			err := Serve(ctx, []*Listener{l}, Same(http.NotFoundHandler()), o)
			cancel()
			if err == nil || !strings.Contains(err.Error(), name+" is ") {
				t.Errorf("Serve with %s below zero: %v, and want it refused by that name", name, err)
			}
			if err := l.Close(); err != nil {
				t.Errorf("the listener after the refusal of %s: %v, and want it left open", name, err)
			}
		}
	})
}

// Options{} still names exactly the three required spans, and a zero ReadTimeout or MaxHeaderBytes is not
// refused: zero keeps what Serve did before.
//
// What it costs when this fails: a program that sets neither new field is refused, or served differently.
func TestServeLeavesTheTwoNewFieldsAtZeroAsTheyWere(t *testing.T) {
	t.Parallel()
	err := Options{}.spans()
	if err == nil {
		t.Fatal("Options{} was not refused")
	}
	for _, name := range []string{"Options.ReadTimeout", "Options.MaxHeaderBytes"} {
		if strings.Contains(err.Error(), name) {
			t.Errorf("Options{} names %s, which at zero keeps net/http's behaviour: %v", name, err)
		}
	}
	if err := spanned(Options{}).spans(); err != nil {
		t.Errorf("the three required spans alone are refused: %v", err)
	}
}
