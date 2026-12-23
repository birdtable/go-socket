package gosocket_test

import (
	"crypto/sha256"
	"encoding/hex"
	"os"
	"path/filepath"
	"testing"
)

// shimSum is the SHA-256 of the pre-push shim of hatch v0.27.0, the release tools/hatch.mod pins, as
// that release's `hatch hook shim` prints it. hooks/pre-push and this sum move together.
const shimSum = "f1663c4c0b7bbb8d00ace7fe6a45a9b8fbbdcf0aaefe8bddc07e1079e81f40cd"

// TestThePrePushHookIsHatchsShim holds hooks/pre-push to hatch's shim, byte for byte. What the shim
// does at a push is hatch's own, and hatch's tests hold it.
//
// What it costs when this fails: a push runs a hook of this repository's own writing, which no test
// here runs, in place of the check hatch tests and releases.
func TestThePrePushHookIsHatchsShim(t *testing.T) {
	t.Parallel()
	hook, err := os.ReadFile(filepath.Join("hooks", "pre-push"))
	if err != nil {
		t.Fatal(err)
	}
	if sum := sha256.Sum256(hook); hex.EncodeToString(sum[:]) != shimSum {
		t.Errorf("hooks/pre-push has SHA-256 %x, and want hatch's shim, %s", sum, shimSum)
	}
}
