package dial

import (
	"context"
	"errors"
	"fmt"
	"net"
	"net/http"
	"time"
)

// Client is an HTTP client whose every connection is Local's to addr, a Unix socket's path or a
// Windows named pipe's name: a request goes to the server listening there whatever its URL's
// host says, so a program writes one fixed base URL, such as http://local/, for each. No proxy is
// used, whatever the environment names.
//
// An addr Local would refuse before any dial, ErrAddress or ErrPathTooLong, or a nil check, is
// refused here, by name, and no client is made; each dial checks addr again. A request to a server
// that is down fails with ErrNotRunning, and every other failure of the dial is Local's, each
// inside the *url.Error the client returns, so errors.Is finds it. A request ends with its
// context; the dial behind it ends within 30 s, as net/http dials with a context the request's
// end does not reach, and a busy pipe's dial on Windows would otherwise go on.
//
// A dial reaches whoever holds addr (see Local). Each check is called, in order, with each new
// connection before a request is sent on it, and one that fails closes the connection and fails
// the request with its error. A check that calls peer.PeerOf may ask who holds addr: it names
// that account, and the process it names is sure to be the server's only where the server alone
// has made and used its listening socket (see peer.Peer). A check runs before any reply, so it
// can't wait for one.
func Client(addr string, checks ...func(net.Conn) error) (*http.Client, error) {
	return client(addr, 30*time.Second, checks)
}

// client is Client, each dial bounded by bound, which a test may make short.
func client(addr string, bound time.Duration, checks []func(net.Conn) error) (*http.Client, error) {
	err := check(addr)
	for i := 0; err == nil && i < len(checks); i++ {
		if checks[i] == nil {
			err = fmt.Errorf("check %d of %d is nil", i+1, len(checks))
		}
	}
	if err != nil {
		return nil, fmt.Errorf("dial.Client(%q): %w", addr, err)
	}
	return &http.Client{Transport: &http.Transport{
		DialContext: func(ctx context.Context, _, _ string) (net.Conn, error) {
			ctx, cancel := context.WithTimeout(ctx, bound)
			defer cancel()
			c, err := Local(ctx, addr)
			for i := 0; err == nil && i < len(checks); i++ {
				if err = checks[i](c); err != nil {
					return nil, errors.Join(fmt.Errorf("dial.Client(%q): a check refused the connection: %w", addr, err), c.Close())
				}
			}
			return c, err
		},
	}}, nil
}
