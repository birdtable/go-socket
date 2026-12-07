package dial

import (
	"context"
	"errors"
	"fmt"
	"net"
	"strings"
	"syscall"

	"github.com/birdtable/go-socket/peer"
)

// pipePrefix starts every name of a named pipe on this machine.
const pipePrefix = `\\.\pipe\`

// check refuses addr, before any dial, when it is not \\.\pipe\ and then a name with no
// separator in it that does not end in a dot or a space: Win32 drops a dot or a space from the
// end of a path's last part, so \\.\pipe\svc. would open \\.\pipe\svc.
func check(addr string) error {
	if len(addr) <= len(pipePrefix) || !strings.EqualFold(addr[:len(pipePrefix)], pipePrefix) {
		return fmt.Errorf(`the name does not start \\.\pipe\ and then a name: %w`, ErrAddress)
	}
	rest := addr[len(pipePrefix):]
	if strings.ContainsAny(rest, `\/`) || strings.HasSuffix(rest, ".") || strings.HasSuffix(rest, " ") {
		return fmt.Errorf("the pipe's name holds a \\ or a /, or ends in a dot or a space: %w", ErrAddress)
	}
	return nil
}

// local is Local on Windows: the named pipe addr, through peer.DialPipe, or why not. DialPipe
// waits for a pipe whose every instance is busy (ERROR_PIPE_BUSY) until ctx ends, and then the
// error is ctx's.
func local(ctx context.Context, addr string) (net.Conn, error) {
	if err := check(addr); err != nil {
		return nil, err
	}
	c, err := peer.DialPipe(ctx, addr)
	if err != nil {
		return nil, refused(err)
	}
	return c, nil
}

// refused says which failure err, the dial of a named pipe, is, and wraps it: no pipe of the name
// (ERROR_FILE_NOT_FOUND) is ErrNotRunning. ERROR_ACCESS_DENIED, another account's pipe, is
// returned as it is, and syscall.Errno's own Is makes it fs.ErrPermission.
func refused(err error) error {
	if errors.Is(err, syscall.ERROR_FILE_NOT_FOUND) {
		return fmt.Errorf("%w: %w", ErrNotRunning, err)
	}
	return err
}
