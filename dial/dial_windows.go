package dial

import (
	"context"
	"errors"
	"fmt"
	"net"
	"syscall"

	"github.com/birdtable/go-socket/internal/pipe"
	"github.com/birdtable/go-socket/peer"
)

// check refuses addr, before any dial, when it is not a pipe's name on this machine, as
// pipe.IsName has it.
func check(addr string) error {
	if _, ok := pipe.Cut(addr); !ok {
		return fmt.Errorf(`the name does not start \\.\pipe\ and then a name: %w`, ErrAddress)
	}
	if !pipe.IsName(addr) {
		return fmt.Errorf("the pipe's name holds a \\ or a /, or ends in a dot or a space: %w", ErrAddress)
	}
	return nil
}

// local is Local on Windows: the named pipe addr, through peer.DialPipe, or why not. DialPipe
// waits for a pipe whose every instance is busy (ERROR_PIPE_BUSY) until ctx ends, and then the
// error is ctx's.
func local(ctx context.Context, addr string) (net.Conn, error) {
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
