package peer_test

import (
	"crypto/rand"
	"net"
	"testing"

	"github.com/birdtable/go-socket/peer"
)

// A client on another machine is refused with ERROR_ACCESS_DENIED at a pipe listen.Listen made with
// PipeAccounts and at one peer.ListenPipe made, though its account is one the pipe's access list
// lets in: the test's own opens each through this machine's file server, as a client elsewhere
// reaches a pipe here. The same open of a pipe with the same list, made without
// FILE_PIPE_REJECT_REMOTE_CLIENTS, connects (peer.RemoteDial), so the refusal is that flag's, which
// go-winio sets on every server end and neither package asks for.
//
// What it costs when this fails: an account let in to talk to the program on this machine, a domain
// account or a group's members among them, reaches it from every machine it can sign in from.
func TestAClientOnAnotherMachineIsRefusedAtListensPipeAndAtListenPipes(t *testing.T) {
	t.Parallel()
	const named = "S-1-5-21-1-2-3-4242"
	for _, made := range []struct {
		by   string
		pipe func(t *testing.T) (net.Listener, string)
	}{
		{"listen.Listen", func(t *testing.T) (net.Listener, string) {
			t.Helper()
			return listening(t, named)
		}},
		{"peer.ListenPipe", func(t *testing.T) (net.Listener, string) {
			t.Helper()
			name := `\\.\pipe\go-socket-remote-` + rand.Text()
			l, err := peer.ListenPipe(name, named)
			if err != nil {
				t.Fatal(err)
			}
			t.Cleanup(func() { _ = l.Close() })
			return l, name
		}},
	} {
		t.Run(made.by, func(t *testing.T) {
			t.Parallel()
			l, name := made.pipe(t)
			err := peer.RemoteDial(t, l, name)
			if n, ok := code(err); !ok || n != errorAccessDenied {
				t.Errorf("a client on another machine at %s's pipe: %v (the system's code %d, found %t), and want ERROR_ACCESS_DENIED (%d)", made.by, err, n, ok, errorAccessDenied)
			}
		})
	}
}
