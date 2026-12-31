package peer

import (
	"context"
	"net"
	"os"
	"os/exec"
	"path/filepath"
	"testing"
	"time"
)

// On macOS PeerOf gives the process at the other end of a unix socket, with
// PIDKnown: another process's number, not the asker's. Once that end is closed
// there is no process, and the user still reads.
//
// What it costs when this fails: a door that checks which program holds a lock
// takes the client's own word for its process, or refuses a caller that has
// hung up as if its user could not be read.
func TestPeerOfGivesTheProcessAtTheOtherEndOnMacOS(t *testing.T) {
	t.Parallel()
	if NamesProcess() != true {
		t.Errorf("NamesProcess is %v", NamesProcess())
	}
	dir, err := os.MkdirTemp("/tmp", "peer")
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = os.RemoveAll(dir) })
	path := filepath.Join(dir, "s.sock")
	var lc net.ListenConfig
	l, err := lc.Listen(context.Background(), "unix", path)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = l.Close() })
	ctx, cancel := context.WithTimeout(context.Background(), time.Minute)
	t.Cleanup(cancel)
	// nc holds the connection open while its input is.
	nc := exec.CommandContext(ctx, "/usr/bin/nc", "-U", path) //nolint:gosec // G204: the system's nc, at a socket this test made
	in, err := nc.StdinPipe()
	if err != nil {
		t.Fatal(err)
	}
	if err := nc.Start(); err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = in.Close(); _ = nc.Process.Kill(); _ = nc.Wait() })
	s, err := l.Accept()
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = s.Close() })
	if p, err := PeerOf(s); err != nil || !p.PIDKnown || p.PID != nc.Process.Pid || p.User != Unix(me()) {
		t.Errorf("a unix peer: %+v %v, want the user %s and the process %d, known", p, err, Unix(me()), nc.Process.Pid)
	}
	if err := nc.Process.Kill(); err != nil {
		t.Fatal(err)
	}
	_ = nc.Wait() // killed, so its error says only that
	if p, err := PeerOf(s); err != nil || p.PIDKnown || p.PID != 0 || p.User != Unix(me()) {
		t.Errorf("a unix peer that has gone: %+v %v, want the user %s and no process", p, err, Unix(me()))
	}
}
