package peer_test

import (
	"context"
	"crypto/rand"
	"testing"
	"time"

	"github.com/birdtable/go-socket/listen"
	"github.com/birdtable/go-socket/peer"
)

// listening is a pipe listen.Listen makes for the accounts sids beside the test's own, at a name
// no other test has, closed when the test ends.
func listening(t *testing.T, sids ...string) (*listen.Listener, string) {
	t.Helper()
	ctx, cancel := context.WithTimeout(t.Context(), time.Minute)
	defer cancel()
	name := `\\.\pipe\go-socket-accounts-` + rand.Text()
	l, err := listen.Listen(ctx, name, listen.PipeAccounts(sids...))
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = l.Close() })
	return l, name
}

// A second local account, a real one, that listen.PipeAccounts names connects to the pipe
// listen.Listen made, and PeerOf names it there; asking for a server end of the same name, with no
// more rights than its entry gives, it is refused.
//
// What it costs when this fails: a service the program let in cannot reach it; or an account let in
// to talk to the program can serve the program's name itself, and take the next client's requests.
func TestASecondAccountPipeAccountsNamesConnectsAndMakesNoServerEnd(t *testing.T) {
	t.Parallel()
	sid := peer.SecondAccountSID(t)
	l, name := listening(t, sid)
	if got, want := peer.SecondAccountAt(t, l, name), (peer.Visit{Connected: true, User: sid}); got != want {
		t.Errorf("the second account PipeAccounts names met %+v at listen's pipe, and want %+v", got, want)
	}
}

// A second local account that listen.PipeAccounts does not name, where it names another, is refused
// at the dial with ERROR_ACCESS_DENIED.
//
// What it costs when this fails: naming one account opens the program's pipe to others.
func TestASecondAccountPipeAccountsDoesNotNameIsRefusedAtTheDial(t *testing.T) {
	t.Parallel()
	l, name := listening(t, "S-1-5-21-1-2-3-4242")
	if got := peer.SecondAccountAt(t, l, name); got != (peer.Visit{}) {
		t.Errorf("a second account PipeAccounts does not name met %+v at listen's pipe, and want it refused at the dial", got)
	}
}
