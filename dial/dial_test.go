package dial

import (
	"bytes"
	"context"
	"errors"
	"fmt"
	"io"
	"net"
	"net/http"
	"net/url"
	"os/exec"
	"strconv"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	"github.com/birdtable/go-socket/listen"
)

// soon is a context that ends well after any dial of a test's should, so a hang fails the test
// and is not taken for an answer.
func soon(t *testing.T) context.Context {
	t.Helper()
	ctx, cancel := context.WithTimeout(t.Context(), 30*time.Second)
	t.Cleanup(cancel)
	return ctx
}

// accepting listens at addr with serve, and accepts and closes each connection until the test
// ends, when it closes the listener and waits for its loop to end.
func accepting(t *testing.T, addr string) {
	t.Helper()
	l := serve(t, addr)
	done := make(chan struct{})
	go func() {
		defer close(done)
		for {
			c, err := l.Accept()
			if err != nil {
				return
			}
			_ = c.Close()
		}
	}()
	t.Cleanup(func() {
		_ = l.Close()
		<-done
	})
}

// refusedAs dials addr with Local and fails the test unless the dial is refused with want, never
// with ErrNotRunning unless that is want, and with addr quoted.
func refusedAs(t *testing.T, what, addr string, want error) error {
	t.Helper()
	c, err := Local(soon(t), addr)
	if c != nil {
		_ = c.Close()
	}
	alone := errors.Is(want, ErrNotRunning) || !errors.Is(err, ErrNotRunning)
	if !errors.Is(err, want) || !alone || !strings.Contains(fmt.Sprint(err), strconv.Quote(addr)) {
		t.Errorf("%s: %v, and want %v alone, quoting %q", what, err, want, addr)
	}
	return err
}

// A service that comes up while Until waits is reached at the next dial, after each dial before
// it was refused with ErrNotRunning alone.
//
// What it costs when this fails: a client that starts its service and waits for it gives up on
// the first refusal, or waits on past the moment the service listens.
func TestUntilDialsAgainUntilTheServiceComesUp(t *testing.T) {
	t.Parallel()
	addr := fresh(t)
	dials := 0
	c, err := until(soon(t), addr, time.Millisecond, func(n int, err error) {
		dials = n
		if !errors.Is(err, ErrNotRunning) {
			t.Errorf("dial %d before the service listened: %v, and want ErrNotRunning", n, err)
		}
		if n == 3 {
			accepting(t, addr)
		}
	})
	if err != nil {
		t.Fatalf("Until once the service listened: %v, and want a connection", err)
	}
	_ = c.Close()
	if dials != 3 {
		t.Errorf("Until was refused %d times, and want 3: the dial after the service listened connects", dials)
	}
}

// Until whose ctx ends while nothing serves returns an error that is both the last dial's
// ErrNotRunning and the context's own; a ctx ended before any dial gives that dial's error alone,
// which is not ErrNotRunning.
//
// What it costs when this fails: a client cannot tell a service that never came up from a call
// that was wrong, or a caller's own cancel reads as a service that is not there.
func TestUntilEndsWithErrNotRunningAndTheContextsError(t *testing.T) {
	t.Parallel()
	ctx, cancel := context.WithCancel(soon(t))
	defer cancel()
	dials := 0
	c, err := until(ctx, fresh(t), time.Millisecond, func(n int, _ error) {
		dials = n
		if n == 2 {
			cancel()
		}
	})
	if c != nil {
		_ = c.Close()
	}
	if !errors.Is(err, ErrNotRunning) || !errors.Is(err, context.Canceled) || dials != 2 {
		t.Errorf("Until ended after %d dials: %v, and want ErrNotRunning and context.Canceled after 2", dials, err)
	}

	ended, end := context.WithCancel(soon(t))
	end()
	c, err = Until(ended, fresh(t), time.Millisecond)
	if c != nil {
		_ = c.Close()
	}
	if !errors.Is(err, context.Canceled) || errors.Is(err, ErrNotRunning) {
		t.Errorf("Until with its ctx ended before any dial: %v, and want context.Canceled and not ErrNotRunning", err)
	}
}

// Until returns at once, after one dial, an error that is not ErrNotRunning, and refuses an
// interval not above zero before any dial.
//
// What it costs when this fails: a client waits its whole span on an address no service could
// ever listen at, or spins with no pause between dials.
func TestUntilReturnsAnyOtherFailureAtOnce(t *testing.T) {
	t.Parallel()
	dials := 0
	c, err := until(soon(t), unusable(), time.Millisecond, func(n int, _ error) { dials = n })
	if c != nil {
		_ = c.Close()
	}
	if !errors.Is(err, ErrAddress) || errors.Is(err, ErrNotRunning) || dials != 0 {
		t.Errorf("Until at %q: %v after %d refused dials, and want ErrAddress at once", unusable(), err, dials)
	}
	for _, every := range []time.Duration{0, -time.Second} {
		c, err := Until(soon(t), fresh(t), every)
		if c != nil {
			_ = c.Close()
		}
		if !errors.Is(err, errEvery) || errors.Is(err, ErrNotRunning) {
			t.Errorf("Until every %v: %v, and want the interval refused by name", every, err)
		}
	}
}

// A GET through Client reaches the handler listen.Serve answers with at the address, whatever
// host the URL names.
//
// What it costs when this fails: a program's client of its own service reaches nothing, or
// something other than the server at the address.
func TestAGetThroughClientReachesListenServe(t *testing.T) {
	t.Parallel()
	ctx, stop := context.WithCancel(soon(t))
	addr := fresh(t)
	l, err := listen.Listen(ctx, addr)
	if err != nil {
		t.Fatal(err)
	}
	hello := http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path != "/kiosk" {
			http.NotFound(w, r)
			return
		}
		_, _ = io.WriteString(w, "hello /kiosk")
	})
	o := listen.Options{Grace: time.Second, ReadHeaderTimeout: 10 * time.Second, KeepAlive: time.Minute}
	served := make(chan error, 1)
	go func() { served <- listen.Serve(ctx, []*listen.Listener{l}, listen.Same(hello), o) }()
	defer func() {
		stop()
		if err := <-served; err != nil {
			t.Errorf("Serve: %v", err)
		}
	}()

	client, err := Client(addr)
	if err != nil {
		t.Fatal(err)
	}
	defer client.CloseIdleConnections()
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, "http://elsewhere.invalid/kiosk", nil)
	if err != nil {
		t.Fatal(err)
	}
	res, err := client.Do(req)
	if err != nil {
		t.Fatalf("a GET through Client to %q: %v", addr, err)
	}
	body, err := io.ReadAll(res.Body)
	_ = res.Body.Close()
	if err != nil || string(body) != "hello /kiosk" {
		t.Errorf("the answer through Client: %q, %v, and want %q", body, err, "hello /kiosk")
	}
}

// A GET through Client to a server that is down fails with ErrNotRunning, inside the *url.Error
// the client returns.
//
// What it costs when this fails: a program's client cannot tell its service is down from any
// other failure, so it never starts it.
func TestAGetThroughClientToADownServerIsErrNotRunning(t *testing.T) {
	t.Parallel()
	client, err := Client(fresh(t))
	if err != nil {
		t.Fatal(err)
	}
	defer client.CloseIdleConnections()
	req, err := http.NewRequestWithContext(soon(t), http.MethodGet, "http://local/", nil)
	if err != nil {
		t.Fatal(err)
	}
	res, err := client.Do(req)
	if err == nil {
		_ = res.Body.Close()
	}
	var u *url.Error
	if !errors.As(err, &u) || !errors.Is(err, ErrNotRunning) {
		t.Errorf("a GET through Client with no server: %v, and want a *url.Error wrapping ErrNotRunning", err)
	}
}

// Client refuses, by name and before any client is made, an address Local refuses before a dial.
//
// What it costs when this fails: a program learns its address can never be served only at its
// first request, as a failure it may take for a service that is down.
func TestClientRefusesAnUnusableAddressByName(t *testing.T) {
	t.Parallel()
	client, err := Client(unusable())
	if client != nil || !errors.Is(err, ErrAddress) || !strings.Contains(err.Error(), "dial.Client(") {
		t.Errorf("Client(%q): %v, %v, and want no client and ErrAddress, naming Client", unusable(), client, err)
	}
}

// Client refuses a nil check, by name and before any client is made, and a check after it is
// never reached.
//
// What it costs when this fails: a nil check panics at the first request, on the transport's own
// goroutine, where the program cannot recover it.
func TestClientRefusesANilCheckByName(t *testing.T) {
	t.Parallel()
	addr := fresh(t)
	fine := func(net.Conn) error { return nil }
	client, err := Client(addr, fine, nil, fine)
	if client != nil || err == nil || !strings.Contains(err.Error(), "dial.Client(") || !strings.Contains(err.Error(), "check 2 of 3 is nil") {
		t.Errorf("Client with its second check nil: %v, %v, and want no client and an error naming Client and check 2 of 3", client, err)
	}
}

// A check given to Client is called with each new connection before a request is sent on it, and
// one that fails closes the connection, as the server reads its end, and fails the GET with its
// error, inside the *url.Error. The check refuses only once the server has accepted the
// connection, so the server holds the connection the check closes.
//
// What it costs when this fails: a program cannot refuse a listener at its address that is not its
// service's, as another account's pipe made first, and sends its requests to whoever made it; or
// the connection it refused stays open to that listener.
func TestAGetThroughClientFailsWithItsChecksError(t *testing.T) {
	t.Parallel()
	addr := fresh(t)
	l := serve(t, addr)
	t.Cleanup(func() { _ = l.Close() })
	guard := soon(t)
	accepted := make(chan struct{})
	ended := make(chan error, 1)
	go func() {
		c, err := l.Accept()
		close(accepted)
		if err == nil {
			_, err = c.Read(make([]byte, 1))
			_ = c.Close()
		}
		ended <- err
	}()
	refuse := errors.New("not the service's own listener")
	var checked atomic.Int32
	client, err := Client(addr, func(c net.Conn) error {
		checked.Add(1)
		if c == nil {
			return errors.New("no connection to check")
		}
		select {
		case <-accepted:
		case <-guard.Done():
			return errors.New("the server accepted no connection before the test's guard ended")
		}
		return refuse
	})
	if err != nil {
		t.Fatal(err)
	}
	defer client.CloseIdleConnections()
	req, err := http.NewRequestWithContext(guard, http.MethodGet, "http://local/", nil)
	if err != nil {
		t.Fatal(err)
	}
	res, err := client.Do(req)
	if err == nil {
		_ = res.Body.Close()
	}
	var u *url.Error
	if !errors.As(err, &u) || !errors.Is(err, refuse) || checked.Load() != 1 {
		t.Errorf("a GET through Client whose check refuses, checked %d times: %v, and want a *url.Error wrapping the check's error, checked once", checked.Load(), err)
	}
	select {
	case err := <-ended:
		if !errors.Is(err, io.EOF) {
			t.Errorf("the server's read of the connection the check refused: %v, and want io.EOF, its end", err)
		}
	case <-guard.Done():
		t.Errorf("the connection the check refused is still open when the test's guard ends")
	}
}

// heldApart is every package dial must not link, as a prefix of its path: listen, and each of
// listen's external libraries in layers.yaml that peer's row does not also name. go-winio is
// peer's own too, reached through peer.DialPipe on Windows, as layers.yaml's dial row says, so it
// is not here. runtime/cgo is cgo's.
func heldApart() []string {
	return []string{
		"github.com/birdtable/go-socket/listen",
		"github.com/bored-engineer/go-launchd",
		"github.com/coreos/go-systemd",
		"github.com/docker/go-connections",
		"github.com/gofrs/flock",
		"runtime/cgo",
	}
}

// dial's own build, with cgo off, on Linux, macOS and Windows, links nothing of listen, none of
// listen's libraries peer does not share, and no package with cgo: go list -deps names each
// package the build links, and how many cgo files it has. A test may import listen; its imports
// are not in the build.
//
// What it costs when this fails: a client that only dials links the listening side, its
// activation and lock libraries, or cgo, and starts slower and larger than it should.
func TestDialLinksNothingOfListenNorCgo(t *testing.T) {
	t.Parallel()
	for _, goos := range []string{"linux", "darwin", "windows"} {
		t.Run(goos, func(t *testing.T) {
			t.Parallel()
			cmd := exec.CommandContext(t.Context(), "go", "list", "-deps", "-f", "{{.ImportPath}} {{len .CgoFiles}}", ".")
			cmd.Env = append(cmd.Environ(), "GOOS="+goos, "GOARCH=amd64", "CGO_ENABLED=0", "GOTOOLCHAIN=local", "GOPROXY=off", "GOFLAGS=-mod=readonly")
			var stderr bytes.Buffer
			cmd.Stderr = &stderr
			out, err := cmd.Output()
			if err != nil {
				t.Fatalf("go list -deps for %s: %v: %s", goos, err, stderr.Bytes())
			}
			seen := 0
			for line := range strings.Lines(string(out)) {
				pkg, cgo, _ := strings.Cut(strings.TrimSpace(line), " ")
				seen++
				if cgo != "0" {
					t.Errorf("dial on %s links %s, which has %s cgo files", goos, pkg, cgo)
				}
				for _, p := range heldApart() {
					if pkg == p || strings.HasPrefix(pkg, p+"/") {
						t.Errorf("dial on %s links %s, which it is held apart from", goos, pkg)
					}
				}
			}
			if seen == 0 || !strings.Contains(string(out), "github.com/birdtable/go-socket/dial 0\n") {
				t.Errorf("go list -deps for %s names no dial package, so nothing was checked:\n%s", goos, out)
			}
		})
	}
}
