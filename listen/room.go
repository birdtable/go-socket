package listen

import (
	"fmt"
	"path/filepath"
	"syscall"
)

// sunPath is the most bytes a Unix socket's path may have on this system: its
// sun_path, as the kernel's sockaddr_un has it, less the NUL that ends it.
// Linux's and Windows' are 108, so 107; macOS's and the BSDs' are 104, so 103.
// Listen's check of a path and Room both read it.
const sunPath = len(syscall.RawSockaddrUnix{}.Path) - 1

// Room is how many bytes the name of a Unix socket may have directly in
// folder, made absolute, on this system: what a socket's address holds, less
// the folder and one separator. Zero or less is no room.
//
// It is for a socket another program binds, at the path itself: a program
// that gives a tool a folder to make its sockets in asks whether their names
// will fit. Listen's own socket needs more, for the private name it is bound
// at first, and Local answers for that one. On Windows it is the room of a
// Unix socket there too, and says nothing about a named pipe, which is in no
// folder.
//
// The folder is measured as filepath.Abs gives it, no link in it followed, so
// another path to the same folder may have another room. Room makes nothing
// and looks at nothing on the disk; its one error is a folder that cannot be
// made absolute.
func Room(folder string) (int, error) {
	abs, err := filepath.Abs(folder)
	if err != nil {
		return 0, fmt.Errorf("listen.Room(%q), made absolute: %w", folder, err)
	}
	// Joined to a name of one byte, as a root ends in its separator already.
	return sunPath - len(filepath.Join(abs, "s")) + 1, nil
}
