package peer

import "testing"

// On FreeBSD PeerOf reads the user alone: the process is not known, and its
// number is 0. peer_pid_linux_test.go and peer_pid_darwin_test.go hold the
// others to their own answers, so the test skips on none.
//
// What it costs when this fails: a program on FreeBSD takes a number the
// kernel was never asked for as the process at the other end.
func TestPeerOfGivesNoProcessOnFreeBSD(t *testing.T) {
	t.Parallel()
	if NamesProcess() != false {
		t.Errorf("NamesProcess is %v", NamesProcess())
	}
	if p, err := PeerOf(unixPeer(t)); err != nil || p.PIDKnown || p.PID != 0 || p.User != Unix(me()) {
		t.Errorf("a unix peer: %+v %v, want the user %s and no process", p, err, Unix(me()))
	}
}
