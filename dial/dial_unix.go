//go:build unix

package dial

import (
	"context"
	"errors"
	"fmt"
	"io/fs"
	"net"
	"os"
	"path/filepath"
	"strings"
	"syscall"
)

// sunPath is the most bytes a Unix socket's path may have on this system: its sun_path, as the
// kernel's sockaddr_un has it, less the NUL that ends it. Linux's is 108, so 107; macOS's and the
// BSDs' are 104, so 103.
const sunPath = len(syscall.RawSockaddrUnix{}.Path) - 1

// check refuses addr, before any dial, when no socket could be at it: a pipe's name, a path with
// a NUL in it, one that is not absolute, or one longer than a Unix socket's address holds here.
func check(addr string) error {
	if strings.HasPrefix(addr, `\`) {
		return fmt.Errorf("a pipe's name is Windows' alone, and here Local takes a socket's path: %w", ErrAddress)
	}
	if strings.IndexByte(addr, 0) >= 0 {
		return fmt.Errorf("the path holds a NUL, where the kernel would cut it short: %w", ErrAddress)
	}
	if !filepath.IsAbs(addr) {
		return fmt.Errorf("the path is not absolute: %w", ErrAddress)
	}
	if n := len(addr); n > sunPath {
		return fmt.Errorf("%d bytes, and a Unix socket's path holds at most %d here: %w", n, sunPath, ErrPathTooLong)
	}
	return nil
}

// local is Local on Unix: the socket at the absolute path addr, or why not.
func local(ctx context.Context, addr string) (net.Conn, error) {
	if err := check(addr); err != nil {
		return nil, err
	}
	var d net.Dialer
	c, err := d.DialContext(ctx, "unix", addr)
	if err != nil {
		return nil, refused(addr, err, os.Stat)
	}
	return c, nil
}

// refused says which failure err, the dial of the socket at addr, is, and wraps it. Only a dial
// refused with ECONNREFUSED looks at the path, through stat, which follows a link at the path as
// connect does: Linux refuses a connect to a plain file or a folder with ECONNREFUSED, as it
// refuses one to a socket nobody listens on. macOS and the BSDs refuse it with ENOTSOCK.
func refused(addr string, err error, stat func(string) (fs.FileInfo, error)) error {
	switch {
	case errors.Is(err, syscall.ENOENT):
		return fmt.Errorf("%w: %w", ErrNotRunning, err)
	case errors.Is(err, syscall.ENOTSOCK):
		return fmt.Errorf("%w: %w", ErrNotSocket, err)
	case !errors.Is(err, syscall.ECONNREFUSED):
		return err
	}
	fi, serr := stat(addr)
	switch {
	case serr == nil && fi.Mode().Type() == fs.ModeSocket:
		return fmt.Errorf("%w: %w", ErrNotRunning, err)
	case serr == nil:
		return fmt.Errorf("%w: it is %v: %w", ErrNotSocket, fi.Mode().Type(), err)
	case errors.Is(serr, fs.ErrNotExist):
		return fmt.Errorf("%w: %w, and since then it is gone: %w", ErrNotRunning, err, serr)
	default:
		return fmt.Errorf("%w, and what is at the path could not be read: %w", err, serr)
	}
}
