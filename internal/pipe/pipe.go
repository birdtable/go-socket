// Package pipe is what listen, peer and dial share of a Windows named pipe:
// the rule for its name and, on Windows, the screen of the accounts its access
// list may name and the rights a named account gets. Each is written here
// once, so no two of them can differ on who may open a pipe or what its name
// may be.
package pipe

import "strings"

// Prefix is where the name of every pipe on this machine starts.
const Prefix = `\\.\pipe\`

// Cut is what follows Prefix in name, matched as Windows matches it, whatever
// its case, and whether name starts with it and goes on.
func Cut(name string) (rest string, ok bool) {
	if len(name) <= len(Prefix) || !strings.EqualFold(name[:len(Prefix)], Prefix) {
		return "", false
	}
	return name[len(Prefix):], true
}

// IsName says name is \\.\pipe\ and then a name with no separator in it that
// does not end in a dot or a space: Win32 drops those from the last part of a
// path, so \\.\pipe\svc. would open \\.\pipe\svc, and . or .. alone would
// resolve out of \\.\pipe\.
func IsName(name string) bool {
	rest, ok := Cut(name)
	return ok && !strings.ContainsAny(rest, `\/`) && !strings.HasSuffix(rest, ".") && !strings.HasSuffix(rest, " ")
}
