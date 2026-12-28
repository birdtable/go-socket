//go:build !windows

// Not built on Windows: the first bash on a Windows PATH may be WSL's, which reads no Windows path.
// CI runs ci-checks.sh on Linux alone.

package gosocket_test

import (
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"
)

// repairingGo is what bash reads before ci-checks.sh, named by BASH_ENV: a go that does to a sum what
// Go does under GOFLAGS=-mod=mod. Given a modfile the tree has, it writes the sum anew where there is
// none, and its go list adds a line to it where the system and the modfile are $GO_ADDS, and fails
// where they are $FAILS. Every other call passes and does nothing. A git status fails where $FAILS is
// "git status", and every other git is the real one. They are functions and no files, so no start meets
// a file that another test's child still holds open to write.
const repairingGo = `go() {
  for arg; do
    case "$arg" in
      -modfile=*)
        modfile=${arg#-modfile=}
        [ ! -e "$modfile" ] || [ -e "${modfile%.mod}.sum" ] || echo anew > "${modfile%.mod}.sum"
        ;;
    esac
  done
  [ "$1" = list ] || return 0
  if [ "$GOOS $modfile" = "$GO_ADDS" ]; then echo added >> "${modfile%.mod}.sum"; fi
  [ "$GOOS $modfile" != "$FAILS" ]
}
git() {
  [ "git $1" != "$FAILS" ] || return 1
  command git "$@"
}
`

// TestCIChecksIsRedForASumTheCommitLacks runs .github/ci/ci-checks.sh with repairingGo in a
// repository of the test's own that has two tools. Where the commit holds every sum it passes. It
// fails, naming tools-sums, where go adds a line for a build on Linux, macOS or Windows alone, and
// where the commit has no sum file for a tool at all, and where git status fails, so nothing was
// compared; and it fails by the modfile and the system where a tool's packages do not resolve on one.
//
// What it costs when this fails: a sum goes missing from tools/ in a green pull request, and go
// writes it back unseen in every job, so nothing holds what that module's download has to be.
func TestCIChecksIsRedForASumTheCommitLacks(t *testing.T) {
	t.Parallel()
	script, err := filepath.Abs(filepath.Join(".github", "ci", "ci-checks.sh"))
	if err != nil {
		t.Fatal(err)
	}
	for _, c := range []struct {
		name, adds, fails string
		noSum             bool
		said              string // the script's last line, whole, empty where it passes
	}{
		{"every sum there", "", "", false, ""},
		{"a line Linux alone needs", "linux tools/a.mod", "", false, "failed: tools-sums"},
		{"a line macOS alone needs", "darwin tools/b.mod", "", false, "failed: tools-sums"},
		{"a line Windows alone needs", "windows tools/a.mod", "", false, "failed: tools-sums"},
		{"a sum file missing whole", "", "", true, "failed: tools-sums"},
		{"a git status that fails", "", "git status", false, "failed: tools-sums"},
		{"a tool that does not resolve on Windows", "", "windows tools/b.mod", false, "failed: tools/b.mod:windows"},
	} {
		t.Run(c.name, func(t *testing.T) {
			t.Parallel()
			root, aside := t.TempDir(), t.TempDir()
			files := map[string]string{
				filepath.Join(aside, "commands"):      repairingGo,
				filepath.Join(root, "tools", "a.mod"): "module a\n",
				filepath.Join(root, "tools", "a.sum"): "a\n",
				filepath.Join(root, "tools", "b.mod"): "module b\n",
				filepath.Join(root, "tools", "b.sum"): "b\n",
			}
			if c.noSum {
				delete(files, filepath.Join(root, "tools", "b.sum"))
			}
			if err := os.Mkdir(filepath.Join(root, "tools"), 0o700); err != nil {
				t.Fatal(err)
			}
			for name, body := range files {
				if err := os.WriteFile(name, []byte(body), 0o600); err != nil {
					t.Fatal(err)
				}
			}
			git(t, root, exec.CommandContext(t.Context(), "git", "init", "-q"))
			git(t, root, exec.CommandContext(t.Context(), "git", "add", "-A"))
			git(t, root, exec.CommandContext(t.Context(), "git", "-c", "user.name=test", "-c", "user.email=test@example.invalid", "-c", "commit.gpgsign=false", "commit", "-q", "-m", "the tools"))
			cmd := exec.CommandContext(t.Context(), "bash", script) //nolint:gosec // G204: bash and the tree's own script
			cmd.Dir = root
			isolate(cmd)
			cmd.Env = append(cmd.Env, "BASH_ENV="+filepath.Join(aside, "commands"), "LC_ALL=C",
				"GITHUB_STEP_SUMMARY="+filepath.Join(aside, "summary"), "GO_ADDS="+c.adds, "FAILS="+c.fails)
			out, err := cmd.CombinedOutput()
			if red := c.said != ""; (err != nil) != red {
				t.Fatalf("ci-checks.sh: %v, and wants a failure: %t:\n%s", err, red, out)
			}
			if c.said != "" && !strings.HasSuffix("\n"+string(out), "\n"+c.said+"\n") {
				t.Errorf("ci-checks.sh does not end in %q:\n%s", c.said, out)
			}
		})
	}
}
