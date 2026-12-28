//go:build !windows

package pipename

// isPipe is IsPipe off Windows: no name is a pipe's here.
func isPipe(string) bool { return false }
