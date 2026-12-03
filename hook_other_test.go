//go:build !windows

package gosocket_test

import (
	"bytes"
	"errors"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"
)

// fakeHatch is a hatch that writes each call's arguments as a line to the file $HATCH_CALLS names,
// and exits with $HATCH_ARMED's code for hook armed and 0 for any other call. As hatch does, hook
// armed first refuses with exit 2 when GIT_DIR, GIT_WORK_TREE or GIT_COMMON_DIR is set: git sets
// them for a hook it runs in a linked worktree, and the hook unsets them for armed.
const fakeHatch = `#!/bin/sh
printf '%s\n' "$*" >> "$HATCH_CALLS"
case "$1 ${2:-}" in
"hook armed")
  if [ -n "${GIT_DIR:-}${GIT_WORK_TREE:-}${GIT_COMMON_DIR:-}" ]; then
    echo "hatch hook armed: refused: a git variable is set" >&2
    exit 2
  fi
  exit "${HATCH_ARMED:-0}" ;;
esac
exit 0
`

// hookRun is what one run of hooks/pre-push did: the fake hatch's calls, in order, its stderr and
// its exit code.
type hookRun struct {
	calls  []string
	stderr string
	code   int
}

// runHook installs this tree's hooks/pre-push in a fresh folder, as hatch hook arm does, with the
// fake hatch beside it when withHatch, and runs it with sh and args, as git runs a hook, at the top
// of a fresh git repository, with env added. The hook runs with no GIT_ variable but what env adds
// and under a home of its own, so it reads no config of the person's.
func runHook(t *testing.T, withHatch bool, env []string, args ...string) hookRun {
	t.Helper()
	install := t.TempDir()
	body, err := os.ReadFile(filepath.Join("hooks", "pre-push"))
	if err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(install, "pre-push"), body, 0o755); err != nil {
		t.Fatal(err)
	}
	if withHatch {
		if err := os.WriteFile(filepath.Join(install, "hatch"), []byte(fakeHatch), 0o755); err != nil {
			t.Fatal(err)
		}
	}
	repo := t.TempDir()
	git(t, repo, exec.CommandContext(t.Context(), "git", "init", "-q"))
	calls := filepath.Join(t.TempDir(), "calls")
	cmd := exec.CommandContext(t.Context(), "/bin/sh", append([]string{filepath.Join(install, "pre-push")}, args...)...) //nolint:gosec // G204: sh on this tree's own hook, copied to the test's folder, with the test's own arguments
	cmd.Dir = repo
	var hookEnv []string
	for _, kv := range cmd.Environ() {
		if !strings.HasPrefix(strings.ToUpper(kv), "GIT_") && !strings.HasPrefix(kv, "HOME=") {
			hookEnv = append(hookEnv, kv)
		}
	}
	cmd.Env = append(append(hookEnv, "HOME="+t.TempDir(), "HATCH_CALLS="+calls), env...)
	var stderr bytes.Buffer
	cmd.Stderr = &stderr
	out := hookRun{}
	var exit *exec.ExitError
	if err := cmd.Run(); errors.As(err, &exit) {
		out.code = exit.ExitCode()
	} else if err != nil {
		t.Fatalf("sh pre-push %s: %v: %s", strings.Join(args, " "), err, stderr.String())
	}
	out.stderr = stderr.String()
	got, err := os.ReadFile(calls)
	if err != nil && !errors.Is(err, os.ErrNotExist) {
		t.Fatal(err)
	}
	if len(got) > 0 {
		out.calls = strings.Split(strings.TrimSuffix(string(got), "\n"), "\n")
	}
	return out
}

// pinnedHatch is the hatch version tools/hatch.mod pins, read from its require line.
func pinnedHatch(t *testing.T) string {
	t.Helper()
	body, err := os.ReadFile(filepath.Join("tools", "hatch.mod"))
	if err != nil {
		t.Fatal(err)
	}
	for line := range strings.Lines(string(body)) {
		if f := strings.Fields(line); len(f) >= 2 && f[0] == "github.com/birdtable/hatch" && strings.HasPrefix(f[1], "v") {
			return f[1]
		}
	}
	t.Fatal("tools/hatch.mod requires no github.com/birdtable/hatch version")
	return ""
}

// TestPrePushRunsTheArmedCheckAndTheArmedHatchWhateverTheRemote runs hooks/pre-push, installed as
// hatch hook arm installs it, beside a fake hatch that records its calls. For a remote named
// origin, it runs the armed check, then hatch hook pre-push with git's two arguments as --remote
// and --url, the hook's and the hatch pin's files as its sources, the three variables leak reads
// kept (the hooks switch, the leak rules switch and the names list), and the hatch beside it
// running leak. It refuses a remote or url that begins with -, before any hatch runs; a folder
// with no hatch beside the hook; and a clone hatch hook armed refuses, naming the arm command of
// the hatch tools/hatch.mod pins. Under the GIT_DIR git sets in a linked worktree, armed runs with
// it unset.
//
// What it costs when this fails: a push runs a hook that does not check it, or a check the branch
// being pushed chose; or an unarmed clone pushes; or a remote named --tools=x reaches hatch's flag
// parser; or a push from a worktree is refused by armed for git's own variable; or the arm advice
// names a hatch other than the pinned one, so arming installs a hatch the hook does not expect.
func TestPrePushRunsTheArmedCheckAndTheArmedHatchWhateverTheRemote(t *testing.T) {
	t.Parallel()
	const url = "https://example.invalid/go-socket.git"
	const flag = "which hatch would read as a flag of its own: refused"
	const refused = "pre-push: hatch hook armed refused, for the reason hatch gives on the line above"
	const runner = "hook pre-push --remote=origin --url=" + url +
		" --sources hooks/pre-push,tools/hatch.mod,tools/hatch.sum" +
		" --keep HATCH_ALLOW_HOOKS,HATCH_ALLOW_LEAK_RULES,GRAGAS_NAMES_FILE -- "
	const leak = "/hatch leak --names-list-env GRAGAS_NAMES_FILE"
	arm := "go run github.com/birdtable/hatch/cmd/hatch@" + pinnedHatch(t) + " hook arm"
	for _, c := range []struct {
		name      string
		withHatch bool
		env       []string
		args      []string
		code      int
		calls     []string
		said      []string
	}{
		{"a remote named --tools=x", true, nil, []string{"--tools=x", url}, 2, nil, []string{"argument --tools=x begins with -, " + flag}},
		{"a url that begins with -", true, nil, []string{"origin", "-x"}, 2, nil, []string{"argument -x begins with -, " + flag}},
		{"a remote named origin", true, nil, []string{"origin", url}, 0, []string{"hook armed", runner}, nil},
		{"a push from a linked worktree, under GIT_DIR", true, []string{"GIT_DIR=.git"}, []string{"origin", url}, 0,
			[]string{"hook armed", runner}, nil},
		{"no hatch beside it", false, nil, []string{"origin", url}, 2, nil,
			[]string{"no armed hatch is beside this hook", "push again: " + arm}},
		{"a clone hatch does not call armed", true, []string{"HATCH_ARMED=1"}, []string{"origin", url}, 2, []string{"hook armed"},
			[]string{refused, "not armed with origin/main's hooks and pin, arm it, then push again: " + arm}},
	} {
		t.Run(c.name, func(t *testing.T) {
			t.Parallel()
			r := runHook(t, c.withHatch, c.env, c.args...)
			if r.code != c.code {
				t.Errorf("pre-push exited %d, and want %d: %s", r.code, c.code, r.stderr)
			}
			if len(r.calls) != len(c.calls) {
				t.Fatalf("hatch was called %q, and want %q: %s", r.calls, c.calls, r.stderr)
			}
			for i, want := range c.calls {
				got := r.calls[i]
				if want == runner {
					if !strings.HasPrefix(got, runner) || !strings.HasSuffix(got, leak) {
						t.Errorf("call %d is %q, and want %q, then the install's hatch running leak (%q)", i, got, runner, leak)
					}
				} else if got != want {
					t.Errorf("call %d is %q, and want %q", i, got, want)
				}
			}
			for _, said := range c.said {
				if !strings.Contains(r.stderr, said) {
					t.Errorf("stderr is %q, and want it to say %q", r.stderr, said)
				}
			}
		})
	}
}
