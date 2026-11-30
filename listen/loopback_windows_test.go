package listen

import (
	"fmt"
	"testing"
)

// accessOf says who may reach the local listener l: the pipe's owner and its access list.
func accessOf(t *testing.T, l *Listener) string {
	t.Helper()
	_, owner, dacl := readBack(t, l.Name())
	return fmt.Sprintf("owner %s access %s", owner, dacl)
}
