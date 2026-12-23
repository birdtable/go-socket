package listen

import (
	"errors"
	"io/fs"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

// A relative folder that cannot be made absolute, as the folder the program is in was removed, is
// an error that quotes it, and no room. On Linux alone: macOS still gives the path of a folder that
// was removed, so nothing fails there, and Room's own code is the same on both.
//
// What it costs when this fails: a program is told a room worked out from half a path, and gives
// a tool a folder its sockets do not fit in.
func TestRoomOfAFolderThatCannotBeMadeAbsoluteIsAnError(t *testing.T) {
	dir := filepath.Join(socketDir(t), "gone")
	if err := os.Mkdir(dir, 0o700); err != nil {
		t.Fatal(err)
	}
	t.Chdir(dir)
	if err := os.Remove(dir); err != nil {
		t.Fatal(err)
	}
	room, err := Room("sockets")
	if !errors.Is(err, fs.ErrNotExist) || !strings.Contains(err.Error(), `"sockets"`) {
		t.Errorf("Room(sockets) in a folder that is gone: %v, and want fs.ErrNotExist, naming the folder", err)
	}
	if room != 0 {
		t.Errorf("Room(sockets) in a folder that is gone is %d, and want 0 beside its error", room)
	}
}
