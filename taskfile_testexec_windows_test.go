package gosocket_test

// prePushThroughTestexec is whether pre-push's run of the race tests starts each test binary
// through internal/cmd/testexec on this system. It does on Windows, where two of ten pre-push
// tiers failed in the test member with no test line, at the cost of the cache.
const prePushThroughTestexec = true

// secondAccountTestsLeftOut is whether the test task leaves peer's tests of a second account out
// by name when TESTENV_OTHER_ACCOUNT is unset off CI. It does on Windows, the one system they
// build for.
const secondAccountTestsLeftOut = true
