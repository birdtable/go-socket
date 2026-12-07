package dial

import (
	"errors"
	"syscall"
	"testing"
)

// fullQueue fails the test unless err, a dial refused at a socket whose queue is full, is
// Linux's answer: EAGAIN, returned as it is, and never ErrNotRunning, since the service runs and
// is busy.
func fullQueue(t *testing.T, err error) {
	t.Helper()
	if !errors.Is(err, syscall.EAGAIN) || errors.Is(err, ErrNotRunning) {
		t.Errorf("a socket whose queue is full, on Linux: %v, and want EAGAIN, not ErrNotRunning", err)
	}
}
