package pipename

import (
	"bytes"
	"os/exec"
	"slices"
	"strings"
	"testing"
)

// IsPipe is true on Windows for \\.\pipe\, in any case, and a plain name, and for nothing else; on
// every other system it is true for no address. listen's own test gives the same names to
// listen.IsPipe and to Listen.
//
// What it costs when this fails: a program skips the check of the folder that guards a socket for
// an address that is a path, or checks a pipe's name as a path and never starts.
func TestIsPipeIsTrueForAPipesNameOnWindowsAlone(t *testing.T) {
	t.Parallel()
	for _, tc := range []struct {
		addr string
		pipe bool
	}{
		{`\\.\pipe\app`, true},
		{`\\.\PIPE\App`, true},
		{`\\.\pipe\two words.v1`, true},
		{`\\.\pipe\a\b`, false},
		{`\\.\pipe\a/b`, false},
		{`\\.\pipe\app.`, false},
		{`\\.\pipe\app `, false},
		{"\\\\.\\pipe\\app\x00", false},
		{"\\\\.\\pipe\\app\x00b", false},
		{`\\.\pipe`, false},
		{`\\.\pipe\`, false},
		{`\\.\pipe\..`, false},
		{`\\?\pipe\app`, false},
		{`\\server\pipe\app`, false},
		{"//./pipe/app", false},
		{`C:\run\app.sock`, false},
		{"/run/app.sock", false},
		{"127.0.0.1:0", false},
		{"", false},
	} {
		want := tc.pipe && pipesHere
		if got := IsPipe(tc.addr); got != want {
			t.Errorf("IsPipe(%q) = %v, and want %v", tc.addr, got, want)
		}
	}
}

// deps is every package a build of pkg links on goos, pkg itself among them, as go list -deps
// names them.
func deps(t *testing.T, goos, pkg string) []string {
	t.Helper()
	cmd := exec.CommandContext(t.Context(), "go", "list", "-deps", pkg) //nolint:gosec // G204: go, and a package this file names
	cmd.Env = append(cmd.Environ(), "GOOS="+goos, "GOARCH=amd64", "CGO_ENABLED=0", "GOTOOLCHAIN=local", "GOPROXY=off", "GOFLAGS=-mod=readonly")
	var stderr bytes.Buffer
	cmd.Stderr = &stderr
	out, err := cmd.Output()
	if err != nil {
		t.Fatalf("go list -deps %s for %s: %v: %s", pkg, goos, err, stderr.Bytes())
	}
	return strings.Fields(string(out))
}

// refused says p is a package pipename links on no system, whatever strings links: os, net and what is
// under it, crypto/tls, and go-winio.
func refused(p string) bool {
	const winio = "github.com/Microsoft/go-winio"
	return p == "os" || p == "crypto/tls" || p == "net" || strings.HasPrefix(p, "net/") ||
		p == winio || strings.HasPrefix(p, winio+"/")
}

// pipename's own build, on Linux, macOS and Windows, links no more than strings, what strings
// links, and the rule for a pipe's name: so no net, no crypto/tls, no os and no library. Its list
// is held to that of strings, which go list gives, so a new Go version changes both together, and
// refused names what may not come in with strings either.
//
// What it costs when this fails: a program that asks one question of a name links a network stack
// for it, and one whose build refuses such packages cannot ask at all.
func TestPipenameLinksNothingBeyondStringsAndTheNamesRule(t *testing.T) {
	t.Parallel()
	const self, rule = "github.com/birdtable/go-socket/pipename", "github.com/birdtable/go-socket/internal/pipe"
	for _, goos := range []string{"linux", "darwin", "windows"} {
		t.Run(goos, func(t *testing.T) {
			t.Parallel()
			got, std := deps(t, goos, "."), deps(t, goos, "strings")
			if !slices.Contains(got, self) || !slices.Contains(std, "strings") {
				t.Fatalf("go list -deps for %s does not name the package it was asked of, so nothing was checked: %q and %q", goos, got, std)
			}
			if goos == "windows" && !slices.Contains(got, rule) {
				t.Errorf("pipename on windows does not link %s, so it has a rule of its own", rule)
			}
			for _, p := range got {
				if refused(p) {
					t.Errorf("pipename on %s links %s, which it may link on no system", goos, p)
				}
				if p != self && p != rule && !slices.Contains(std, p) {
					t.Errorf("pipename on %s links %s, which strings does not", goos, p)
				}
			}
		})
	}
}
