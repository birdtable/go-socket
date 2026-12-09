package peer_test

import (
	"context"
	"errors"
	"fmt"
	"io/fs"
	"reflect"
	"strconv"
	"strings"
	"testing"
	"time"

	"github.com/birdtable/go-socket/dial"
	"github.com/birdtable/go-socket/peer"
)

// errorAccessDenied is ERROR_ACCESS_DENIED, winerror.h's code for an open the object's access
// list refuses.
const errorAccessDenied = 5

// A pipe a second local account made, whose access list names that account alone, refuses the
// test's account at the dial: dial.Local's error is fs.ErrPermission, the system's own code in
// it ERROR_ACCESS_DENIED, quoting the name, and never dial.ErrNotRunning, and dial.Until returns
// it at once. The pipe is a real other account's, made by a process running as it, since a pipe
// the test's own account made always lets that account in (ListenPipe's owner entry).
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
	if n, ok := code(err); !errors.Is(err, fs.ErrPermission) || !ok || n != errorAccessDenied || errors.Is(err, dial.ErrNotRunning) || !strings.Contains(fmt.Sprint(err), strconv.Quote(name)) {
		t.Errorf("dial.Local at a second account's pipe: %v (the system's code in it %d, found %t), and want fs.ErrPermission with ERROR_ACCESS_DENIED (%d) in it, quoting the name, never ErrNotRunning", err, n, ok, errorAccessDenied)
	}
	c, err = dial.Until(ctx, name, time.Millisecond)
	if c != nil {
		_ = c.Close()
	}
	if !errors.Is(err, fs.ErrPermission) || errors.Is(err, dial.ErrNotRunning) || ctx.Err() != nil {
		t.Errorf("dial.Until at a second account's pipe: %v (ctx %v), and want fs.ErrPermission at once, never ErrNotRunning", err, ctx.Err())
	}
}

// systemError is the methods the system's own error has on Windows, read without naming the
// package that types it: Is, which makes ERROR_ACCESS_DENIED fs.ErrPermission, and Temporary and
// Timeout. No wrapper on the dial's path has all three.
type systemError interface {
	error
	Is(target error) bool
	Temporary() bool
	Timeout() bool
}

// code is the Windows error code in err's tree: the number the first systemError in it holds, and
// whether one is there and is a number, as the system's error is.
func code(err error) (uint64, bool) {
	var sys systemError
	if !errors.As(err, &sys) {
		return 0, false
	}
	v := reflect.ValueOf(sys)
	if v.Kind() != reflect.Uintptr {
		return 0, false
	}
	return v.Uint(), true
}
