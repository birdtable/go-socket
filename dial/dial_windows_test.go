package dial

import (
	"context"
	"crypto/rand"
	"errors"
	"io/fs"
	"net"
	"net/http"
	"os"
	"os/user"
	"syscall"
	"testing"
	"time"

	"github.com/birdtable/go-socket/peer"
)

// fresh is a pipe's name no test listens at.
func fresh(t *testing.T) string {
	t.Helper()
	return pipePrefix + "go-socket-dial-" + rand.Text()
}

// serve listens on the pipe name, for this account alone, by its SID: ListenPipe refuses a pipe
// with no SID named.
func serve(t *testing.T, name string) net.Listener {
	t.Helper()
	me, err := user.Current()
	if err != nil {
		t.Fatal(err)
	}
	l, err := peer.ListenPipe(name, me.Uid)
	if err != nil {
		t.Fatal(err)
	}
	return l
}

// unusable is an address no pipe could be at: a name without \\.\pipe\.
func unusable() string { return "app.sock" }

// No pipe of the name is ErrNotRunning, wrapping ERROR_FILE_NOT_FOUND.
//
// What it costs when this fails: a client never learns its service is not running, so it never
// starts it.
func TestNoPipeOfTheNameIsErrNotRunning(t *testing.T) {
	t.Parallel()
	err := refusedAs(t, "no pipe of the name", fresh(t), ErrNotRunning)
	if !errors.Is(err, syscall.ERROR_FILE_NOT_FOUND) {
		t.Errorf("no pipe of the name: %v, and want it to wrap ERROR_FILE_NOT_FOUND", err)
	}
}

// A name that is not \\.\pipe\ and then a plain name is refused with ErrAddress before any dial:
// a socket's path, a relative one, an empty one, the prefix alone, a name with a folder in it, and
// one that ends in a dot or a space.
//
// What it costs when this fails: a client waits for a service that could never listen at its
// address, or dials a pipe other than the one it named.
func TestANameThatIsNotAPipesIsRefusedBeforeTheDial(t *testing.T) {
	t.Parallel()
	for _, addr := range []string{
		`C:\run\app.sock`, "app.sock", "", pipePrefix, pipePrefix + `a\b`, pipePrefix + "a/b",
		pipePrefix + "app.", pipePrefix + "app ", `\\server\pipe\app`,
	} {
		refusedAs(t, "a name that is not a pipe's", addr, ErrAddress)
	}
}

// errorPipeBusy is ERROR_PIPE_BUSY, which syscall does not declare.
const errorPipeBusy syscall.Errno = 231

// refused makes ERROR_FILE_NOT_FOUND ErrNotRunning and returns every other failure as it is:
// ERROR_PIPE_BUSY, never ErrNotRunning, and ERROR_ACCESS_DENIED, which matches fs.ErrPermission.
//
// What it costs when this fails: a busy service or another account's reads as one that is down.
func TestRefusedSortsEachFailureOfAPipe(t *testing.T) {
	t.Parallel()
	for _, c := range []struct {
		errno      syscall.Errno
		notRunning bool
		permission bool
	}{
		{syscall.ERROR_FILE_NOT_FOUND, true, false},
		{errorPipeBusy, false, false},
		{syscall.ERROR_ACCESS_DENIED, false, true},
	} {
		err := refused(&os.PathError{Op: "open", Path: `\\.\pipe\app`, Err: c.errno})
		if errors.Is(err, ErrNotRunning) != c.notRunning || errors.Is(err, fs.ErrPermission) != c.permission || !errors.Is(err, c.errno) {
			t.Errorf("%v: %v, and want ErrNotRunning %v, fs.ErrPermission %v, wrapping it", c.errno, err, c.notRunning, c.permission)
		}
	}
}

// A GET through Client under a short context, at a pipe whose listener never accepts, so that
// every instance of it is busy, returns with its context's end, and the dial behind it ends by
// Client's bound, connecting nothing: net/http dials with a context the request's end does not
// reach. The bound is made short here, through client.
//
// What it costs when this fails: each request that times out at a busy pipe leaves a dial behind
// it that opens the pipe a hundred times a second, and that connects, behind the program's back,
// once the server accepts again.
func TestAGetThroughClientAtABusyPipeLeavesNoDialRunning(t *testing.T) {
	t.Parallel()
	addr := fresh(t)
	l := serve(t, addr)
	defer func() { _ = l.Close() }()
	c, err := client(addr, 200*time.Millisecond, nil)
	if err != nil {
		t.Fatal(err)
	}
	defer c.CloseIdleConnections()
	tr := c.Transport.(*http.Transport)
	dial := tr.DialContext
	dialled := make(chan error, 1)
	tr.DialContext = func(ctx context.Context, network, address string) (net.Conn, error) {
		conn, err := dial(ctx, network, address)
		dialled <- err
		return conn, err
	}
	guard := soon(t)
	ctx, cancel := context.WithTimeout(guard, 50*time.Millisecond)
	defer cancel()
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, "http://local/", nil)
	if err != nil {
		t.Fatal(err)
	}
	res, err := c.Do(req)
	if err == nil {
		_ = res.Body.Close()
	}
	if !errors.Is(err, context.DeadlineExceeded) {
		t.Errorf("a GET under a context of 50 ms at a busy pipe: %v, and want context.DeadlineExceeded", err)
	}
	select {
	case err := <-dialled:
		if !errors.Is(err, context.DeadlineExceeded) {
			t.Errorf("the dial behind the GET ended with %v, and want its bound's context.DeadlineExceeded", err)
		}
	case <-guard.Done():
		t.Errorf("the dial behind the GET still runs when the test's guard ends, long after its bound of 200 ms")
	}
}
