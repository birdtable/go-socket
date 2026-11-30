package listen

import (
	"context"
	"errors"
	"fmt"
	"io"
	"net"
	"net/http"
	"net/netip"
	"os"
	"strings"
	"testing"
	"time"
)

// failing is an option that makes Listen's lookup of a name fail, and counts the lookups.
func failing() (ListenOption, *int) {
	var asked int
	return func(l *listen) {
		f := lookupFunc(func(context.Context, string) ([]netip.Addr, error) {
			asked++
			return nil, errors.New("no such host")
		})
		l.lookup = &f
	}, &asked
}

// portFree fails t unless port can be bound on loopback: what a refused Listen was given was not bound.
func portFree(t *testing.T, what, port string) {
	t.Helper()
	probe, err := (&net.ListenConfig{}).Listen(t.Context(), "tcp", "127.0.0.1:"+port)
	if err != nil {
		t.Errorf("after the refusal of %s the port is taken: %v", what, err)
		return
	}
	_ = probe.Close()
}

// planted is an option that makes Listen's lookup of a name answer addrs, and counts the lookups.
func planted(addrs ...string) (ListenOption, *int) {
	var asked int
	return func(l *listen) {
		f := lookupFunc(func(_ context.Context, _ string) ([]netip.Addr, error) {
			asked++
			var out []netip.Addr
			for _, a := range addrs {
				out = append(out, netip.MustParseAddr(a))
			}
			return out, nil
		})
		l.lookup = &f
	}, &asked
}

// A port nothing listens on now, to name in an address Listen must refuse: after the refusal, binding it
// still works, so Listen bound nothing.
func freePort(t *testing.T) string {
	t.Helper()
	l, err := (&net.ListenConfig{}).Listen(t.Context(), "tcp", "127.0.0.1:0")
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
// nothing: an address on every interface, a private address, no host at all, localhost with a private answer,
// and a name other than localhost, which is refused before a lookup, whatever it would resolve to.
//
// What it costs when this fails: a program that meant to be reachable from this machine alone is reachable
// from the network.
func TestLoopbackOnlyRefusesAnAddressThatIsNotLoopbackAndBindsNothing(t *testing.T) {
	t.Parallel()
	private, _ := planted("192.168.1.10")
	port := freePort(t)
	for _, host := range []string{"0.0.0.0", "192.168.1.10", "", "[::]", "shop.example"} {
		addr := host + ":" + port
		l, err := Listen(soon(t), addr, LoopbackOnly(), private)
		if !errors.Is(err, ErrNotLoopback) || l != nil {
			t.Errorf("Listen(%q, LoopbackOnly()) = %v, %v, and want ErrNotLoopback", addr, l, err)
		}
		probe, perr := (&net.ListenConfig{}).Listen(t.Context(), "tcp", "127.0.0.1:"+port)
		if perr != nil {
			t.Errorf("after the refusal of %q the port is taken: %v", addr, perr)
			continue
		}
		_ = probe.Close()
	}
	// No host at all listens on every interface, whatever a lookup of "" would say.
	loop, _ := planted("127.0.0.1")
	if _, err := Listen(soon(t), ":"+port, LoopbackOnly(), loop); !errors.Is(err, ErrNotLoopback) {
		t.Errorf("an address with no host: %v, and want ErrNotLoopback", err)
	}
	// localhost with any answer that is not loopback is refused, whatever its first answer is.
	mixed, _ := planted("127.0.0.1", "192.168.1.10")
	if _, err := Listen(soon(t), "localhost:"+port, LoopbackOnly(), mixed); !errors.Is(err, ErrNotLoopback) {
		t.Errorf("localhost answering loopback and a private address: %v, and want ErrNotLoopback", err)
	}
	// Any other name is refused with no lookup at all, though every answer it would get is loopback.
	named, asked := planted("127.0.0.1")
	// The long s (U+017F) folds to an s under Unicode's case folding, and is no ASCII: neither it nor the upper
	// case or trailing-dot forms are localhost.
	for _, host := range []string{"app.example", "localhost.example", "127.0.0.1.example", "localho\u017ft", "LOCALHO\u017fT", "localho\u017ft."} {
		if _, err := Listen(soon(t), host+":"+port, LoopbackOnly(), named); !errors.Is(err, ErrNotLoopback) {
			t.Errorf("Listen(%q, LoopbackOnly()) = %v, and want ErrNotLoopback: only localhost is looked up", host, err)
		}
	}
	if *asked != 0 {
		t.Errorf("a name other than localhost was looked up %d times, and want none", *asked)
	}
	// A lookup of localhost that fails, and one that answers nothing, are refused and bind nothing: the address
	// is not bound by its name, which the system would then resolve unchecked.
	down, downAsked := failing()
	if _, err := Listen(soon(t), "localhost:"+port, LoopbackOnly(), down); !errors.Is(err, ErrNotLoopback) || *downAsked != 1 {
		t.Errorf("localhost with a lookup that fails: %v after %d lookups, and want ErrNotLoopback after one", err, *downAsked)
	}
	portFree(t, "a lookup that fails", port)
	none, _ := planted()
	if _, err := Listen(soon(t), "localhost:"+port, LoopbackOnly(), none); !errors.Is(err, ErrNotLoopback) {
		t.Errorf("localhost with a lookup that answers nothing: %v, and want ErrNotLoopback", err)
	}
	portFree(t, "a lookup that answers nothing", port)
	// An IPv4 address written as IPv6 is judged as the IPv4 one is.
	if _, err := Listen(soon(t), "[::ffff:192.168.1.10]:"+port, LoopbackOnly(), loop); !errors.Is(err, ErrNotLoopback) {
		t.Errorf("a private IPv4 address written as IPv6: %v, and want ErrNotLoopback", err)
	}
	portFree(t, "a private IPv4 address written as IPv6", port)
}

// localhost is resolved once, any case and with its trailing dot, and the listener is bound to the IP that was
// checked: the first IPv4 answer, or else the first answer; a loopback IP in the address needs no lookup.
//
// What it costs when this fails: a second lookup can land on another address than the one checked.
func TestLoopbackOnlyResolvesLocalhostOnceAndBindsTheCheckedIP(t *testing.T) {
	t.Parallel()
	bound := func(t *testing.T, addr string, opt ListenOption) string {
		t.Helper()
		l, err := Listen(soon(t), addr, LoopbackOnly(), opt)
		if err != nil {
			t.Fatalf("Listen(%q, LoopbackOnly()): %v", addr, err)
		}
		defer l.Close()
		return l.Addr().(*net.TCPAddr).IP.String()
	}
	// The first IPv4 answer, though a later one is IPv4 too and an IPv6 one comes before both.
	three, asked := planted("::1", "127.0.0.1", "127.0.1.1")
	if got := bound(t, "localhost:0", three); got != "127.0.0.1" {
		t.Errorf("bound %s, and want 127.0.0.1, the first IPv4 answer", got)
	}
	if *asked != 1 {
		t.Errorf("localhost was looked up %d times, and want once", *asked)
	}
	// With no IPv4 answer, the first answer: a bind by the name would put it at the system's own 127.0.0.1.
	six, _ := planted("::1")
	if got := bound(t, "localhost:0", six); got != "::1" {
		t.Errorf("bound %s, and want ::1, the one checked answer", got)
	}
	for _, host := range []string{"LocalHost", "localhost."} {
		if got := bound(t, host+":0", three); got != "127.0.0.1" {
			t.Errorf("%q bound %s, and want 127.0.0.1", host, got)
		}
	}
	// An IPv4 loopback address written as IPv6 binds the IPv4 address, with no lookup.
	before := *asked
	if got := bound(t, "[::ffff:127.0.0.1]:0", three); got != "127.0.0.1" {
		t.Errorf("[::ffff:127.0.0.1] bound %s, and want 127.0.0.1", got)
	}
	if *asked != before {
		t.Errorf("an IPv4 address written as IPv6 was looked up")
	}
	for _, addr := range []string{"127.0.0.1:0", "[::1]:0"} {
		before := *asked
		got := bound(t, addr, three)
		if !strings.HasPrefix(addr, "["+got+"]") && !strings.HasPrefix(addr, got+":") {
			t.Errorf("Listen(%q) bound %s", addr, got)
		}
		if *asked != before {
			t.Errorf("Listen(%q) looked a name up, and an IP has none to look up", addr)
		}
	}
}

// LoopbackOnly on a socket's path or a pipe's name changes nothing: the same local listener, with the same
// mode and group (a socket) or owner and access list (a pipe), which a client reaches, as without it.
//
// What it costs when this fails: the option refuses, or changes who may reach, a listener that never was on
// the network.
func TestLoopbackOnlyChangesNothingForASocketPathOrAPipeName(t *testing.T) {
	t.Parallel()
	plain, err := Listen(soon(t), local(t), localOptions()...)
	if err != nil {
		t.Fatal(err)
	}
	defer plain.Close()
	accepting(t, plain)
	l, err := Listen(soon(t), local(t), append(localOptions(), LoopbackOnly())...)
	if err != nil {
		t.Fatal(err)
	}
	defer l.Close()
	accepting(t, l)
	if !l.Local() {
		t.Error("the listener is not a local one")
	}
	if got, want := accessOf(t, l), accessOf(t, plain); got != want {
		t.Errorf("with LoopbackOnly the listener's access is %q, and without it %q", got, want)
	}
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
		// The row is judged by the server's own outcome: the handler says how its read of the body ended.
		read := make(chan error, 1)
		done := serving(t.Context(), l, http.HandlerFunc(func(_ http.ResponseWriter, r *http.Request) {
			_, err := io.Copy(io.Discard, r.Body)
			read <- err
		}), spanned(Options{ReadTimeout: 200 * time.Millisecond}))
		c, err := dial(t, "tcp", l.Addr().String())
		if err != nil {
			t.Fatal(err)
		}
		defer c.Close()
		// The headers and one byte of a body that says it is 100000: the rest never comes.
		if _, err := io.WriteString(c, "POST / HTTP/1.1\r\nHost: x\r\nContent-Length: 100000\r\n\r\nx"); err != nil {
			t.Fatal(err)
		}
		select {
		case err := <-read:
			if !errors.Is(err, os.ErrDeadlineExceeded) {
				t.Errorf("the handler's read of the body ended with %v, and want the read deadline (ReadTimeout) passing", err)
			}
		case <-soon(t).Done():
			t.Fatal("the handler's read of a body that stopped never ended: ReadTimeout did not cut it off")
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
		said := make(chan string, 1)
		go func() {
			b := make([]byte, 64)
			n, _ := c.Read(b)
			said <- string(b[:n])
		}()
		select {
		case got := <-said:
			if !strings.Contains(got, " 431 ") {
				t.Errorf("a 32 KiB header was answered %q, and want 431", got)
			}
		case <-soon(t).Done():
			t.Fatal("a 32 KiB header was never answered")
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
