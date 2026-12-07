package dial

import (
	"errors"
	"syscall"
	"testing"
)

// fullQueue fails the test unless err, a dial refused at a socket whose queue is full, is
// macOS's answer: ECONNREFUSED, as a closed listener's socket gives, so it reads as
// ErrNotRunning, as dial's docs say.
func fullQueue(t *testing.T, err error) {
	t.Helper()
	if !errors.Is(err, syscall.ECONNREFUSED) || !errors.Is(err, ErrNotRunning) {
		t.Errorf("a socket whose queue is full, on macOS: %v, and want ECONNREFUSED, as ErrNotRunning", err)
	}
}
