package listen

import (
	"fmt"
	"net"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/birdtable/go-testkit"
)

// A socket whose name is exactly Room bytes is bound in the folder by plain net.Listen, as another
// program binds one, and a name of one byte more is refused: the room is the system's own limit,
// not one short of it and not one over.
//
// What it costs when this fails: a program gives a tool a folder Room said was short enough, and
// the tool's socket fails there with "invalid argument"; or it passes over a folder that would do.
func TestRoomIsTheLongestNameASocketIsBoundWith(t *testing.T) {
	t.Parallel()
	dir := testkit.ShortDir(t)
	room, err := Room(dir)
	if err != nil {
		t.Fatal(err)
	}
	if room < 1 {
		t.Fatalf("Room(%q) is %d, and want room for a name in a short folder", dir, room)
	}
	bind := func(name string) error {
		l, err := (&net.ListenConfig{}).Listen(t.Context(), "unix", filepath.Join(dir, name))
		if err != nil {
			return fmt.Errorf("a name of %d bytes: %w", len(name), err)
		}
		return l.Close()
	}
	if err := bind(strings.Repeat("a", room)); err != nil {
		t.Errorf("Room(%q) is %d, and a socket with a name as long was not bound there: %v", dir, room, err)
	}
	if err := bind(strings.Repeat("b", room+1)); err == nil {
		t.Errorf("Room(%q) is %d, and a socket with a name of %d bytes was bound there, one more", dir, room, room+1)
	}
}

// A relative folder has the room of the absolute one it names, against the folder the program is
// in, and a trailing separator takes none.
//
// What it costs when this fails: a program that passes a relative folder, or a TMPDIR that ends in
// a separator as macOS's does, is told a room its sockets do not have, or one byte less than it has.
func TestRoomIsTheSameForEachSpellingOfAFolder(t *testing.T) {
	t.Parallel()
	here, err := os.Getwd()
	if err != nil {
		t.Fatal(err)
	}
	sep := string(filepath.Separator)
	cases := []struct{ what, folder, abs string }{
		{"the folder the program is in", ".", here},
		{"a relative folder", "sockets", here + sep + "sockets"},
		{"a trailing separator", here + sep, here},
		{"a relative folder with a trailing separator", "sockets" + sep, here + sep + "sockets"},
	}
	ran := 0
	for _, tc := range cases {
		ran++
		want := sunPath - len(tc.abs) - len(sep)
		if got, err := Room(tc.folder); err != nil || got != want {
			t.Errorf("%s: Room(%q) is %d (%v), and want %d, the room in %q", tc.what, tc.folder, got, err, want, tc.abs)
		}
	}
	if ran != len(cases) {
		t.Fatalf("ran %d of %d cases", ran, len(cases))
	}
}

// Room counts down to zero and below it as the folder grows, with no error: a folder that leaves
// one byte, one that leaves none, and one longer than an address holds. A root, which ends in its
// separator already, loses no byte to a second one. None of the long folders is there.
//
// What it costs when this fails: a program that asks about a folder that is too long is given an
// error or a zero, and cannot tell how much shorter it must be; or it takes a folder with no room
// as one that has some.
func TestRoomIsZeroOrLessInAFolderTooLongForASocket(t *testing.T) {
	t.Parallel()
	here, err := os.Getwd()
	if err != nil {
		t.Fatal(err)
	}
	root := filepath.VolumeName(here) + string(filepath.Separator)
	sized := func(n int) string { return root + strings.Repeat("d", n-len(root)) }
	cases := []struct {
		what, folder string
		want         int
	}{
		{"a root", root, sunPath - len(root)},
		{"a folder that leaves one byte", sized(sunPath - 2), 1},
		{"a folder that leaves none", sized(sunPath - 1), 0},
		{"a folder as long as an address holds", sized(sunPath), -1},
		{"a folder longer than an address holds", sized(sunPath + 60), -61},
	}
	ran := 0
	for _, tc := range cases {
		ran++
		if got, err := Room(tc.folder); err != nil || got != tc.want {
			t.Errorf("%s, %d bytes: Room is %d (%v), and want %d", tc.what, len(tc.folder), got, err, tc.want)
		}
	}
	if ran != len(cases) {
		t.Fatalf("ran %d of %d cases", ran, len(cases))
	}
}
