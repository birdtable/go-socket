package dial

import (
	"context"
	"fmt"
	"net"
	"net/http"
)

// Client is an HTTP client whose every connection is Local's to addr, a Unix socket's path or a
// Windows named pipe's name: a request goes to the server listening there whatever its URL's
// host says, so a program writes one fixed base URL, such as http://local/, for each. No proxy is
// used, whatever the environment names.
//
// An addr Local would refuse before any dial, ErrAddress or ErrPathTooLong, is refused here, by
// name, and no client is made; each dial checks it again. A request to a server that is down
// fails with ErrNotRunning, and every other failure of the dial is Local's, each inside the
// *url.Error the client returns, so errors.Is finds it. The request's context bounds the dial.
func Client(addr string) (*http.Client, error) {
	if err := check(addr); err != nil {
		return nil, fmt.Errorf("dial.Client(%q): %w", addr, err)
	}
	return &http.Client{Transport: &http.Transport{
		Proxy: nil,
		DialContext: func(ctx context.Context, _, _ string) (net.Conn, error) {
			return Local(ctx, addr)
		},
	}}, nil
}
