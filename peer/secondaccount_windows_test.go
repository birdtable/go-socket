package peer

import (
	"context"
	"errors"
	"fmt"
	"io"
	"net"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"
	"unsafe"

	"github.com/birdtable/go-testkit"
	"golang.org/x/sys/windows"
)

// The tests of a second account start the test binary again, as that account, through
// CreateProcessWithLogonW: the one call that starts a process as another account from its name
// and password with no privilege the caller must hold, as an administrator holds no
// SeAssignPrimaryTokenPrivilege for CreateProcessAsUser. The variables below, in the child's
// environment alone, make that process the child (secondAccountChild), which runs no test.
const (
	// childModeVar is what the child does: dialMode, visitMode or listenMode.
	childModeVar = "GO_SOCKET_PEER_SECOND_ACCOUNT_CHILD"
	// childPipeVar is the pipe the child dials, or makes.
	childPipeVar = "GO_SOCKET_PEER_SECOND_ACCOUNT_PIPE"
	// childReadyVar is the parent's pipe the listening child dials once its own pipe is up.
	childReadyVar = "GO_SOCKET_PEER_SECOND_ACCOUNT_READY"
	// childSIDVar is the SID the listening child lists: the account the parent runs as.
	childSIDVar = "GO_SOCKET_PEER_SECOND_ACCOUNT_SID"
	// childSaidVar is the file the child writes how far it got to, a line a step, and why it
	// failed, which only it and the parent may write.
	childSaidVar = "GO_SOCKET_PEER_SECOND_ACCOUNT_SAID"
)

// childBound is how long a test waits on its child before it fails, naming what it waited for
// and what the child wrote, and ends the child: a bound on a hang, past the child's own minute
// (secondAccountChild), and no claim of how fast a child is.
const childBound = 3 * time.Minute

// childEndBound is how long a test's cleanup waits for the child to end once it has ended it.
const childEndBound = time.Minute

// The child's modes.
const (
	// dialMode dials childPipeVar with DialPipe and reads until the parent closes its end.
	dialMode = "dial"
	// visitMode is dialMode, and once connected asks for a server end of childPipeVar too
	// (serverEnd), before it reads.
	visitMode = "visit"
	// listenMode makes childPipeVar with ListenPipe listing childSIDVar alone, dials
	// childReadyVar to say so, accepts one connection, checks PeerOf names childSIDVar on it,
	// writes one byte to say it took the connection, and reads until the parent closes its end.
	listenMode = "listen"
)

// The child's exit codes. None is 0, so a binary that ran as a test binary and not as the child,
// ending 0 with no test run, is told apart.
const (
	// childServed: the child did what its mode says.
	childServed = 7
	// childRefused: the child's DialPipe was refused at the dial with ERROR_ACCESS_DENIED.
	childRefused = 8
	// childFailed: anything else; the child wrote why to childSaidVar's file.
	childFailed = 9
	// childMute: the child failed, and could not write why.
	childMute = 10
	// childMadeEnd: in visitMode, the child was served and made a server end of the pipe.
	childMadeEnd = 11
)

// createProcessWithLogon is advapi32's CreateProcessWithLogonW, which x/sys/windows v0.50.0 does
// not wrap. It is the third proc .golangci.yml's peer-identity register excepts, and the one in a
// test file alone: no file the package builds starts a process as another account.
var createProcessWithLogon = windows.NewLazySystemDLL("advapi32.dll").NewProc("CreateProcessWithLogonW") //nolint:gochecknoglobals // arch.ports.12: a proc is loaded once, as x/sys keeps its own

// logonStarts holds the one CreateProcessWithLogonW call under way, so the tests' calls go one at
// a time: with the three tests in parallel, Windows' secondary logon service refused one call with
// ERROR_SERVICE_ALREADY_RUNNING ("An instance of the service is already running", run 46611101615
// on windows-latest). A test waits for it within its bound, and a call that never returns keeps it.
var logonStarts = make(chan struct{}, 1) //nolint:gochecknoglobals // the calls of one test process share one service, so one slot

// secondAccountChild is the child a second-account test started, when start, the environment the
// process started in, names a mode in childModeVar: it does what the mode says and ends Main with
// the code that says what it saw, before any test runs or any environment is made. In every other
// process it returns done false at once, and the tests run.
func secondAccountChild(start []string) (code int, done bool, err error) {
	env := map[string]string{}
	for _, kv := range start {
		k, v, _ := strings.Cut(kv, "=")
		env[strings.ToUpper(k)] = v
	}
	mode, ok := env[childModeVar]
	if !ok {
		return 0, false, nil
	}
	said := env[childSaidVar]
	step := func(line string) { _ = note(said, line) }
	step("started as the child, in mode " + mode)
	ctx, cancel := context.WithTimeout(context.Background(), time.Minute)
	defer cancel()
	switch mode {
	case dialMode:
		code, err = childDial(ctx, env[childPipeVar], false, step)
	case visitMode:
		code, err = childDial(ctx, env[childPipeVar], true, step)
	case listenMode:
		code, err = childListen(ctx, env[childPipeVar], env[childReadyVar], env[childSIDVar], step)
	default:
		err = fmt.Errorf("%s is %q, and wants %s, %s or %s", childModeVar, mode, dialMode, visitMode, listenMode)
	}
	if err != nil {
		if werr := note(said, "failed: "+err.Error()); werr != nil {
			return childMute, true, nil
		}
		return childFailed, true, nil
	}
	step(fmt.Sprintf("ending with %d", code))
	return code, true, nil
}

// note adds line to the end of the child's file at path.
func note(path, line string) error {
	f, err := os.OpenFile(path, os.O_WRONLY|os.O_APPEND, 0)
	if err != nil {
		return err
	}
	if _, err := f.WriteString(line + "\n"); err != nil {
		_ = f.Close()
		return err
	}
	return f.Close()
}

// childDial is dialMode: childRefused when DialPipe is refused with ERROR_ACCESS_DENIED, and
// childServed once a pipe it reached is closed at the other end. With tryEnd it is visitMode: once
// connected it asks for a server end of the pipe, and ends with childMadeEnd where it got one and
// childServed where that was refused with STATUS_ACCESS_DENIED. It writes nothing to the pipe, and
// each step to step.
func childDial(ctx context.Context, name string, tryEnd bool, step func(string)) (int, error) {
	step("dialling " + name)
	c, err := DialPipe(ctx, name)
	if errors.Is(err, windows.ERROR_ACCESS_DENIED) {
		step("refused at the dial")
		return childRefused, nil
	}
	if err != nil {
		return 0, fmt.Errorf("DialPipe %s: %w", name, err)
	}
	defer c.Close()
	served := childServed
	if tryEnd {
		step("dialled; asking for a server end of the pipe")
		switch err := serverEnd(name); {
		case err == nil:
			served = childMadeEnd
		case !errors.Is(err, windows.STATUS_ACCESS_DENIED):
			return 0, fmt.Errorf("a server end of %s: %w, want it made or access denied", name, err)
		}
	}
	step("dialled; reading until the other end closes")
	if err := readToEnd(ctx, c); err != nil {
		return 0, err
	}
	return served, nil
}

// readToEnd reads c until the other end closes it, and fails once ctx ends first, when it closes
// c: the child waits on nothing past its own minute.
func readToEnd(ctx context.Context, c net.Conn) error {
	stop := context.AfterFunc(ctx, func() { _ = c.Close() })
	defer stop()
	_, err := io.Copy(io.Discard, c)
	if ctx.Err() != nil {
		return fmt.Errorf("the other end did not close the connection within the child's minute: %w", ctx.Err())
	}
	if err != nil {
		return fmt.Errorf("reading until the other end closes: %w", err)
	}
	return nil
}

// childListen is listenMode, writing each step to step. Its Accept ends with its minute too: a
// client that opens the pipe and closes it before the listener takes it is dropped by go-winio,
// which then waits for another, so a wait with no bound would hang there.
func childListen(ctx context.Context, name, ready, first string, step func(string)) (int, error) {
	step("listening on " + name)
	l, err := ListenPipe(name, first)
	if err != nil {
		return 0, fmt.Errorf("ListenPipe %s: %w", name, err)
	}
	defer l.Close()
	stop := context.AfterFunc(ctx, func() { _ = l.Close() })
	defer stop()
	step("dialling " + ready + " to say the pipe is up")
	r, err := DialPipe(ctx, ready)
	if err != nil {
		return 0, fmt.Errorf("DialPipe %s, to say the pipe is up: %w", ready, err)
	}
	defer r.Close()
	step("accepting")
	c, err := l.Accept()
	if ctx.Err() != nil {
		return 0, fmt.Errorf("no connection was accepted within the child's minute: %w", ctx.Err())
	}
	if err != nil {
		return 0, fmt.Errorf("Accept: %w", err)
	}
	defer c.Close()
	step("accepted; reading PeerOf")
	p, err := PeerOf(c)
	if err != nil {
		return 0, fmt.Errorf("PeerOf of the first account's dial: %w", err)
	}
	if p != (Peer{User: first}) {
		return 0, fmt.Errorf("PeerOf of the first account's dial = %+v, want %s", p, first)
	}
	step("writing the byte that says it took the connection")
	if _, err := c.Write([]byte{1}); err != nil {
		return 0, fmt.Errorf("writing the byte that says it took the connection: %w", err)
	}
	step("reading until the other end closes")
	if err := readToEnd(ctx, c); err != nil {
		return 0, err
	}
	return childServed, nil
}

// secondAccount is the second local account the host set up for the tests.
type secondAccount struct {
	name     string
	password string // handed to Windows alone, never to an output
	sid      string
}

// secondAccountOf is the account testkit.OtherAccountVar names and its password, from
// otherPasswordVar, and fails the test when either is unset: on a machine with no second account
// task test leaves these tests out by name, and CI makes one in each Windows job, so a test that
// runs here and finds none is red, never skipped.
func secondAccountOf(t *testing.T) secondAccount {
	t.Helper()
	name, _ := os.LookupEnv(testkit.OtherAccountVar)
	password, _ := os.LookupEnv(otherPasswordVar)
	if name == "" || password == "" {
		t.Fatalf("%s and %s do not both name a second local account and its password: these tests run as one, "+
			"which each Windows job of CI makes, and task test leaves them out by name on a machine with none", testkit.OtherAccountVar, otherPasswordVar)
	}
	sid, _, _, err := windows.LookupSID("", name)
	if err != nil {
		t.Fatalf("LookupSID %q: %v", name, err)
	}
	a := secondAccount{name: name, password: password, sid: sid.String()}
	if a.sid == self(t) {
		t.Fatalf("%s names %s, the account the tests run as, and wants a second one", testkit.OtherAccountVar, a.sid)
	}
	return a
}

// child is the test binary, started as the second account.
type child struct {
	// ended has the child's exit code once it has ended, once: a test that takes it leaves none
	// for the cleanup, which waits on the process's own end instead.
	ended <-chan uint32
	// said is the file the child writes how far it got to, and why it failed.
	said string
	// late is closed childBound after the start began, at deadline: a test waits on the child
	// no longer.
	late     <-chan struct{}
	deadline time.Time
}

// wait is the child's exit code once it ends, and fails the test, naming what it waited for
// and what the child wrote, if its bound runs out first.
func (c *child) wait(t *testing.T, what string) uint32 {
	t.Helper()
	select {
	case code := <-c.ended:
		return code
	case <-c.late:
		t.Fatal(c.stuck(what))
		return 0
	}
}

// stuck is why a test failed when the child's bound ran out while it waited for what.
func (c *child) stuck(what string) string {
	said, err := os.ReadFile(c.said)
	switch {
	case err != nil:
		return fmt.Sprintf("the second account's child was still running %v after its start began, while the test waited for %s, and what it wrote cannot be read: %v", childBound, what, err)
	case len(said) == 0:
		return fmt.Sprintf("the second account's child was still running %v after its start began, while the test waited for %s, and wrote nothing: it never reached its own code", childBound, what)
	default:
		return fmt.Sprintf("the second account's child was still running %v after its start began, while the test waited for %s; it wrote:\n%s", childBound, what, said)
	}
}

// wrote says what the child wrote to its file at path, or that it wrote nothing, or why that
// cannot be read.
func wrote(path string) string {
	said, err := os.ReadFile(path)
	switch {
	case err != nil:
		return fmt.Sprintf("what it wrote cannot be read: %v", err)
	case len(said) == 0:
		return "it wrote nothing"
	default:
		return fmt.Sprintf("it wrote:\n%s", said)
	}
}

// startAs starts the test binary as a's child in mode, with vars (each NAME=value) in its
// environment beside the mode's. The binary is a copy in a folder of the test's own, whose access
// list lets a read and run it and nothing more, beside the file the child may write why it
// failed. The child is ended, if it is still running, when the test ends. The whole start, the
// wait for logonStarts and the call among it, is within the child's bound, and each step is
// logged, so a start that never ends fails the test naming the step.
func startAs(t *testing.T, a secondAccount, mode string, vars ...string) *child {
	t.Helper()
	bound, cancel := context.WithTimeout(t.Context(), childBound)
	t.Cleanup(cancel)
	deadline, _ := bound.Deadline()
	t.Logf("startAs: starting the child as %s in mode %s", a.name, mode)
	me := self(t)
	dir := t.TempDir()
	t.Logf("startAs: copying the test binary to %s", dir)
	protect(t, dir, fmt.Sprintf("D:P(A;OICI;FA;;;SY)(A;OICI;FA;;;%s)(A;OICI;FRFX;;;%s)", me, a.sid))
	bin := filepath.Join(dir, "peer.test.exe")
	exe, err := os.Executable()
	if err != nil {
		t.Fatal(err)
	}
	if err := copyBinary(exe, bin); err != nil {
		t.Fatal(err)
	}
	said := filepath.Join(dir, "said")
	if err := os.WriteFile(said, nil, 0o600); err != nil {
		t.Fatal(err)
	}
	protect(t, said, fmt.Sprintf("D:P(A;;FA;;;SY)(A;;FA;;;%s)(A;;FRFW;;;%s)", me, a.sid))
	t.Log("startAs: the binary and the child's file are in place")

	env := append([]string{
		"SYSTEMROOT=" + os.Getenv("SYSTEMROOT"),
		"PATH=" + os.Getenv("PATH"),
		"GORACE=" + strings.TrimSpace(os.Getenv("GORACE")+" atexit_sleep_ms=0"),
		childModeVar + "=" + mode,
		childSaidVar + "=" + said,
	}, vars...)
	// The block is each NAME=value ending in a NUL, and a NUL more at its end. UTF16FromString
	// refuses a string that holds a NUL, so each is encoded alone, its own NUL ending it.
	var block []uint16
	for _, kv := range env {
		u, err := windows.UTF16FromString(kv)
		if err != nil {
			name, _, _ := strings.Cut(kv, "=")
			t.Fatalf("the child's environment block: %s holds a NUL", name)
		}
		block = append(block, u...)
	}
	block = append(block, 0)
	user, err := windows.UTF16PtrFromString(a.name)
	if err != nil {
		t.Fatalf("%s holds a NUL", testkit.OtherAccountVar)
	}
	domain, err := windows.UTF16PtrFromString(".")
	if err != nil {
		t.Fatal(err)
	}
	app, err := windows.UTF16PtrFromString(bin)
	if err != nil {
		t.Fatal(err)
	}
	line, err := windows.UTF16FromString(windows.ComposeCommandLine([]string{bin, "-test.run=^$"}))
	if err != nil {
		t.Fatal(err)
	}
	wd, err := windows.UTF16PtrFromString(dir)
	if err != nil {
		t.Fatal(err)
	}
	pass, err := windows.UTF16FromString(a.password)
	if err != nil {
		t.Fatalf("%s holds a NUL, which no password may", otherPasswordVar)
	}
	t.Log("startAs: waiting for the logon slot")
	select {
	case logonStarts <- struct{}{}:
	case <-bound.Done():
		clear(pass)
		t.Fatalf("startAs: the logon slot was still held %v after the start began: another test's CreateProcessWithLogonW has not returned", childBound)
	}
	t.Logf("startAs: calling CreateProcessWithLogonW as %s", a.name)
	// The call runs on a goroutine of its own, so the test stops waiting at its bound: a call that
	// returns after the test gave up ends the process it started.
	type started struct {
		pi  windows.ProcessInformation
		err error
	}
	done, gaveUp := make(chan started), make(chan struct{})
	go func() {
		pi, err := logon(logonArgs{user: user, domain: domain, pass: pass, app: app, line: line, block: block, wd: wd})
		clear(pass)
		<-logonStarts
		select {
		case done <- started{pi, err}:
		case <-gaveUp:
			if err == nil {
				_ = windows.TerminateProcess(pi.Process, 1)
				_ = windows.CloseHandle(pi.Thread)
				_ = windows.CloseHandle(pi.Process)
			}
		}
	}()
	var st started
	select {
	case st = <-done:
	case <-bound.Done():
		close(gaveUp)
		t.Fatalf("startAs: CreateProcessWithLogonW as %s had not returned %v after the start began", a.name, childBound)
	}
	if st.err != nil {
		t.Fatalf("CreateProcessWithLogonW as %s: %v", a.name, st.err)
	}
	pi := st.pi
	t.Logf("startAs: the child started, process %d", pi.ProcessId)
	_ = windows.CloseHandle(pi.Thread)
	// ended carries the exit code once, to whichever wait takes it; gone is closed after, for the
	// cleanup. Run 46623624998 hung each test's cleanup for go test's whole -timeout: the test had
	// taken the one code, and the cleanup waited on ended for a second that never came.
	ended, gone := make(chan uint32, 1), make(chan struct{})
	go func() {
		var code uint32
		if ev, err := windows.WaitForSingleObject(pi.Process, windows.INFINITE); ev != windows.WAIT_OBJECT_0 || err != nil {
			code = ^uint32(0)
		} else if err := windows.GetExitCodeProcess(pi.Process, &code); err != nil {
			code = ^uint32(0)
		}
		ended <- code
		close(gone)
	}()
	t.Cleanup(func() {
		_ = windows.TerminateProcess(pi.Process, 1)
		select {
		case <-gone:
			_ = windows.CloseHandle(pi.Process)
		case <-time.After(childEndBound):
			// The handle stays open: the goroutine still waits on it.
			t.Errorf("the second account's child, process %d, was still running %v after TerminateProcess; %s", pi.ProcessId, childEndBound, wrote(said))
		}
	})
	return &child{ended: ended, said: said, late: bound.Done(), deadline: deadline}
}

// logonArgs is what logon passes CreateProcessWithLogonW, each UTF-16 and NUL-ended: the account
// user of domain, its password pass, the binary app, its command line line, its environment block
// block (NUL-ended twice) and its folder wd.
type logonArgs struct {
	user, domain, app, wd *uint16
	pass, line, block     []uint16
}

// logon is CreateProcessWithLogonW with in, with no window and no profile loaded, and gives the
// process and its first thread, which the caller closes.
func logon(in logonArgs) (windows.ProcessInformation, error) {
	user, domain, pass, app, line, block, wd := in.user, in.domain, in.pass, in.app, in.line, in.block, in.wd
	var si windows.StartupInfo
	si.Cb = uint32(unsafe.Sizeof(si))
	var pi windows.ProcessInformation
	const flags = windows.CREATE_UNICODE_ENVIRONMENT | windows.CREATE_NO_WINDOW
	if ok, _, err := createProcessWithLogon.Call(uintptr(unsafe.Pointer(user)), uintptr(unsafe.Pointer(domain)), uintptr(unsafe.Pointer(&pass[0])), 0, uintptr(unsafe.Pointer(app)), uintptr(unsafe.Pointer(&line[0])), flags, uintptr(unsafe.Pointer(&block[0])), uintptr(unsafe.Pointer(wd)), uintptr(unsafe.Pointer(&si)), uintptr(unsafe.Pointer(&pi))); ok&0xffffffff == 0 { //nolint:gosec // G103: a proc x/sys does not wrap takes its pointers as uintptr, as peer's own does
		return windows.ProcessInformation{}, err
	}
	return pi, nil
}

// result says what the child's exit code means, with what the child wrote where it failed.
func (c *child) result(code uint32) string {
	switch code {
	case childServed:
		return "was served and ended"
	case childRefused:
		return "was refused at the dial with ERROR_ACCESS_DENIED"
	case childMadeEnd:
		return "was served, and made a server end of the pipe"
	case childFailed:
		said, err := os.ReadFile(c.said)
		if err != nil {
			return fmt.Sprintf("failed, and what it said cannot be read: %v", err)
		}
		return fmt.Sprintf("failed; it wrote:\n%s", said)
	case childMute:
		return "failed, and could not write why"
	case 0:
		return "exited 0: it ran as a test binary, not as the second account's child"
	default:
		return fmt.Sprintf("exited %#x, a code no child of these tests ends with", code)
	}
}

// protect sets the access list of the file or folder at path to sddl's, which is protected, so
// nothing is inherited into it.
func protect(t *testing.T, path, sddl string) {
	t.Helper()
	sd, err := windows.SecurityDescriptorFromString(sddl)
	if err != nil {
		t.Fatalf("SDDL %s: %v", sddl, err)
	}
	dacl, _, err := sd.DACL()
	if err != nil {
		t.Fatal(err)
	}
	if err := windows.SetNamedSecurityInfo(path, windows.SE_FILE_OBJECT, windows.DACL_SECURITY_INFORMATION|windows.PROTECTED_DACL_SECURITY_INFORMATION, nil, nil, dacl, nil); err != nil {
		t.Fatalf("SetNamedSecurityInfo %s: %v", path, err)
	}
}

// copyBinary copies the test binary at from to to, which takes the access list of its folder.
func copyBinary(from, to string) error {
	in, err := os.Open(from)
	if err != nil {
		return err
	}
	defer in.Close()
	out, err := os.OpenFile(to, os.O_WRONLY|os.O_CREATE|os.O_EXCL, 0o700)
	if err != nil {
		return err
	}
	if _, err := io.Copy(out, in); err != nil {
		_ = out.Close()
		return err
	}
	return out.Close()
}

// A second local account, a real one and not the test's own restricted, dials a pipe whose
// ListenPipe listed only another SID, and the kernel refuses it at the dial with
// ERROR_ACCESS_DENIED; the listener accepts nothing.
//
// What it costs when this fails: another account on the machine opens a pipe that lists one, and
// only a Listener in front of it stands between that account and the program.
func TestASecondAccountThePipeDoesNotListIsRefusedAtTheDial(t *testing.T) {
	t.Parallel()
	a := secondAccountOf(t)
	l, name := listen(t, stranger)
	got := acceptOne(l)
	c := startAs(t, a, dialMode, childPipeVar+"="+name)
	took := false
	select {
	case code := <-c.ended:
		if code != childRefused {
			t.Errorf("the second account's dial %s, and want it refused at the dial with ERROR_ACCESS_DENIED", c.result(code))
		}
	case acc := <-got:
		took = true
		if acc.c != nil {
			_ = acc.c.Close()
		}
		t.Errorf("the listener accepted the second account's dial (%v), and the pipe lists only %s", acc.err, stranger)
		c.wait(t, "the child to end once its connection was closed")
	case <-c.late:
		t.Fatal(c.stuck("its dial to be refused or accepted"))
	}
	_ = l.Close()
	if !took {
		if acc := <-got; acc.c != nil || !errors.Is(acc.err, net.ErrClosed) {
			t.Errorf("Accept = %v, %v, want nothing accepted", acc.c, acc.err)
		}
	}
}

// A pipe whose ListenPipe listed a second local account's SID accepts that account's dial, and
// PeerOf on the listening side is that SID, read before a byte of the connection is: the child
// writes none.
//
// What it costs when this fails: a Windows daemon lets in the other account it lists and cannot
// name it, or names the account it runs as instead, so a gate by SID lets every account the pipe
// lists in as the daemon's own.
func TestPeerOfAPipeIsASecondAccountsSIDBeforeAByteIsRead(t *testing.T) {
	t.Parallel()
	a := secondAccountOf(t)
	l, name := listen(t, a.sid)
	got := acceptOne(l)
	c := startAs(t, a, dialMode, childPipeVar+"="+name)
	select {
	case code := <-c.ended:
		t.Fatalf("the second account's child ended before the listener accepted it: it %s", c.result(code))
	case acc := <-got:
		if acc.err != nil {
			t.Fatal(acc.err)
		}
		p, err := PeerOf(acc.c)
		_ = acc.c.Close()
		if err != nil || p != (Peer{User: a.sid}) {
			t.Errorf("PeerOf = %+v, %v, want the second account %s and no process", p, err, a.sid)
		}
	case <-c.late:
		t.Fatal(c.stuck("the listener to accept its dial"))
	}
	if code := c.wait(t, "the child to end once its connection was closed"); code != childServed {
		t.Errorf("the second account's child %s, and want it served", c.result(code))
	}
}

// A second local account makes a pipe with ListenPipe listing the test's own account, which
// dials it, and PeerOf on the dialling side is the second account: the pipe's owner, not the
// account that dialled. The child checks its own side too: PeerOf of the accepted connection is
// the test's account. The test closes its connection only once it has read the byte the child
// writes when it has taken it: a connection closed before the listener takes it is dropped, and
// the child would wait for another.
//
// What it costs when this fails: a client cannot tell that the pipe it dialled was made by
// another account that took the name first, and hands it its requests as if it were the daemon.
func TestPeerOfTheDiallingSideIsASecondAccountThatOwnsThePipe(t *testing.T) {
	t.Parallel()
	a := secondAccountOf(t)
	me := self(t)
	rl, ready := listen(t, a.sid)
	got := acceptOne(rl)
	name := pipeName()
	c := startAs(t, a, listenMode, childPipeVar+"="+name, childReadyVar+"="+ready, childSIDVar+"="+me)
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
	ctx, cancel := context.WithDeadline(t.Context(), c.deadline)
	defer cancel()
	client, err := DialPipe(ctx, name)
	if err != nil {
		t.Fatalf("DialPipe to the second account's pipe: %v", err)
	}
	p, err := PeerOf(client)
	if err != nil || p != (Peer{User: a.sid}) {
		t.Errorf("PeerOf on the dialling side = %+v, %v, want the pipe's owner, the second account %s", p, err, a.sid)
	}
	took := make([]byte, 1)
	if err := client.SetReadDeadline(c.deadline); err != nil {
		t.Errorf("SetReadDeadline: %v", err)
	}
	if _, err := io.ReadFull(client, took); err != nil {
		t.Errorf("reading the byte the child writes once it has taken the connection: %v; %s", err, wrote(c.said))
	}
	_ = client.Close()
	if code := c.wait(t, "the child to end once the test's connection was closed"); code != childServed {
		t.Errorf("the second account's child %s, and want it served", c.result(code))
	}
}
