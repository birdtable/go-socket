//go:build !windows

// Not built on Windows: the first bash on a Windows PATH may be WSL's, which reads no Windows path.
// What the tests hold of the script has no branch by system, and CI's Windows jobs run it.

package gosocket_test

import (
	"errors"
	"os"
	"os/exec"
	"path/filepath"
	"slices"
	"strings"
	"testing"
)

// standInCommands is what bash reads before prepare.sh, named by BASH_ENV: a go that adds its
// GOFLAGS, its GOPROXY and its arguments, one call a line, to the file $GO_CALLS names, and fails the
// call whose last argument is $GO_FAILS; and a git that says its repository is not a shallow one, so
// the script fetches nothing. They are functions and no files, so no start meets a file that another
// test's child still holds open to write.
const standInCommands = `go() {
  echo "$GOFLAGS $GOPROXY go $*" >> "$GO_CALLS"
  [ "${!#}" != "$GO_FAILS" ]
}
git() { echo false; }
`

// prepare runs .github/ci/prepare.sh as the job named job, on a RUNNER_OS it makes no account for,
// with standInCommands, and gives go's calls, the script's output and its error.
func prepare(t *testing.T, job, fails string) (calls []string, out string, err error) {
	t.Helper()
	dir := t.TempDir()
	commands, log := filepath.Join(dir, "commands"), filepath.Join(dir, "calls")
	if err := os.WriteFile(commands, []byte(standInCommands), 0o600); err != nil {
		t.Fatal(err)
	}
	cmd := exec.CommandContext(t.Context(), "bash", ".github/ci/prepare.sh")
	cmd.Env = append(cmd.Environ(), "BASH_ENV="+commands, "LC_ALL=C", "RUNNER_OS=none",
		"GITHUB_ENV="+filepath.Join(dir, "env"), "GITHUB_JOB="+job, "GO_CALLS="+log, "GO_FAILS="+fails)
	b, err := cmd.CombinedOutput()
	got, errRead := os.ReadFile(log)
	if errRead != nil && !errors.Is(errRead, os.ErrNotExist) {
		t.Fatal(errRead)
	}
	return slices.Collect(strings.Lines(string(got))), string(b), err
}

// TestThePrepareScriptDownloadsEachPinnedTool runs .github/ci/prepare.sh with a stand-in go. In an
// extra-check job, which runs a task, it downloads the modules of go.mod, of tools/taskfile and of
// each tools/<tool>.mod, the one way a task reaches a tool, and nothing else; in any other job
// go.mod's alone. Each call has the GOFLAGS and the GOPROXY the script hands the steps after it. A
// download that fails ends it red by name, with no second try and no later download.
//
// What it costs when this fails: a tool is downloaded by the member that runs it, beside every other
// member, and a module proxy that fails for a moment turns a release's tier red there.
func TestThePrepareScriptDownloadsEachPinnedTool(t *testing.T) {
	t.Parallel()
	mods, err := filepath.Glob(filepath.Join("tools", "*.mod"))
	if err != nil || len(mods) < 2 {
		t.Fatalf("tools/ holds %d <tool>.mod, and wants two or more: %v", len(mods), err)
	}
	const goCall = "-mod=mod https://proxy.golang.org go "
	own := []string{goCall + "mod download\n"}
	all := []string{own[0], goCall + "-C tools/taskfile mod download\n"}
	for _, m := range mods {
		all = append(all, goCall+"mod download -modfile="+filepath.ToSlash(m)+"\n")
	}
	late := filepath.ToSlash(mods[len(mods)-2])
	for _, c := range []struct {
		name, job, fails string
		want             []string
		said             string
	}{
		{"a job that runs a task", "extra-check", "", all, "the modules of " + late + ": "},
		{"the same on macOS", "extra-check-macos", "", all, "the modules of " + late + ": "},
		{"a job that runs none", "unit", "", own, "the modules of go.mod: "},
		{"a job of no name", "", "", own, "the modules of go.mod: "},
		{"a tool that does not download", "extra-check", "-modfile=" + late, all[:len(all)-1], "the modules of " + late + " did not download"},
	} {
		got, out, errRun := prepare(t, c.job, c.fails)
		if (errRun != nil) != (c.fails != "") {
			t.Errorf("%s: prepare.sh ends with %v:\n%s", c.name, errRun, out)
		}
		if !slices.Equal(got, c.want) {
			t.Errorf("%s: prepare.sh calls go with\n%swant\n%s", c.name, strings.Join(got, ""), strings.Join(c.want, ""))
		}
		if !strings.Contains(out, c.said) {
			t.Errorf("%s: prepare.sh does not say %q:\n%s", c.name, c.said, out)
		}
	}
}
