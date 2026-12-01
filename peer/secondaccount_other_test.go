//go:build !windows

package peer

// secondAccountChild is the Windows child of the second-account tests. No other system starts
// one, so here the process is never that child and the tests run.
func secondAccountChild([]string) (code int, done bool, err error) {
	return 0, false, nil
}
