//go:build unix

package listen

import (
	"errors"
	"fmt"
	"io/fs"
	"os"
	"strings"
	"testing"
)

// PipeAccounts, with a SID or none, is refused for a Unix socket with an error that names it and wraps
// errors.ErrUnsupported, and nothing is made: no socket and no lock file.
//
// What it costs when this fails: a program written for Windows names the accounts it lets in, listens on
// Unix with the mode alone, and believes the list guards the socket.
func TestPipeAccountsIsUnsupportedForAUnixSocket(t *testing.T) {
	t.Parallel()
	for _, opt := range []ListenOption{PipeAccounts("S-1-5-21-1-2-3-4242"), PipeAccounts()} {
		path := local(t)
		l, err := Listen(soon(t), path, opt)
		if err == nil {
			_ = l.Close()
		}
		if !errors.Is(err, errors.ErrUnsupported) || !strings.Contains(fmt.Sprint(err), "PipeAccounts") {
			t.Errorf("PipeAccounts for a Unix socket: %v, and want an error that names it and wraps ErrUnsupported", err)
		}
		for _, p := range []string{path, path + ".lock"} {
			if _, err := os.Lstat(p); !errors.Is(err, fs.ErrNotExist) {
				t.Errorf("after the refusal %s: %v, and want nothing there", p, err)
			}
		}
	}
}
