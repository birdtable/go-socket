package listen

import (
	"fmt"
	"testing"
)

// localOptions are the options a pipe's listener is given alongside LoopbackOnly: none, since a pipe has no
// mode or group, only the access list Listen makes it with, which accessOf reads back.
func localOptions() []ListenOption { return nil }

// accepting has l accept and hold each connection until the test ends, as every row that reads a pipe's
// access list back does (holding): readBack dials the pipe, and a pipe with nothing accepting never answers.
func accepting(t *testing.T, l *Listener) {
	t.Helper()
	holding(t, l)
}

// accessOf says who may reach the local listener l: the pipe's owner and its access list.
func accessOf(t *testing.T, l *Listener) string {
	t.Helper()
	_, owner, dacl := readBack(t, l.Name())
	return fmt.Sprintf("owner %s access %s", owner, dacl)
}
