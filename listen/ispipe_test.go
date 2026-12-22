package listen

import (
	"crypto/rand"
	"errors"
	"runtime"
	"testing"
)

// IsPipe is true for exactly the addresses Listen makes a named pipe at: each address is given to
// both, and Listen's listener is a pipe where IsPipe says so and nowhere else. On Windows that is
// \\.\pipe\, in any case, and a plain name; elsewhere it is no address, and Listen refuses each
// pipe's name with ErrPipeName.
//
// What it costs when this fails: a program that asks IsPipe before it checks a socket's folder
// skips the check for a name Listen takes as something else, or checks a pipe's name as a path
// and never starts.
func TestIsPipeIsTrueForExactlyTheNamesListenTakesAsAPipe(t *testing.T) {
	t.Parallel()
	name := `\\.\pipe\go-socket-is-` + rand.Text()
	windows := runtime.GOOS == "windows"
	cases := []struct {
		addr string
		pipe bool
	}{
		{name, true},
		{`\\.\PIPE\` + name[len(`\\.\pipe\`):] + "-caps", true},
		{name + " two words.v1", true},
		{name + `\b`, false},
		{name + "/b", false},
		{name + ".", false},
		{name + " ", false},
		{name + "\x00", false},
		{name + "\x00b", false},
		{`\\.\pipe`, false},
		{`\\.\pipe\`, false},
		{`\\.\pipe\..`, false},
		{`\\?\pipe\app`, false},
		{`\\server\pipe\app`, false},
		{`\app.sock`, false},
		{"127.0.0.1:0", false},
		{"", false},
	}
	ran := 0
	for _, tc := range cases {
		ran++
		want := tc.pipe && windows
		if got := IsPipe(tc.addr); got != want {
			t.Errorf("IsPipe(%q) = %v, and want %v", tc.addr, got, want)
		}
		l, err := Listen(soon(t), tc.addr)
		took := err == nil && l.Local()
		if err == nil {
			_ = l.Close()
		}
		if took != want {
			t.Errorf("Listen(%q) made a pipe: %v (%v), and IsPipe says %v", tc.addr, took, err, want)
		}
		if tc.pipe && !windows && !errors.Is(err, ErrPipeName) {
			t.Errorf("Listen(%q) = %v, and want ErrPipeName off Windows", tc.addr, err)
		}
	}
	if ran != len(cases) {
		t.Fatalf("ran %d of %d cases", ran, len(cases))
	}
}

// IsPipe is false for a socket's path on every system, one Listen takes there among them.
//
// What it costs when this fails: a program takes a socket's path for a pipe's name and skips the
// check of the folder that guards it.
func TestIsPipeIsFalseForAPath(t *testing.T) {
	t.Parallel()
	for _, addr := range []string{"/run/app.sock", "./app.sock", "../pipe/app", `C:\run\app.sock`, `.\app.sock`, "app.sock", "//./pipe/app"} {
		if IsPipe(addr) {
			t.Errorf("IsPipe(%q) is true, and want false for a path", addr)
		}
	}
}
