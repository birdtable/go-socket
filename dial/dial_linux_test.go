//go:build linux

package dial

import (
	"errors"
	"net"
	"syscall"
	"testing"
)

// A socket whose queue of connections waiting to be accepted is full is refused on Linux with
// EAGAIN, returned as it is and never ErrNotRunning: the service runs and is busy. The listener's
// backlog is 0 and nothing accepts; the dials stop at the first refusal, or at 64.
//
// What it costs when this fails: a client takes a busy service for one that is down, and starts a
// second.
func TestASocketWhoseQueueIsFullIsNotErrNotRunning(t *testing.T) {
	t.Parallel()
	addr := fresh(t)
	fd, err := syscall.Socket(syscall.AF_UNIX, syscall.SOCK_STREAM, 0)
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = syscall.Close(fd) }()
	if err := syscall.Bind(fd, &syscall.SockaddrUnix{Name: addr}); err != nil {
		t.Fatal(err)
	}
	if err := syscall.Listen(fd, 0); err != nil {
		t.Fatal(err)
	}
	var held []net.Conn
	defer func() {
		for _, c := range held {
			_ = c.Close()
		}
	}()
	for range 64 {
		c, err := Local(soon(t), addr)
		if err == nil {
			held = append(held, c)
			continue
		}
		t.Logf("dial %d at a full queue: %v", len(held)+1, err)
		if !errors.Is(err, syscall.EAGAIN) || errors.Is(err, ErrNotRunning) {
			t.Errorf("a socket whose queue is full: %v, and want EAGAIN, not ErrNotRunning", err)
		}
		return
	}
	t.Errorf("64 dials connected to a socket whose backlog is 0 and that accepts nothing, and want one refused")
}
