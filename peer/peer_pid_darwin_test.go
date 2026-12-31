package peer

import (
	"bufio"
	"context"
	"io"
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

// childAccepts is the argument under which the test below is its own server.
const childAccepts = "accept-on-fd-3"

// On the dialling side macOS names the server only once it has accepted.
// Until then the server's end still has the listening socket's last user, here
// this process, which listened and then handed the listening socket to a child
// that has not touched it. Once a reply shows the child has accepted, the
// child is named, though it neither bound nor connected: the process named is
// the last to use the socket.
//
// What it costs when this fails: a program that compares the number straight
// after its dial refuses the right server, or takes another for it.
func TestPeerOfNamesTheServerOnceItHasAcceptedOnMacOS(t *testing.T) {
	t.Parallel()
	if os.Args[len(os.Args)-1] == childAccepts {
		acceptOnFD3(t)
		return
	}
	dir, err := os.MkdirTemp("/tmp", "peer")
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = os.RemoveAll(dir) })
	path := filepath.Join(dir, "s.sock")
	l, err := net.ListenUnix("unix", &net.UnixAddr{Name: path, Net: "unix"})
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = l.Close() })
	listening, err := l.File()
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = listening.Close() })

	ctx, cancel := context.WithTimeout(context.Background(), time.Minute)
	t.Cleanup(cancel)
	// The child waits for a line before it touches the listening socket.
	child := exec.CommandContext(ctx, os.Args[0], "-test.run=^"+t.Name()+"$", childAccepts) //nolint:gosec // G204, G702: the test binary itself
	child.ExtraFiles = []*os.File{listening}
	in, err := child.StdinPipe()
	if err != nil {
		t.Fatal(err)
	}
	if err := child.Start(); err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() {
		_ = in.Close()
		if err := child.Wait(); err != nil {
			t.Errorf("the child: %v", err)
		}
	})

	var d net.Dialer
	c, err := d.DialContext(ctx, "unix", path)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = c.Close() })
	if p, err := PeerOf(c); err != nil || !p.PIDKnown || p.PID != os.Getpid() {
		t.Errorf("before the server accepts: %+v %v, want this process %d, which listened, and not the child %d", p, err, os.Getpid(), child.Process.Pid)
	}
	if _, err := in.Write([]byte("accept\n")); err != nil {
		t.Fatal(err)
	}
	if err := c.SetReadDeadline(time.Now().Add(time.Minute)); err != nil {
		t.Fatal(err)
	}
	if _, err := io.ReadFull(c, make([]byte, 1)); err != nil {
		t.Fatal(err)
	}
	if p, err := PeerOf(c); err != nil || !p.PIDKnown || p.PID != child.Process.Pid {
		t.Errorf("after the server's reply: %+v %v, want the child %d", p, err, child.Process.Pid)
	}
}

// acceptOnFD3 is the child of the test above: once told on its input, it
// accepts one connection on the listening socket it was handed, replies, and
// holds the connection until its input ends.
func acceptOnFD3(t *testing.T) {
	t.Helper()
	in := bufio.NewReader(os.Stdin)
	if _, err := in.ReadString('\n'); err != nil {
		return // the parent failed before it asked
	}
	l, err := net.FileListener(os.NewFile(3, "listening"))
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = l.Close() })
	c, err := l.Accept()
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = c.Close() })
	if _, err := c.Write([]byte{1}); err != nil {
		t.Fatal(err)
	}
	_, _ = io.Copy(io.Discard, in)
}
