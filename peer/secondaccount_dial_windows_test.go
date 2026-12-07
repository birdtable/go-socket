package peer_test

import (
	"context"
	"errors"
	"fmt"
	"io/fs"
	"strconv"
	"strings"
	"syscall"
	"testing"
	"time"

	"github.com/birdtable/go-socket/dial"
	"github.com/birdtable/go-socket/peer"
)

// A pipe a second local account made, whose access list names that account alone, refuses the
// test's account at the dial: dial.Local's error is fs.ErrPermission wrapping ERROR_ACCESS_DENIED,
// quoting the name, and never dial.ErrNotRunning, and dial.Until returns it at once. The pipe is
// a real other account's, made by a process running as it, since a pipe the test's own account
// made always lets that account in (ListenPipe's owner entry).
//
// What it costs when this fails: a client takes another account's running service for one that
// is down, starts its own, and fights it for the name.
func TestASecondAccountsPipeIsErrPermissionThroughDialNeverErrNotRunning(t *testing.T) {
	t.Parallel()
	name := peer.SecondAccountsPipe(t)
	ctx, cancel := context.WithTimeout(t.Context(), time.Minute)
	defer cancel()
	c, err := dial.Local(ctx, name)
	if c != nil {
		_ = c.Close()
	}
	if !errors.Is(err, fs.ErrPermission) || !errors.Is(err, syscall.ERROR_ACCESS_DENIED) || errors.Is(err, dial.ErrNotRunning) || !strings.Contains(fmt.Sprint(err), strconv.Quote(name)) {
		t.Errorf("dial.Local at a second account's pipe: %v, and want fs.ErrPermission wrapping ERROR_ACCESS_DENIED, quoting the name, never ErrNotRunning", err)
	}
	c, err = dial.Until(ctx, name, time.Millisecond)
	if c != nil {
		_ = c.Close()
	}
	if !errors.Is(err, fs.ErrPermission) || errors.Is(err, dial.ErrNotRunning) || ctx.Err() != nil {
		t.Errorf("dial.Until at a second account's pipe: %v (ctx %v), and want fs.ErrPermission at once, never ErrNotRunning", err, ctx.Err())
	}
}
