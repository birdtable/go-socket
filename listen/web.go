// Package listen is how a program answers over HTTP and still costs nothing
// between visits: started by its socket when a request arrives (systemd's
// socket activation, through coreos/go-systemd), gone a while after the last
// request (Idle), or listening on a socket of its own under a lock file, or
// on Windows a named pipe of its own (Listen).
//
// A visit to a page is twenty-odd requests: one process for the visit, not
// one per request, and none between visits.
//
// It is built on coreos/go-systemd's activation, bored-engineer/go-launchd's
// Files for the sockets launchd passes on macOS, docker/go-connections'
// socket options, which give a Unix socket its mode and group before it
// listens, gofrs/flock's lock, Microsoft/go-winio's named pipe on Windows,
// and net/http. It adds what they lack: the rules that tell a socket a run
// before left from one a live program holds, a bind that removes nothing, a
// Close that removes only the socket it bound, the idle exit, and on Windows
// the pipe's access list, its name checked, and a pipe already there refused
// as held.
// The program configures the path, pipe name or address, the socket's mode (0600 unless
// it gives another) and group, each listener's handler, what a connection
// adds to its requests, and every span: ctx's deadline, Grace,
// ReadHeaderTimeout, KeepAlive and NewIdle's after and linger, with no
// default.
package listen

import (
	"context"
	"errors"
	"fmt"
	"net"
	"os"
	"slices"

	"github.com/birdtable/go-socket/pipename"
)

// Listener is one place the program answers, its name, and whether it is a
// socket on this machine: on a server, only the gate in front reaches one,
// which a caller may trust further than a TCP port.
type Listener struct {
	net.Listener
	name  string
	local bool
	// ConnContext, when set, adds the program's own to each connection's
	// context on this listener alone, as http.Server's ConnContext does. Serve
	// runs it after Options.ConnContext, on the context that returned: it must
	// build on the ctx it is given, since a fresh one drops what that added,
	// and a check of the peer reading it then refuses every request. It must
	// not return nil: net/http panics in the accept loop, which ends the
	// program, so it fails closed.
	ConnContext func(ctx context.Context, c net.Conn) context.Context
}

// Name is the listener's name: the path, pipe name or address Listen was given, or the
// name systemd passed with the socket (the unit's FileDescriptorName=, or
// LISTEN_FD_<n> when it gave none).
func (l *Listener) Name() string { return l.name }

// Local says whether the listener is a Unix socket or, on Windows, a named
// pipe, which only a program on this machine reaches, and not a TCP port.
func (l *Listener) Local() bool { return l.local }

// ErrNotActivated is a process that systemd or launchd did not start by the
// socket named, and every process off Linux and macOS, where nothing passes
// one: it wraps errors.ErrUnsupported.
var ErrNotActivated = fmt.Errorf("not started by its socket: systemd or launchd starts this when a request arrives: %w", errors.ErrUnsupported)

// ErrHeld is a path another program listens at: it holds the path's lock, or
// its socket answers. On Windows it is a pipe's name a pipe is already made
// at, by any program, which Listen never joins.
var ErrHeld = errors.New("another program holds it")

// ErrPipeName is a name Listen does not take on this system: on Windows,
// anything starting \, /, . or a drive that is not \\.\pipe\ and then a name
// with no \, / or NUL in it that does not end in a dot or a space, a path among
// them; elsewhere, a name starting \, as a pipe's does. Nothing is made.
var ErrPipeName = errors.New(`a pipe's name on Windows is \\.\pipe\ and then a name with no \ or / in it that does not end in a dot or a space, and a socket's path elsewhere`)

// IsPipe says whether addr is a name Listen takes as a named pipe's on this
// system: on Windows, \\.\pipe\, in any case, and then a name with no \, / or
// NUL in it that does not end in a dot or a space; on every other system, no
// name at all. Listen asks it too, so the two never differ. It reads the name
// alone: a pipe may be there already, or none. It is pipename.IsPipe, which a
// program that makes no listener asks without linking this package.
//
// False does not mean a path. \\.\pipe\a\b, another machine's
// \\server\pipe\app, a TCP address and an empty name are none of them a pipe's
// name here, and not a socket's path either: a program that treats what is left
// as a file's path hands it to a check that refuses a device path first.
func IsPipe(addr string) bool { return pipename.IsPipe(addr) }

// ErrNoAddress is Listen given an empty address, which names neither a path
// nor a TCP address: nothing is made.
var ErrNoAddress = errors.New("no address: give Listen a socket's path or a TCP address")

// ErrNotLoopback is a TCP address LoopbackOnly refuses: its host is not a
// loopback IP or localhost, or is localhost with an answer that is not
// loopback, or is missing, which listens on every interface. Nothing is bound.
var ErrNotLoopback = errors.New("the address is not loopback: LoopbackOnly takes a loopback IP, or localhost with every answer a loopback one")

// ErrLockNotAFile is a lock file's name that is not a plain file: a symbolic
// link, a folder, or anything else. Listen
// refuses it, leaves it as it is, and makes nothing where a link points.
var ErrLockNotAFile = errors.New("the lock file's name is not a plain file")

// ErrMaybeBusy is a socket at the path that refuses a connection, left there
// because the caller did not give ReplaceEvenIfBusy, on every system and
// kernel. Off Linux a busy program that takes no lock refuses a connection as
// a socket nothing listens on does, and on every system a program that takes
// no lock may unlink and bind at the path between rule 4's look and its
// removal, so the removal is the caller's word that no such program listens
// there. Listen fails with it too when the path, once bound, is not its own
// socket by its proof: another program that takes no lock unlinked and bound
// there since, and its socket is left, or unlinked it and nothing is there at
// one of the proof's looks. The text names ReplaceEvenIfBusy for
// the first case; the second wraps it with what it is. A proof whose dial
// fails for Listen's own reason, its ctx having ended among the ways, while
// the path is still its own socket, does not wrap it: Listen removes that
// socket, and the error is the dial's own.
var ErrMaybeBusy = errors.New("a socket that refuses a connection is at the path, and it was not removed: give ReplaceEvenIfBusy to replace it")

// ErrSocketLeft is a socket's path that Close left as it is instead of
// removing it: the path no longer names the
// socket bound, or <path>.lock is no longer the lock file held, so what is
// there may be another program's. The listener is closed and its lock let go
// all the same.
var ErrSocketLeft = errors.New("the socket's path was left as it is")

// closeAll closes each listener and says the errors closing them gave, joined, or nil.
func closeAll(ls []*Listener) error {
	var err error
	for _, l := range ls {
		err = errors.Join(err, l.Close())
	}
	return err
}

// joined is err with cerr, the error of a close that came after it, said as well; err itself when the
// close was clean, so what a caller compares or matches is as it was.
func joined(err, cerr error) error {
	if cerr == nil {
		return err
	}
	return errors.Join(err, cerr)
}

// ListenOption is one way a listener of the program's own differs from the
// default: a socket's 0600 and its writer's group, or a TCP address that is
// any. LoopbackOnly is read for a TCP address, which ignores every other;
// PipeAccounts is a named pipe's alone; the rest are a socket's alone.
// Each system's file declares listen, the options as given, with the fields
// its own listener reads.
type ListenOption func(*listen)

// LoopbackOnly makes a TCP listener of this machine alone. The host of the
// address must be a loopback IP (127.0.0.1, ::1), or localhost, in any case
// and with a trailing dot, every one of whose answers is loopback: it is
// resolved once, under Listen's ctx, and the listener is bound to the IP that
// was checked, the first IPv4 answer or else the first, so a second lookup
// never lands on another address. Any other name is refused before a lookup,
// as is any other IP, a localhost answer that is not loopback or that does
// not resolve, and no host at all (which listens on every interface): the
// error wraps ErrNotLoopback, and nothing is bound. The bind limits where a
// connection comes from, not which account or page sent it, so a server for a
// browser still checks Host. A socket's path or a pipe's name, local by
// construction, is unchanged.
func LoopbackOnly() ListenOption { return func(l *listen) { l.loopback = true } }

// SocketMode is the socket's mode: 0660 lets SocketGroup's members connect.
// The mode must let its owner write (0200): Listen dials the socket to prove
// its path, and a connect needs write, so a mode without it is refused with
// an error that wraps fs.ErrInvalid before anything is made. It is a Unix
// socket's alone: on Windows, whose pipe has its own access list instead
// (Listen says which), Listen refuses it with an error that wraps
// errors.ErrUnsupported.
func SocketMode(mode os.FileMode) ListenOption {
	return func(l *listen) { l.mode, l.modeSet = mode&os.ModePerm, true }
}

// SocketGroup gives the socket to a group, by name: the gate in front runs
// in it. It is a Unix socket's alone: on Windows, whose pipe has no group,
// Listen refuses it with an error that wraps errors.ErrUnsupported.
func SocketGroup(group string) ListenOption { return func(l *listen) { l.group = group } }

// ReplaceEvenIfBusy lets Listen replace a socket at the path that refuses a
// connection, on every system and kernel, knowing it may be a busy or
// starting program's. Without it, Listen refuses such a socket with
// ErrMaybeBusy and leaves it. Give it only where no program that takes no
// lock listens at the path: one that listens through Listen holds the lock,
// and is refused with ErrHeld before its socket is asked. With it, a program
// that takes no lock and unlinks and binds at the path between rule 4's look
// and its removal loses its live socket: on every system, as the removal is a
// look and then an unlink by path, and also where the filesystem gives the
// removed socket's inode number to the new one (ext4, overlayfs). On Linux
// and darwin, with it, a socket bound and not yet listening when Listen asks
// is still left, with ErrHeld, and on darwin so is a live socket whose queue
// is full; the BSDs, unmeasured, ask nothing more. It is a Unix socket's alone: on Windows, where a pipe
// leaves no file to replace, Listen refuses it with an error that wraps
// errors.ErrUnsupported.
func ReplaceEvenIfBusy() ListenOption { return func(l *listen) { l.evenIfBusy = true } }

// PipeAccounts lets other accounts than the program's own and SYSTEM open the named pipe Listen
// makes on Windows. Each of sids, written as Windows writes a SID (S-1-5-21-...), may read and
// write the pipe and read its owner, as an account given to peer.ListenPipe may, and may not make a
// server end. An open that asks for more is refused, and GENERIC_WRITE asks for more, since on a
// pipe it asks to make a server end too: a named account dials with peer.DialPipe or dial.Local,
// and go-winio's own DialPipe is refused. The pipe's owner and other two entries do not change.
//
// So no account named can serve the pipe's name and take a client while the program listens, and
// only then: before it starts, and once it has gone, any account may make a pipe of that name, and
// a dial reaches it. A named account therefore checks, before it sends anything, that peer.PeerOf
// on its connection, which there is the pipe's owner, names the program's account.
//
// A group's SID lets every member in, and how wide a group is stays the caller's to judge. The list
// says who may open the pipe; peer's PeerOf says which of them did. No SID at all, a SID written
// another way, and one that names every caller or none (the null SID, Everyone, ANONYMOUS LOGON,
// Authenticated Users, BUILTIN\Users, INTERACTIVE, LOCAL) are refused with an error that wraps
// fs.ErrInvalid, and nothing is made. Given twice, the last one counts. It is a named pipe's alone:
// for a Unix socket, which has a mode and a group instead, Listen refuses it with an error that
// wraps errors.ErrUnsupported.
func PipeAccounts(sids ...string) ListenOption {
	given := slices.Clone(sids)
	return func(l *listen) { l.accounts = &given }
}
