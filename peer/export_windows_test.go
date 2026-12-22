package peer

import (
	"net"
	"testing"
)

// SecondAccountsPipe is a pipe the second local account made and listens at, whose access list
// names that account alone, beside SYSTEM: the test binary started as that account (startAs, in
// listenMode, listing its own SID), which dials a pipe of the test's to say its own is up before it
// accepts. It is for peer's external tests (package peer_test), which may import dial
// (layers.yaml) and dial the pipe through it; the starter, and its CreateProcessWithLogonW call,
// stay in secondaccount_windows_test.go. The child is ended when t ends.
func SecondAccountsPipe(t *testing.T) string {
	t.Helper()
	a := secondAccountOf(t)
	rl, ready := listen(t, a.sid)
	got := acceptOne(rl)
	name := pipeName()
	c := startAs(t, a, listenMode, childPipeVar+"="+name, childReadyVar+"="+ready, childSIDVar+"="+a.sid)
	select {
	case code := <-c.ended:
		t.Fatalf("the second account's child ended before its pipe was up: it %s", c.result(code))
	case acc := <-got:
		if acc.err != nil {
			t.Fatal(acc.err)
		}
		t.Cleanup(func() { _ = acc.c.Close() })
	case <-c.late:
		t.Fatal(c.stuck("its dial to say its pipe was up"))
	}
	return name
}

// RemoteDial is what a client on another machine, of an account the pipe's access list lets in,
// meets at the pipe name, which l listens at: nil where it is let in. The test ends red where the
// same open of a pipe that takes such clients is refused (remoteDial). It is for peer's external
// tests, which may import listen (layers.yaml).
func RemoteDial(t *testing.T, l net.Listener, name string) error {
	t.Helper()
	return remoteDial(t, l, name)
}

// Visit is what a second account met at a pipe.
type Visit struct {
	// Connected is whether its dial was let in; where it was not, Windows refused it with
	// ERROR_ACCESS_DENIED.
	Connected bool
	// User is the account PeerOf named on the listener's side.
	User string
	// MadeServerEnd is whether it could make a server end of the pipe once connected.
	MadeServerEnd bool
}

// SecondAccountSID is the second local account's SID.
func SecondAccountSID(t *testing.T) string {
	t.Helper()
	return secondAccountOf(t).sid
}

// SecondAccountAt has the second local account dial the pipe name, which l listens at, with
// DialPipe, and once connected ask for a server end of it (visitMode), and says what it met. Like
// SecondAccountsPipe it is for peer's external tests, which may import listen (layers.yaml).
func SecondAccountAt(t *testing.T, l net.Listener, name string) Visit {
	t.Helper()
	a := secondAccountOf(t)
	got := acceptOne(l)
	c := startAs(t, a, visitMode, childPipeVar+"="+name)
	var v Visit
	select {
	case code := <-c.ended:
		if code != childRefused {
			t.Fatalf("the second account's child ended before the listener accepted it: it %s", c.result(code))
		}
		return v
	case acc := <-got:
		if acc.err != nil {
			t.Fatal(acc.err)
		}
		p, err := PeerOf(acc.c)
		_ = acc.c.Close()
		if err != nil {
			t.Errorf("PeerOf of the second account's dial: %v", err)
		}
		v.Connected, v.User = true, p.User
	case <-c.late:
		t.Fatal(c.stuck("its dial to be refused or accepted"))
	}
	switch code := c.wait(t, "the child to end once its connection was closed"); code {
	case childServed:
	case childMadeEnd:
		v.MadeServerEnd = true
	default:
		t.Errorf("the second account's child %s, and want it served", c.result(code))
	}
	return v
}
