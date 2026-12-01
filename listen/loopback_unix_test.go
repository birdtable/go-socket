//go:build unix

package listen

import (
	"fmt"
	"os"
	"testing"
)

// localOptions are the options a socket's listener is given alongside LoopbackOnly, so the two listeners
// compared are made alike: the mode, which a pipe has no option for.
func localOptions() []ListenOption { return []ListenOption{SocketMode(0o600)} }

// accepting has l accept, and close what it accepts, until the test ends.
func accepting(t *testing.T, l *Listener) {
	t.Helper()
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

// endShell does nothing: no test here starts the Windows PowerShell the pipe tests share.
func endShell() {}

// accessOf says who may reach the local listener l: the socket's mode and its group.
func accessOf(t *testing.T, l *Listener) string {
	t.Helper()
	fi, err := os.Stat(l.Name())
	if err != nil {
		t.Fatal(err)
	}
	return fmt.Sprintf("mode %v group %d", fi.Mode(), gidOf(t, fi))
}
