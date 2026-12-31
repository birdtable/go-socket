package peer

import "golang.org/x/sys/unix"

// namesProcess is NamesProcess.
const namesProcess = true

// peerPID is the process that last used the other end's socket, of the unix
// socket fd (LOCAL_PEERPID; on the dialling side, until the server accepts, the
// process that last used the listening socket), and 0 where the kernel gives none, as once that end is
// closed. The user was read at connect and stands without it, so no error
// here refuses a peer.
func peerPID(fd int) int {
	pid, err := unix.GetsockoptInt(fd, unix.SOL_LOCAL, unix.LOCAL_PEERPID)
	if err != nil {
		return 0
	}
	return pid
}
