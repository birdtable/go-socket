package peer

import "testing"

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
