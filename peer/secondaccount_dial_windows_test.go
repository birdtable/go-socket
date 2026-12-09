package peer_test

import (
	"context"
	"errors"
	"fmt"
	"io/fs"
	"reflect"
	"slices"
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
	if !errors.Is(err, fs.ErrPermission) || !slices.Contains(codes(err), errorAccessDenied) || errors.Is(err, dial.ErrNotRunning) || !strings.Contains(fmt.Sprint(err), strconv.Quote(name)) {
		t.Errorf("dial.Local at a second account's pipe: %v (the system's codes in it %v), and want fs.ErrPermission with ERROR_ACCESS_DENIED (%d) in it, quoting the name, never ErrNotRunning", err, codes(err), errorAccessDenied)
	}
	c, err = dial.Until(ctx, name, time.Millisecond)
	if c != nil {
		_ = c.Close()
	}
	if !errors.Is(err, fs.ErrPermission) || errors.Is(err, dial.ErrNotRunning) || ctx.Err() != nil {
		t.Errorf("dial.Until at a second account's pipe: %v (ctx %v), and want fs.ErrPermission at once, never ErrNotRunning", err, ctx.Err())
	}
}

// codes is every Windows error code in err's tree, in the order errors.Is walks it: each error
// that is a bare number, as the system's errors are, read without naming the package that types
// them.
func codes(err error) []uint64 {
	if err == nil {
		return nil
	}
	if v := reflect.ValueOf(err); v.Kind() == reflect.Uintptr {
		return []uint64{v.Uint()}
	}
	switch u := err.(type) {
	case interface{ Unwrap() error }:
		return codes(u.Unwrap())
	case interface{ Unwrap() []error }:
		var cs []uint64
		for _, e := range u.Unwrap() {
			cs = append(cs, codes(e)...)
		}
		return cs
	}
	return nil
}
