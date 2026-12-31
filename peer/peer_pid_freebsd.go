package peer

// namesProcess is NamesProcess.
const namesProcess = false

// peerPID is 0: the process is not read on FreeBSD.
func peerPID(int) int { return 0 }
