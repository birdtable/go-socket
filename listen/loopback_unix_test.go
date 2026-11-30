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

// accessOf says who may reach the local listener l: the socket's mode and its group.
func accessOf(t *testing.T, l *Listener) string {
	t.Helper()
	fi, err := os.Stat(l.Name())
	if err != nil {
		t.Fatal(err)
	}
	return fmt.Sprintf("mode %v group %d", fi.Mode(), gidOf(t, fi))
}
