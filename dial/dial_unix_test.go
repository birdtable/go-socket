//go:build unix

package dial

import (
	"context"
	"errors"
	"fmt"
	"io/fs"
	"net"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"sync/atomic"
	"syscall"
	"testing"
	"time"
)

// socketDir is a folder of the test's own under /tmp, short enough for a socket's path on every
// Unix: the temp folder testkit gives is too long for one on macOS.
func socketDir(t *testing.T) string {
	t.Helper()
	dir, err := os.MkdirTemp("/tmp", "dial")
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = os.RemoveAll(dir) })
	return dir
}

// fresh is a socket's path in a folder of the test's own, where nothing is.
func fresh(t *testing.T) string {
	t.Helper()
	return filepath.Join(socketDir(t), "app.sock")
}

// serve listens on the socket at addr.
func serve(t *testing.T, addr string) net.Listener {
	t.Helper()
	var lc net.ListenConfig
	l, err := lc.Listen(t.Context(), "unix", addr)
	if err != nil {
		t.Fatal(err)
	}
	return l
}

// unusable is an address no socket could be at here: a path that is not absolute.
func unusable() string { return "app.sock" }

// stale is a socket left at a path in dir whose listener has closed, so it refuses connections.
func stale(t *testing.T, dir string) string {
	t.Helper()
	p := filepath.Join(dir, "gone.sock")
	l, err := net.ListenUnix("unix", &net.UnixAddr{Name: p, Net: "unix"})
	if err != nil {
		t.Fatal(err)
	}
	l.SetUnlinkOnClose(false)
	if err := l.Close(); err != nil {
		t.Fatal(err)
	}
	return p
}

// No file at the path is ErrNotRunning, wrapping ENOENT.
//
// What it costs when this fails: a client never learns its service is not running, so it never
// starts it.
func TestNoFileAtThePathIsErrNotRunning(t *testing.T) {
	t.Parallel()
	err := refusedAs(t, "no file at the path", fresh(t), ErrNotRunning)
	if !errors.Is(err, syscall.ENOENT) {
		t.Errorf("no file at the path: %v, and want it to wrap ENOENT", err)
	}
}

// A socket whose listener has closed refuses the dial, and is ErrNotRunning wrapping
// ECONNREFUSED; so is a link to one, followed as connect follows it.
//
// What it costs when this fails: a socket left by a program that ended reads as a running
// service, so its client fails where it should start the service.
func TestASocketWhoseListenerClosedIsErrNotRunning(t *testing.T) {
	t.Parallel()
	dir := socketDir(t)
	gone := stale(t, dir)
	err := refusedAs(t, "a socket whose listener closed", gone, ErrNotRunning)
	if !errors.Is(err, syscall.ECONNREFUSED) {
		t.Errorf("a socket whose listener closed: %v, and want it to wrap ECONNREFUSED", err)
	}
	link := filepath.Join(dir, "link.sock")
	if err := os.Symlink(gone, link); err != nil {
		t.Fatal(err)
	}
	refusedAs(t, "a link to a socket whose listener closed", link, ErrNotRunning)
}

// A socket this account may not connect to, as another account's 0600 socket is, is
// fs.ErrPermission wrapping EACCES, never ErrNotRunning, and Until returns it at once. The socket
// is this account's with its mode at 0: connect checks the mode bits, not whose name is on the
// file, so the refusal is the one another account's socket gives.
//
// What it costs when this fails: a client takes another account's running service for one that
// is down, starts its own, and fights it for the path.
func TestASocketThisAccountMayNotConnectToIsErrPermission(t *testing.T) {
	t.Parallel()
	if os.Getuid() == 0 {
		t.Fatal("root may connect to every socket, so this row needs an account that is not root")
	}
	addr := fresh(t)
	accepting(t, addr)
	if err := os.Chmod(addr, 0); err != nil {
		t.Fatal(err)
	}
	err := refusedAs(t, "a socket this account may not connect to", addr, fs.ErrPermission)
	if !errors.Is(err, syscall.EACCES) {
		t.Errorf("a socket this account may not connect to: %v, and want it to wrap EACCES", err)
	}
	dials := 0
	c, err := until(soon(t), addr, time.Millisecond, func(n int, _ error) { dials = n })
	if c != nil {
		_ = c.Close()
	}
	if !errors.Is(err, fs.ErrPermission) || errors.Is(err, ErrNotRunning) || dials != 0 {
		t.Errorf("Until at a socket this account may not connect to: %v after %d refused dials, and want fs.ErrPermission at once", err, dials)
	}
}

// Something at the path that is not a socket, a plain file, a folder or a link to a plain file,
// is ErrNotSocket and never ErrNotRunning: Linux refuses the connect with ECONNREFUSED, as for a
// socket nobody listens on, and Local tells them apart by what the path holds once refused.
//
// What it costs when this fails: a client takes a stray file for a service that is down, starts
// the service, which cannot bind there, and waits for it for nothing.
func TestSomethingAtThePathThatIsNotASocketIsErrNotSocket(t *testing.T) {
	t.Parallel()
	dir := socketDir(t)
	file := filepath.Join(dir, "plain")
	if err := os.WriteFile(file, []byte("not a socket"), 0o600); err != nil {
		t.Fatal(err)
	}
	folder := filepath.Join(dir, "folder")
	if err := os.Mkdir(folder, 0o700); err != nil {
		t.Fatal(err)
	}
	link := filepath.Join(dir, "link")
	if err := os.Symlink(file, link); err != nil {
		t.Fatal(err)
	}
	for _, p := range []string{file, folder, link} {
		err := refusedAs(t, "something that is not a socket", p, ErrNotSocket)
		t.Logf("%s: %v", filepath.Base(p), err)
	}
}

// An address no socket could be at is refused before any dial: a path that is not absolute, an
// empty one, or a pipe's name, with ErrAddress; a path one byte longer than a socket's address
// holds here with ErrPathTooLong, by Local and by Client; and a path of exactly that length is
// dialled.
//
// What it costs when this fails: a client waits for a service that could never listen at its
// address, or takes a path cut short by the kernel for the one it meant.
func TestAnAddressNoSocketCouldBeAtIsRefusedBeforeTheDial(t *testing.T) {
	t.Parallel()
	for _, addr := range []string{"app.sock", "./app.sock", "", `\\.\pipe\app`} {
		refusedAs(t, "an address that is not an absolute path", addr, ErrAddress)
	}
	dir := socketDir(t) + "/"
	longest := dir + strings.Repeat("s", sunPath-len(dir))
	refusedAs(t, "a path as long as a socket's address holds", longest, ErrNotRunning)
	over := longest + "s"
	refusedAs(t, "a path a byte longer than a socket's address holds", over, ErrPathTooLong)
	client, err := Client(over)
	if client != nil || !errors.Is(err, ErrPathTooLong) || !strings.Contains(fmt.Sprint(err), "dial.Client("+strconv.Quote(over)) {
		t.Errorf("Client at a path a byte too long: %v, %v, and want no client and ErrPathTooLong, naming Client and the path", client, err)
	}
}

// refused sorts each failure of a dial by its errno alone, and looks at the path only after
// ECONNREFUSED: EAGAIN, EPERM and EACCES are returned as they are, EPERM and EACCES matching
// fs.ErrPermission; a path that is gone since the refusal is ErrNotRunning; a path that cannot be
// read since is neither ErrNotRunning nor ErrNotSocket.
//
// What it costs when this fails: a busy or forbidden service reads as one that is down, or the
// path is looked at before a dial that would have said what it is.
func TestRefusedSortsEachFailureAfterTheDial(t *testing.T) {
	t.Parallel()
	const addr = "/run/app.sock"
	op := func(errno syscall.Errno) error {
		return &net.OpError{Op: "dial", Net: "unix", Err: os.NewSyscallError("connect", errno)}
	}
	noStat := func(string) (fs.FileInfo, error) {
		t.Error("refused looked at the path for a failure that was not ECONNREFUSED")
		return nil, fs.ErrInvalid
	}
	for _, c := range []struct {
		errno         syscall.Errno
		notRunning    bool
		permission    bool
		notSocketKind bool
	}{
		{syscall.EAGAIN, false, false, false},
		{syscall.EPERM, false, true, false},
		{syscall.EACCES, false, true, false},
		{syscall.ENOENT, true, false, false},
		{syscall.ENOTSOCK, false, false, true},
	} {
		err := refused(addr, op(c.errno), noStat)
		if errors.Is(err, ErrNotRunning) != c.notRunning || errors.Is(err, fs.ErrPermission) != c.permission || errors.Is(err, ErrNotSocket) != c.notSocketKind || !errors.Is(err, c.errno) {
			t.Errorf("%v: %v, and want ErrNotRunning %v, fs.ErrPermission %v, ErrNotSocket %v, wrapping it", c.errno, err, c.notRunning, c.permission, c.notSocketKind)
		}
	}
	gone := func(string) (fs.FileInfo, error) { return nil, fs.ErrNotExist }
	if err := refused(addr, op(syscall.ECONNREFUSED), gone); !errors.Is(err, ErrNotRunning) || !errors.Is(err, syscall.ECONNREFUSED) {
		t.Errorf("refused, and the path gone since: %v, and want ErrNotRunning wrapping ECONNREFUSED", err)
	}
	unread := func(string) (fs.FileInfo, error) { return nil, syscall.EACCES }
	if err := refused(addr, op(syscall.ECONNREFUSED), unread); errors.Is(err, ErrNotRunning) || errors.Is(err, ErrNotSocket) || !errors.Is(err, syscall.ECONNREFUSED) || !errors.Is(err, syscall.EACCES) {
		t.Errorf("refused, and the path unreadable since: %v, and want neither ErrNotRunning nor ErrNotSocket, wrapping both", err)
	}
}

// A path with a NUL in it is refused with ErrAddress before any dial, by Local and by Client,
// though a socket serves at the part before the NUL, the path the kernel would cut it to.
//
// What it costs when this fails: a client reaches a service at a path other than the one it named.
func TestAPathWithANulIsRefusedThoughItsCutPathServes(t *testing.T) {
	t.Parallel()
	addr := fresh(t)
	accepting(t, addr)
	c, err := Local(soon(t), addr)
	if err != nil {
		t.Fatalf("the socket before the NUL: %v, and want it served", err)
	}
	_ = c.Close()
	cut := addr + "\x00x"
	refusedAs(t, "a path with a NUL in it", cut, ErrAddress)
	client, err := Client(cut)
	if client != nil || !errors.Is(err, ErrAddress) {
		t.Errorf("Client at a path with a NUL in it: %v, %v, and want no client and ErrAddress", client, err)
	}
}

// lateCtx is a context whose deadline has passed once past is set, while its Err is still nil, as
// a context's is between its deadline and the moment its timer's goroutine runs.
type lateCtx struct {
	context.Context
	past atomic.Bool
}

// Deadline is long past once past is set, and the context's own before.
func (c *lateCtx) Deadline() (time.Time, bool) {
	if c.past.Load() {
		return time.Unix(1, 0), true
	}
	return c.Context.Deadline()
}

// Err is nil, whatever the deadline says.
func (*lateCtx) Err() error { return nil }

// Until whose dial meets the context's deadline after a dial refused with ErrNotRunning, while the
// context's Err is still nil, ends with both ErrNotRunning and context.DeadlineExceeded: net
// judges a deadline by the clock, before the context's own timer has run.
//
// What it costs when this fails: a client whose wait ends at its deadline reads a service that
// never came up as a call that was wrong.
func TestUntilEndsWithErrNotRunningWhenTheDialMeetsTheDeadlineFirst(t *testing.T) {
	t.Parallel()
	ctx := &lateCtx{Context: soon(t)}
	dials := 0
	c, err := until(ctx, fresh(t), time.Millisecond, func(n int, _ error) {
		dials = n
		ctx.past.Store(true)
	})
	if c != nil {
		_ = c.Close()
	}
	if !errors.Is(err, ErrNotRunning) || !errors.Is(err, context.DeadlineExceeded) || dials != 1 {
		t.Errorf("Until whose dial met the deadline after %d refused dials: %v, and want ErrNotRunning and context.DeadlineExceeded after 1", dials, err)
	}
}
