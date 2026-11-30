//go:build unix

package listen

import (
	"fmt"
	"os"
	"testing"
)

// accessOf says who may reach the local listener l: the socket's mode and its group.
func accessOf(t *testing.T, l *Listener) string {
	t.Helper()
	fi, err := os.Stat(l.Name())
	if err != nil {
		t.Fatal(err)
	}
	return fmt.Sprintf("mode %v group %d", fi.Mode(), gidOf(t, fi))
}
