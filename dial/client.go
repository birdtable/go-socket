package dial

import (
	"context"
	"errors"
	"fmt"
	"net"
	"net/http"
	"time"
)

// clientDial bounds each dial of Client's, as net/http's DefaultTransport bounds its own:
// net/http dials with a context the request's end does not reach.
const clientDial = 30 * time.Second

// Client is an HTTP client whose every connection is Local's to addr, a Unix socket's path or a
// Windows named pipe's name: a request goes to the server listening there whatever its URL's
// host says, so a program writes one fixed base URL, such as http://local/, for each. No proxy is
// used, whatever the environment names.
//
// An addr Local would refuse before any dial, ErrAddress or ErrPathTooLong, is refused here, by
// name, and no client is made; each dial checks it again. A request to a server that is down
// fails with ErrNotRunning, and every other failure of the dial is Local's, each inside the
// *url.Error the client returns, so errors.Is finds it. A request ends with its context; the dial
// behind it ends within 30 s, as a busy pipe's on Windows would otherwise go on.
//
// A dial reaches whoever holds addr (see Local). Each check is called, in order, with each new
// connection before a request is sent on it, and one that fails closes the connection and fails
// the request with its error: a check that calls peer.PeerOf may ask who holds addr.
func Client(addr string, checks ...func(net.Conn) error) (*http.Client, error) {
	return client(addr, clientDial, checks)
}

// client is Client, each dial bounded by bound, which a test may make short.
func client(addr string, bound time.Duration, checks []func(net.Conn) error) (*http.Client, error) {
	if err := check(addr); err != nil {
		return nil, fmt.Errorf("dial.Client(%q): %w", addr, err)
	}
	return &http.Client{Transport: &http.Transport{
		Proxy: nil,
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
