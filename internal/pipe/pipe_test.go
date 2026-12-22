package pipe

import "testing"

// A pipe's name is \\.\pipe\, in any case, and then a name with no separator
// that does not end in a dot or a space; nothing else is one, on any system.
//
// What it costs when this fails: a name Win32 would open as another, a path
// that climbs out of the pipes' namespace, or another machine's pipe is taken
// for a pipe here by every package that asks.
func TestIsNameTakesAPlainNameUnderThePrefixAlone(t *testing.T) {
	t.Parallel()
	cases := []struct {
		name string
		want bool
	}{
		{`\\.\pipe\app`, true},
		{`\\.\PIPE\app`, true},
		{`\\.\pipe\app.v1`, true},
		{`\\.\pipe\two words`, true},
		{`\\.\pipe\.app`, true},
		{``, false},
		{`app`, false},
		{`\\.\pipe`, false},
		{`\\.\pipe\`, false},
		{`\\.\pipe\.`, false},
		{`\\.\pipe\..`, false},
		{`\\.\pipe\app.`, false},
		{`\\.\pipe\app `, false},
		{`\\.\pipe\a\b`, false},
		{`\\.\pipe\a/b`, false},
		{`\\?\pipe\app`, false},
		{`\\server\pipe\app`, false},
		{`//./pipe/app`, false},
		{`C:\run\app.sock`, false},
		{`/run/app.sock`, false},
		{`127.0.0.1:0`, false},
	}
	ran := 0
	for _, tc := range cases {
		ran++
		if got := IsName(tc.name); got != tc.want {
			t.Errorf("IsName(%q) = %v, and want %v", tc.name, got, tc.want)
		}
	}
	if ran != len(cases) {
		t.Fatalf("ran %d of %d cases", ran, len(cases))
	}
}
