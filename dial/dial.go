// Package dial dials a listener on this machine, a Unix socket's path or a Windows named pipe's
// name as listen.Local gives it, and says when nothing is serving there (ErrNotRunning), apart
// from every other failure: another account's socket or pipe (fs.ErrPermission), something at the
// path that is not a socket (ErrNotSocket), a busy service (but on macOS, see ErrNotRunning), an
// address this system does not take (ErrAddress), and the context's own end. A client that starts
// its service when it is not running, and waits for it, dials with Until.
//
// It classifies a failure after the dial, never by looking at the path first: it dials, and only
// when the dial is refused does it look at what the path holds. It imports nothing of listen, and
// needs no cgo, so a client that links it stays small and starts at once.
package dial

import (
	"context"
	"errors"
	"fmt"
	"net"
	"time"
)

// ErrNotRunning is a dial that found nothing serving at the address: on Unix no file at the path
// (ENOENT), or a socket there that refuses the connection (ECONNREFUSED), as a socket left by a
// program that has ended does; on Windows no pipe of that name (ERROR_FILE_NOT_FOUND). It never
// stands for another account's socket or pipe, which is fs.ErrPermission, nor for a busy service
// on Linux or Windows; on macOS a full queue refuses with ECONNREFUSED, so it is ErrNotRunning.
var ErrNotRunning = errors.New("nothing is serving at the address: start it, and dial again")

// ErrNotSocket is a dial refused at a path that holds something other than a socket, a plain file
// or a folder, the link at the path followed as connect follows it. It is not ErrNotRunning: what
// is at the path is no service's, and starting one would not bind there.
var ErrNotSocket = errors.New("what is at the path is not a socket")

// ErrAddress is an address Local does not dial on this system: on Unix one that is not an
// absolute path, one with a NUL in it, or a pipe's name, which is Windows' alone; on Windows one
// that is not \\.\pipe\ and then a name with no \ or / in it that does not end in a dot or a space.
var ErrAddress = errors.New(`not an address Local dials: an absolute socket path on Unix, and \\.\pipe\ and a plain name on Windows`)

// ErrPathTooLong is a socket's path longer than a Unix socket's address holds on this system, 107
// bytes on Linux and 103 on macOS and the BSDs: the path listen.Listen refuses for its length,
// refused here before any dial. It is not ErrNotRunning: no service can bind there.
var ErrPathTooLong = errors.New("the path is longer than a Unix socket's address holds here")

// errEvery is Until given an interval that is not above zero.
var errEvery = errors.New("the interval between dials must be above zero")

// Local dials the listener at addr on this machine: on Unix the socket at the absolute path addr,
// following a link at the path as connect does; on Windows the named pipe addr, through
// peer.DialPipe, at the identification level, so the listener may read who dialled and cannot act
// as them.
//
// Its error says which failure it is, and wraps what the system said and quotes addr:
//
//   - ErrNotRunning: nothing serves at addr (see its doc);
//   - fs.ErrPermission: this account may not connect to the socket or open the pipe (EACCES or
//     EPERM, ERROR_ACCESS_DENIED), as for another account's 0600 socket;
//   - ErrNotSocket: a refused dial at a path that holds no socket;
//   - ErrAddress and ErrPathTooLong: an address no service could listen at, refused before the
//     dial;
//   - the context's error, and any other the system gives, as it is: a busy service's, EAGAIN
//     at a full queue on Linux (on macOS ECONNREFUSED, so ErrNotRunning), and on Windows a busy
//     pipe is waited for until ctx ends.
//
// A dial reaches whoever holds addr: on Windows any account may make a pipe of a name first, and
// peer.PeerOf on the connection names who holds it.
func Local(ctx context.Context, addr string) (net.Conn, error) {
	if err := check(addr); err != nil {
		return nil, fmt.Errorf("dial.Local(%q): %w", addr, err)
	}
	c, err := local(ctx, addr)
	if err != nil {
		return nil, fmt.Errorf("dial.Local(%q): %w", addr, err)
	}
	return c, nil
}

// Until dials addr with Local until it connects, every interval every, and returns the
// connection: the client's wait for a service it has just started. It dials again only after
// ErrNotRunning, and returns any other error at once. When ctx ends first, its error wraps both
// the last dial's ErrNotRunning and the context's end (context.DeadlineExceeded or
// context.Canceled), as the wait or the dial met it, so errors.Is tells a service that never came
// up from a call that was wrong, though a Windows pipe that came up busy reads so too; when ctx
// has ended before any dial was refused, it is that dial's error alone. An interval every not
// above zero is refused before any dial. It reaches whoever holds addr, as Local does.
func Until(ctx context.Context, addr string, every time.Duration) (net.Conn, error) {
	return until(ctx, addr, every, nil)
}

// until is Until, with after, a test's alone, called with each dial's number, from 1, and its
// error, after each dial that failed with ErrNotRunning and before the wait.
func until(ctx context.Context, addr string, every time.Duration, after func(n int, err error)) (net.Conn, error) {
	if every <= 0 {
		return nil, fmt.Errorf("dial.Until(%q, %v): %w", addr, every, errEvery)
	}
	var last error
	for n := 1; ; n++ {
		c, err := Local(ctx, addr)
		switch {
		case err == nil:
			return c, nil
		case errors.Is(err, ErrNotRunning):
		case last != nil && (errors.Is(err, context.DeadlineExceeded) || errors.Is(err, context.Canceled)):
			return nil, ended(addr, last, err)
		default:
			return nil, err
		}
		last = err
		if after != nil {
			after(n, err)
		}
		wait := time.NewTimer(every)
		select {
		case <-ctx.Done():
			wait.Stop()
			return nil, ended(addr, last, ctx.Err())
		case <-wait.C:
		}
	}
}

// ended is Until's error when ctx ended after the dial last refused with ErrNotRunning.
func ended(addr string, last, done error) error {
	return fmt.Errorf("dial.Until(%q): the context ended while nothing served there: %w: %w", addr, done, last)
}
