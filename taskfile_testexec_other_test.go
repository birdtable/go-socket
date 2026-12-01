//go:build !windows

package gosocket_test

// testThroughTestexec is whether test's own run of the race tests starts each test binary
// through internal/cmd/testexec on this system. It does not here: go test caches nothing it
// runs through -exec, and test takes the race tests from the cache.
const testThroughTestexec = false

// secondAccountTestsLeftOut is whether the test task leaves peer's tests of a second account out
// by name when TESTENV_OTHER_ACCOUNT is unset off CI. It does not here: they build for Windows
// alone, and the task leaves out nothing else.
const secondAccountTestsLeftOut = false
