package main

import (
	"bytes"
	"os"
	"os/exec"
	"path/filepath"
	"slices"
	"strings"
	"testing"
)

// gateRun runs the gate with args under env, a map in place of the environment, and is its exit
// code, stdout and stderr.
func gateRun(t *testing.T, env map[string]string, args ...string) (int, string, string) {
	t.Helper()
	var out, errs bytes.Buffer
	code := run(t.Context(), args, func(k string) string { return env[k] }, &out, &errs)
	return code, out.String(), errs.String()
}

// TestAStepOrAFlagTheGateDoesNotTakeIsCodeTwo holds the gate to 2 for no step, an unknown one
// and an unknown flag, so a typo in a task is told from a check that failed.
//
// What it costs when this fails: a task with a misspelled step reads as a red check.
func TestAStepOrAFlagTheGateDoesNotTakeIsCodeTwo(t *testing.T) {
	t.Parallel()
	for _, args := range [][]string{nil, {"nope"}, {"budget", "-nope"}, {"test", "-tier", "test"}} {
		if code, _, _ := gateRun(t, nil, args...); code != 2 {
			t.Errorf("gate %q exited %d, and wants 2", args, code)
		}
	}
}

// TestTheVersionIsOneTagTheWholeValue holds VERSION's check to the Taskfile's old grep -x and
// its case: one tag, with no leading zero, no second line and nothing after it.
//
// What it costs when this fails: a release tagged v01.2 or "v0.1.0\nv0.2.0" passes.
func TestTheVersionIsOneTagTheWholeValue(t *testing.T) {
	t.Parallel()
	for v, want := range map[string]bool{
		"v0.1.0": true, "v10.20.30": true, "v0.0.0": true,
		"": false, "0.1.0": false, "v0.1": false, "v0.1.0.1": false, "v01.1.0": false, "v0.1.0\n": false,
		"v0.1.0\nv0.2.0": false, "v0.1.x": false, "v0..1": false, " v0.1.0": false, "v0.1.0-rc1": false,
	} {
		if isVersion(v) != want {
			t.Errorf("isVersion(%q) is %v, and wants %v", v, !want, want)
		}
		code, out, _ := gateRun(t, map[string]string{"VERSION": v}, "version")
		if want != (code == 0) {
			t.Errorf("gate version with VERSION=%q exited %d", v, code)
		}
		if !want && !strings.Contains(out, "and wants one tag such as v0.1.0") {
			t.Errorf("gate version with VERSION=%q said %q", v, out)
		}
	}
}

// TestTheBudgetRowIsTheHostsKind holds which row of gate/budgets.yaml a tier takes on each kind of
// host, as the Taskfile's script chose it.
//
// What it costs when this fails: a tier on a host with no budget is held to another's, or CI
// is held to the Mac's.
func TestTheBudgetRowIsTheHostsKind(t *testing.T) {
	t.Parallel()
	file := "host: darwin-arm64   \npre-commit-budget: 30\n"
	for _, c := range []struct {
		tier, host string
		actions    bool
		want       string
	}{
		{"pre-commit", "darwin-arm64", false, "pre-commit-budget"},
		{"release", "darwin-arm64", false, "release-budget"},
		{"release", "darwin-arm64", true, ""},
		{"release", "linux-amd64", false, "release-budget-session"},
		{"release", "windows-amd64", false, "release-budget-session"},
		{"release", "linux-amd64", true, ""},
		{"pre-commit", "linux-amd64", false, ""},
		{"release", "darwin-arm", false, ""},
	} {
		if got := budgetRowFor(c.tier, c.host, c.actions, file); got != c.want {
			t.Errorf("budgetRowFor(%s, %s, actions %v) is %q, and wants %q", c.tier, c.host, c.actions, got, c.want)
		}
	}
	got := budgetArgs("pre-commit", "pre-commit-budget", "100", "16.5")
	if !slices.Contains(got, "--load-before") || got[len(got)-2] != "--advice" {
		t.Errorf("budgetArgs for pre-commit is %q", got)
	}
	if got := budgetArgs("pre-commit", "pre-commit-budget", "100", ""); slices.Contains(got, "--load-before") {
		t.Errorf("budgetArgs with no load is %q, and passes one", got)
	}
	if got := budgetArgs("release", "release-budget", "100", "3"); slices.Contains(got, "--window") {
		t.Errorf("budgetArgs for release is %q, and forgives a load", got)
	}
}

// TestABudgetTierOrStartItDoesNotTakeIsRed holds budget to its refusals before hatch runs.
//
// What it costs when this fails: TIER=pre-push or a START that is no number holds a tier to
// nothing.
func TestABudgetTierOrStartItDoesNotTakeIsRed(t *testing.T) {
	t.Parallel()
	code, _, errs := gateRun(t, nil, "budget", "-tier", "pre-push", "-start", "1", "--", "hatch", "budget")
	if code != 1 || !strings.Contains(errs, "budget: TIER is 'pre-push', and wants pre-commit or release") {
		t.Errorf("budget with TIER pre-push exited %d and said %q", code, errs)
	}
	code, _, errs = gateRun(t, nil, "budget", "-tier", "release", "-start", "soon", "--", "hatch", "budget")
	if code != 1 || !strings.Contains(errs, "START is 'soon'") {
		t.Errorf("budget with START soon exited %d and said %q", code, errs)
	}
}

// TestTheTestStepAddsTheTiersFlagsWhereGoTestTakesThem holds the order of hatch tests' line:
// -exec and the flags before go test's -timeout, the skip before the package pattern, last.
//
// What it costs when this fails: a flag hatch reads as its own, or a skip go test reads as a
// package.
func TestTheTestStepAddsTheTiersFlagsWhereGoTestTakesThem(t *testing.T) {
	t.Parallel()
	prog := []string{"hatch", "tests", "--red-word", "red", "-race", "-timeout=9m", "./..."}
	got := testArgs(prog, []string{"-exec", "'x'"}, []string{"-count=1", "-shuffle=on"}, "^A$")
	want := []string{"hatch", "tests", "--red-word", "red", "-race", "-exec", "'x'", "-count=1", "-shuffle=on", "-timeout=9m", "-skip", "^A$", "./..."}
	if !slices.Equal(got, want) {
		t.Errorf("testArgs is\n%q, and wants\n%q", got, want)
	}
	if got := testArgs([]string{"hatch", "./..."}, nil, nil, "^A$"); !slices.Equal(got, []string{"hatch", "-skip", "^A$", "./..."}) {
		t.Errorf("testArgs with no -timeout is %q", got)
	}
	if !slices.Equal(prog, []string{"hatch", "tests", "--red-word", "red", "-race", "-timeout=9m", "./..."}) {
		t.Errorf("testArgs changed its prog: %q", prog)
	}
}

// TestGORACEKeepsTheCallersOptionsFirst holds the tier's option after the caller's own.
//
// What it costs when this fails: test drops a caller's GORACE, or release adds a pause no tier
// asked for.
func TestGORACEKeepsTheCallersOptionsFirst(t *testing.T) {
	t.Parallel()
	for _, c := range [][3]string{
		{"", "", ""}, {"halt_on_error=1", "", "halt_on_error=1"}, {"", "atexit_sleep_ms=0", "atexit_sleep_ms=0"},
		{"halt_on_error=1", "atexit_sleep_ms=0", "halt_on_error=1 atexit_sleep_ms=0"},
	} {
		if got := gorace(c[0], c[1]); got != c[2] {
			t.Errorf("gorace(%q, %q) is %q, and wants %q", c[0], c[1], got, c[2])
		}
	}
}

// TestASecondAccountIsLeftOutOffCIAlone holds the skip on Windows with no second account named:
// left out by name off CI, saying so, and red under GitHub Actions before any test runs.
//
// What it costs when this fails: a CI job passes with peer's tests of a second account left
// out, or a desk run fails on tests that cannot run there.
func TestASecondAccountIsLeftOutOffCIAlone(t *testing.T) {
	t.Parallel()
	var out, errs bytes.Buffer
	g := gate{ctx: t.Context(), stdout: &out, stderr: &errs, getenv: func(string) string { return "" }}
	r := testRun{goos: "windows", skip: "^A$", other: "B|C"}
	if skip, ok := g.secondAccount(r); !ok || skip != "^A$|^(B|C)$" || !strings.Contains(out.String(), "left out by name: B|C") {
		t.Errorf("secondAccount off CI is %q, %v, and said %q", skip, ok, out.String())
	}
	g.getenv = func(k string) string { return map[string]string{"GITHUB_ACTIONS": "true"}[k] }
	if _, ok := g.secondAccount(r); ok || !strings.Contains(errs.String(), "unset under GitHub Actions") || strings.Contains(errs.String(), "hatch tests") {
		t.Errorf("secondAccount under GitHub Actions is %v, and said %q", ok, errs.String())
	}
	g.getenv = func(k string) string { return map[string]string{"TESTENV_OTHER_ACCOUNT": "other"}[k] }
	if skip, ok := g.secondAccount(r); !ok || skip != "^A$" {
		t.Errorf("secondAccount with an account is %q, %v", skip, ok)
	}
	r.goos = "linux"
	g.getenv = func(string) string { return "" }
	if skip, ok := g.secondAccount(r); !ok || skip != "^A$" {
		t.Errorf("secondAccount on Linux is %q, %v", skip, ok)
	}
}

// TestTheTestStepRefusesATierItDoesNotTake holds test to test and release before anything runs.
//
// What it costs when this fails: TIER=pre-commit runs the race tests with test's flags.
func TestTheTestStepRefusesATierItDoesNotTake(t *testing.T) {
	t.Parallel()
	code, _, errs := gateRun(t, nil, "test", "-tier", "pre-commit", "--", "hatch", "tests", "./...")
	if code != 1 || !strings.Contains(errs, "test: TIER is 'pre-commit', and wants test or release") {
		t.Errorf("test with TIER pre-commit exited %d and said %q", code, errs)
	}
}

// TestTheApiGateFailsClosedWithNoTag holds tags red in a repository with no v tag, and green with
// one: apigate passes with no tag, so a clone that fetched none would hold no break.
//
// What it costs when this fails: CI's api passes on a clone with no tag, every break unheld.
func TestTheApiGateFailsClosedWithNoTag(t *testing.T) {
	t.Parallel()
	dir := t.TempDir()
	git := func(args ...string) {
		t.Helper()
		cmd := exec.CommandContext(t.Context(), "git", append([]string{"-C", dir, "-c", "user.name=t", "-c", "user.email=t@example.com", "-c", "commit.gpgsign=false", "-c", "tag.gpgsign=false"}, args...)...)
		if out, err := cmd.CombinedOutput(); err != nil {
			t.Fatalf("git %q: %v\n%s", args, err, out)
		}
	}
	git("init", "-q")
	if err := os.WriteFile(filepath.Join(dir, "a"), []byte("a\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	git("add", "a")
	git("commit", "-q", "-m", "a")
	git("tag", "x1")
	var out, errs bytes.Buffer
	g := gate{ctx: t.Context(), stdout: &out, stderr: &errs, getenv: func(string) string { return "" }}
	tags := func() int {
		cmd := g.command(nil, "git", "-C", dir, "tag", "--list", "v*")
		var list bytes.Buffer
		cmd.Stdout = &list
		if err := cmd.Run(); err != nil {
			t.Fatal(err)
		}
		return g.tagsFrom(list.String())
	}
	if code := tags(); code != 1 || !strings.Contains(errs.String(), "git fetch --tags") {
		t.Errorf("tags with no v tag exited %d and said %q", code, errs.String())
	}
	git("tag", "v0.1.0")
	if code := tags(); code != 0 {
		t.Errorf("tags with v0.1.0 exited %d", code)
	}
}

// TestWithoutRaceSaysWhyAndWithItSaysNothing holds the without line to a run with no -race.
//
// What it costs when this fails: a run with no race detector reads as a race run.
func TestWithoutRaceSaysWhyAndWithItSaysNothing(t *testing.T) {
	t.Parallel()
	var out bytes.Buffer
	g := gate{ctx: t.Context(), stdout: &out, stderr: &out, getenv: func(string) string { return "" }}
	g.without("release-tests", []string{"hatch", "tests", "-race", "."})
	if out.Len() != 0 {
		t.Errorf("without with -race said %q", out.String())
	}
	g.without("release-tests", []string{"hatch", "tests", "."})
	if !strings.HasPrefix(out.String(), "release-tests: without -race: Go has no race detector for ") || !strings.HasSuffix(out.String(), ", as go list -race says\n") {
		t.Errorf("without with no -race said %q", out.String())
	}
}

// TestTheUnlistedPortsAreThoseOfAGOOSNoSystemHas holds ports to the GOOS the systems leave out.
//
// What it costs when this fails: warm compiles a port lint reads already, or leaves one out.
func TestTheUnlistedPortsAreThoseOfAGOOSNoSystemHas(t *testing.T) {
	t.Parallel()
	got := unlisted([]string{"aix/ppc64", "js/wasm", "linux/386", "linux/amd64", "plan9/386", "plan9/arm"}, []string{"aix/ppc64", "linux/amd64"})
	if want := []string{"js/wasm", "plan9/386", "plan9/arm"}; !slices.Equal(got, want) {
		t.Errorf("unlisted is %q, and wants %q", got, want)
	}
}

// TestTheLastLineIsTailsOne holds lastLine to tail -n 1.
//
// What it costs when this fails: a red run names no verdict.
func TestTheLastLineIsTailsOne(t *testing.T) {
	t.Parallel()
	for in, want := range map[string]string{"": "", "a\n": "a", "a\nb\n": "b", "a\nb": "b"} {
		if got := lastLine([]byte(in)); got != want {
			t.Errorf("lastLine(%q) is %q, and wants %q", in, got, want)
		}
	}
}

// TestGoreleaseListsEveryTagButItsOwnVersion runs go list -m -versions, as gorelease asks for the
// versions a module already has, under the GOPROXY the gorelease step hands it. Behind the file
// proxy stands a second one in place of proxy.golang.org, which already lists VERSION and serves
// the .info and .mod of each release go reads. It ends the chain, so nothing reaches the network.
// go must list every v tag but VERSION, from the step's list and not the second proxy's, and fall
// through to the second proxy for the rest. A capital letter in the module path is escaped as a
// proxy names it, and done removes the step's proxy.
//
// What it costs when this fails: the release tier at a tag is red on gorelease's "version
// already exists" whenever the proxy has seen the tag (go-socket v0.9.3, run 49705939242), or
// gorelease cannot read the base release it compares against.
func TestGoreleaseListsEveryTagButItsOwnVersion(t *testing.T) {
	t.Parallel()
	upstream := t.TempDir()
	at := filepath.Join(upstream, "example.com", "!mod", "@v")
	if err := os.MkdirAll(at, 0o700); err != nil {
		t.Fatal(err)
	}
	for name, body := range map[string]string{
		"list":        "v0.1.0\nv0.2.0\nv0.2.1\n",
		"v0.2.0.info": `{"Version":"v0.2.0","Time":"2026-01-01T00:00:00Z"}`,
		"v0.2.0.mod":  "module example.com/Mod\n",
		"v0.2.1.info": `{"Version":"v0.2.1","Time":"2026-02-01T00:00:00Z"}`,
		"v0.2.1.mod":  "module example.com/Mod\n",
	} {
		if err := os.WriteFile(filepath.Join(at, name), []byte(body), 0o600); err != nil {
			t.Fatal(err)
		}
	}
	up := filepath.ToSlash(upstream)
	if !strings.HasPrefix(up, "/") {
		up = "/" + up
	}
	dir := t.TempDir()
	env, done, err := versionsAside(dir, "example.com/Mod", []string{"v0.1.0", "x1", "v0.2.0", "v0.2.1"}, "v0.2.1", "file://"+up)
	if err != nil {
		t.Fatal(err)
	}
	mod := t.TempDir()
	if err := os.WriteFile(filepath.Join(mod, "go.mod"), []byte("module t\n\ngo 1.22\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	cmd := exec.CommandContext(t.Context(), "go", "list", "-m", "-versions", "example.com/Mod")
	cmd.Dir = mod
	// A module cache of its own: one that already holds the module's files answers before any proxy.
	cmd.Env = append(os.Environ(), append(env, "GOMODCACHE="+t.TempDir(), "GOWORK=off",
		"GOFLAGS=-mod=mod -modcacherw", "GOPRIVATE=", "GONOPROXY=", "GONOSUMDB=", "GOSUMDB=off")...)
	out, err := cmd.CombinedOutput()
	if err != nil {
		t.Fatalf("go list -m -versions under %q: %v\n%s", env, err, out)
	}
	if got, want := strings.TrimSpace(string(out)), "example.com/Mod v0.1.0 v0.2.0"; got != want {
		t.Errorf("go list -m -versions under the gorelease step's GOPROXY prints %q, and wants %q", got, want)
	}
	if err := done(); err != nil {
		t.Fatal(err)
	}
	if left, _ := os.ReadDir(dir); len(left) != 0 {
		t.Errorf("done leaves %d entries of the file proxy in %s", len(left), dir)
	}
}
