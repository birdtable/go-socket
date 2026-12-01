package gosocket_test

// testThroughTestexec is whether test's own run of the race tests starts each test binary
// through internal/cmd/testexec on this system. It does on Windows, where two of ten runs of
// test failed with no test line, at the cost of the cache.
const testThroughTestexec = true

// secondAccountTestsLeftOut is whether the test task leaves peer's tests of a second account out
// by name when TESTENV_OTHER_ACCOUNT is unset off CI. It does on Windows, the one system they
// build for.
const secondAccountTestsLeftOut = true
