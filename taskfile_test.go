package gosocket_test

import (
	"bytes"
	"context"
	"fmt"
	"go/parser"
	"go/token"
	"io"
	"io/fs"
	"os"
	"os/exec"
	"path/filepath"
	"reflect"
	"regexp"
	"runtime"
	"slices"
	"strconv"
	"strings"
	"sync"
	"testing"
	"time"
)

// noHistory is the start of the line the secrets task says when it fails for want of history.
const noHistory = "secrets: no history to scan: "

// TestSecretsFailsWhereTheTreeHasNoHistoryOfItsOwn runs the secrets task, as Taskfile.yml has
// it, in copies of this tree: one with no .git (as a tree taken from a tarball), one inside a
// folder that is a repository with a commit of its own, one in a repository with no commit, and
// one in a repository with the tree committed. gitleaks git passes the first three having
// scanned no commit of the tree's own; the task must fail them, saying why, and pass the last.
// It runs silent, so a line in what it says is the task's own and not a command it echoes.
func TestSecretsFailsWhereTheTreeHasNoHistoryOfItsOwn(t *testing.T) {
	t.Parallel()
	bin := taskBin(t)
	for _, c := range []struct {
		name string
		// make lays the tree out under root, and says the folder the task runs in.
		make func(t *testing.T, root string) string
		pass bool
	}{
		{"a tree with no .git", func(t *testing.T, root string) string {
			t.Helper()
			copyTree(t, root)
			return root
		}, false},
		{"a tree inside a folder that is a repository with a commit", func(t *testing.T, root string) string {
			t.Helper()
			git(t, root, exec.CommandContext(t.Context(), "git", "init", "-q"))
			git(t, root, exec.CommandContext(t.Context(), "git", "-c", "user.name=test", "-c", "user.email=test@example.invalid", "-c", "commit.gpgsign=false", "commit", "-q", "--allow-empty", "-m", "the folder's"))
			tree := filepath.Join(root, "tree")
			copyTree(t, tree)
			return tree
		}, false},
		{"a tree in a repository with no commit", func(t *testing.T, root string) string {
			t.Helper()
			copyTree(t, root)
			git(t, root, exec.CommandContext(t.Context(), "git", "init", "-q"))
			return root
		}, false},
		{"a tree committed in a repository of its own", func(t *testing.T, root string) string {
			t.Helper()
			copyTree(t, root)
			git(t, root, exec.CommandContext(t.Context(), "git", "init", "-q"))
			git(t, root, exec.CommandContext(t.Context(), "git", "add", "-A"))
			git(t, root, exec.CommandContext(t.Context(), "git", "-c", "user.name=test", "-c", "user.email=test@example.invalid", "-c", "commit.gpgsign=false", "commit", "-q", "-m", "the tree"))
			return root
		}, true},
	} {
		t.Run(c.name, func(t *testing.T) {
			t.Parallel()
			dir := c.make(t, t.TempDir())
			cmd := goTask(t, bin, "--silent", "secrets")
			cmd.Dir = dir
			isolate(cmd)
			out, err := cmd.CombinedOutput()
			said := saysNoHistory(out)
			switch {
			case c.pass && (err != nil || said):
				t.Fatalf("%s: task secrets: %v, and want it to pass:\n%s", c.name, err, out)
			case !c.pass && (err == nil || !said):
				t.Fatalf("%s: task secrets: %v, and want it to fail with %q:\n%s", c.name, err, noHistory, out)
			}
		})
	}
}

// TestTheHooksFolderHoldsPrePushAlone reads hooks, the folder task hooks (hatch hook arm) installs
// from origin/main into the clone's git dir, and wants pre-push in it and nothing else. arm chooses
// which hook files git runs, not what they read: a hook git runs at a checkout, merge or rebase,
// such as hooks/post-checkout, may run the checked-out tree's code, so once main held one, a
// branch would run code of its own in every armed clone that checked it out. This test runs on CI,
// so a pull request that adds one is red before it lands.
// What it costs when this fails: a branch runs code of its own in a clone that only checked it out.
func TestTheHooksFolderHoldsPrePushAlone(t *testing.T) {
	t.Parallel()
	entries, err := os.ReadDir("hooks")
	if err != nil {
		t.Fatal(err)
	}
	var names []string
	for _, e := range entries {
		names = append(names, e.Name())
	}
	if want := []string{"pre-push"}; !slices.Equal(names, want) {
		t.Errorf("hooks holds %q, and want %q alone: arm installs every hook there, and git runs it in every armed clone", names, want)
	}
}

// upToDate is the line go-task says when it skips fmt.
const upToDate = `task: Task "fmt" is up to date`

// TestAMemberKilledBeforeItsStampRunsAgain runs fmt, as Taskfile.yml has it, in a copy of this
// tree: a second run skips it, as its inputs are what they were at its pass. go-task writes a
// member's checksum before the member runs, so a run killed mid-member leaves the checksum and no
// stamp; the test leaves the tree so, the checksum kept and the stamp removed, and fmt must run.
func TestAMemberKilledBeforeItsStampRunsAgain(t *testing.T) {
	t.Parallel()
	dir := t.TempDir()
	copyTree(t, dir)
	bin := taskBin(t)
	run := func() string {
		t.Helper()
		cmd := goTask(t, bin, "fmt")
		cmd.Dir = dir
		isolate(cmd)
		out, err := cmd.CombinedOutput()
		if err != nil {
			t.Fatalf("task fmt: %v:\n%s", err, out)
		}
		return string(out)
	}
	if out := run(); strings.Contains(out, upToDate) {
		t.Fatalf("the first run of fmt skipped it:\n%s", out)
	}
	if out := run(); !strings.Contains(out, upToDate) {
		t.Fatalf("the second run of fmt, its inputs unchanged, ran it:\n%s", out)
	}
	if _, err := os.Stat(filepath.Join(dir, ".task", "checksum", "fmt")); err != nil {
		t.Fatalf("fmt's checksum, which a killed run leaves: %v", err)
	}
	if err := os.Remove(filepath.Join(dir, ".task", "pass", "fmt")); err != nil {
		t.Fatalf("removing fmt's stamp: %v", err)
	}
	if out := run(); strings.Contains(out, upToDate) {
		t.Fatalf("fmt, its checksum kept and its stamp gone, as a killed run leaves it, skipped:\n%s", out)
	}
}

// notOneTag ends the line the version check says when it refuses VERSION.
const notOneTag = `", and wants one tag such as v0.1.0`

// TestTheVersionCheckRefusesAnythingButOneTag runs gorelease, changelog and release, as
// Taskfile.yml has them, in a copy of this tree, with a VERSION that is not one tag: two lines,
// either of them a good tag, or none at all. grep -x tests each line, so it passed the first two
// of them. Each task must refuse them, saying so, before it runs anything. A good tag
// must not be refused; whether changelog then passes is the notes' to say. It runs silent, so
// the line is the check's own and not the script it echoes.
//
// One summary of the three, which runs nothing, says the check is each one's first command.
// The rows of gorelease and changelog then run at once, and release's after them: a release the
// check let through would run every member, this test among them, so release runs only once the
// other two have refused each value (one go-task start after another was 4.46 s of a 10 s
// pre-push).
func TestTheVersionCheckRefusesAnythingButOneTag(t *testing.T) {
	t.Parallel()
	dir := t.TempDir()
	copyTree(t, dir)
	// run runs cmd, a go-task command the caller spells out, in dir, VERSION in its environment,
	// which go-task reads as it reads VERSION=... on its command line.
	run := func(version string, cmd *exec.Cmd) (string, error) {
		cmd.Dir = dir
		isolate(cmd)
		cmd.Env = append(cmd.Env, "VERSION="+version)
		out, err := cmd.CombinedOutput()
		return string(out), err
	}
	bin := taskBin(t)
	task := func(name string) *exec.Cmd {
		return goTask(t, bin, "--silent", name)
	}

	summary, err := run("v0.1.1", goTask(t, bin, "--summary", "gorelease", "changelog", "release"))
	if err != nil {
		t.Fatalf("task --summary gorelease changelog release: %v:\n%s", err, summary)
	}
	sections := map[string]string{}
	for s := range strings.SplitSeq("\n"+summary, "\ntask: ") {
		name, body, _ := strings.Cut(s, "\n")
		sections[name] = body
	}
	for _, name := range []string{"gorelease", "changelog", "release"} {
		if _, cmds, _ := strings.Cut(sections[name], "\ncommands:\n"); !strings.HasPrefix(cmds, " - Task: version\n") {
			t.Fatalf("%s's first command is not the version check, so none is run:\n%s", name, summary)
		}
	}

	bad := []string{"v0.1.1\nx", "x\nv0.1.1", ""}
	// refuses runs each bad value through each of names, all at once, and the good tag through
	// changelog with them when good is set, and waits for every one.
	refuses := func(good bool, names ...string) {
		t.Helper()
		var wg sync.WaitGroup
		for _, name := range names {
			for _, version := range bad {
				cmd := task(name)
				wg.Go(func() {
					out, err := run(version, cmd)
					if err == nil || !strings.Contains(out, notOneTag) {
						t.Errorf("task %s VERSION=%q: %v, and want it refused with %q:\n%s", name, version, err, notOneTag, out)
					}
				})
			}
		}
		if good {
			cmd := task("changelog")
			wg.Go(func() {
				if out, _ := run("v0.1.1", cmd); strings.Contains(out, notOneTag) {
					t.Errorf("task changelog VERSION=v0.1.1 refused the tag:\n%s", out)
				}
			})
		}
		wg.Wait()
	}
	refuses(true, "gorelease", "changelog")
	if t.Failed() {
		t.Fatal("the check lets a value through, so release is not run")
	}
	refuses(false, "release")
}

// TestATestMemberIsJudgedByHatchTests runs test, as Taskfile.yml has it, in a module of its own
// beside a copy of the Taskfile and hatch's modfile: one whose test fails, one
// whose test skips, one with no test, and one whose test passes, for test's own tier;
// TestAReleaseMemberIsJudgedByHatchTests runs the same four for release's (judgedByHatchTests).
// Each but the pass is red: the run names hatch's exit and
// the files it kept under build/, and the json kept ends in hatch's verdict, red
// for the reason the row has, and the run's own output names what made it red, by
// internal/cmd/testred: the failed test and its message, or that the stream names none. Where
// the run goes through internal/cmd/testexec, in release and on
// Windows, it keeps an exits file too (keptExits); elsewhere test runs without testexec, which
// would cost it go test's cache, and keeps the json and the stderr alone. The pass leaves build/
// with no file, the built testexec included.
//
// What it costs when this fails: a tier passes on a skipped test, or on none, as go test does;
// or a run of test that fails leaves nothing to say why, as two of ten Windows
// tiers did, or a red release-tier job names no test, as go-socket's run 46583124322 did on
// windows-11-arm and macos-latest; or a pass leaves a file a run a day.
func TestATestMemberIsJudgedByHatchTests(t *testing.T) {
	t.Parallel()
	judgedByHatchTests(t, "test")
}

// TestAReleaseMemberIsJudgedByHatchTests is TestATestMemberIsJudgedByHatchTests's four rows for
// release's run, test-release's: the copy's test takes TIER release, which test-release sets, as
// test-release is internal and no caller runs it alone. It runs in release, which runs it on every
// system a tag claims before the tag; test's tier skips it, as its own rows hold the same verdicts
// of hatch's for each pull request, and each row starts a whole run of test, eight of which were
// the most of the root package's time on a 4-core Windows runner.
//
// What it costs when this fails: release passes on a skipped test, or on none, or a red release
// run leaves nothing to say why, as a red release-tier job named no test on go-socket's run
// 46583124322.
func TestAReleaseMemberIsJudgedByHatchTests(t *testing.T) {
	t.Parallel()
	judgedByHatchTests(t, "release")
}

// judgedByHatchTests runs TestATestMemberIsJudgedByHatchTests's four rows for tier, test or
// release, each as a subtest of t: the pass first and alone, then the three red rows in parallel.
// Each row builds the same hatch, testexec, testred and race runtime, and four at once on a cold
// build cache built them four times over, the most of the root package's time on a 4-core
// Windows runner; after the pass the red rows read them from the cache.
func judgedByHatchTests(t *testing.T, tier string) {
	t.Helper()
	bin := taskBin(t)
	gomod, err := os.ReadFile("go.mod")
	if err != nil {
		t.Fatal(err)
	}
	goLine, _, _ := strings.Cut(string(gomod)[strings.Index(string(gomod), "\ngo ")+1:], "\n")
	raw, err := os.ReadFile("Taskfile.yml")
	if err != nil {
		t.Fatal(err)
	}
	taskfile := string(raw)
	if tier == "release" {
		taskfile = testAsRelease(t, taskfile)
	}
	through := tier == "release" || testThroughTestexec
	for _, c := range []struct {
		name, file string
		// verdict is the end of hatch's last line on a red run, empty on a pass.
		verdict string
	}{
		{"a test that passes", `func TestPress(t *testing.T) { t.Log("warm") }`, ``},
		{"a test that fails", `func TestPress(t *testing.T) { t.Fatal("the fuser is cold") }`, `: red, tests failed`},
		{"a test that skips", `func TestPress(t *testing.T) { t.Skip("the fuser is cold") }`, `: red, 1 skipped: example.invalid/kiosk.TestPress`},
		{"no test", `var _ = testing.Short`, `: red, no tests ran`},
	} {
		t.Run(tier+", "+c.name, func(t *testing.T) {
			if c.verdict != "" {
				t.Parallel()
			}
			dir := t.TempDir()
			if err := os.WriteFile(filepath.Join(dir, "Taskfile.yml"), []byte(taskfile), 0o600); err != nil {
				t.Fatal(err)
			}
			for _, name := range []string{
				filepath.Join("tools", "hatch.mod"),
				filepath.Join("tools", "hatch.sum"),
				filepath.Join("internal", "cmd", "testexec", "main.go"),
				filepath.Join("internal", "cmd", "testexec", "run.go"),
				filepath.Join("internal", "cmd", "testred", "main.go"),
				filepath.Join("internal", "cmd", "testred", "run.go"),
			} {
				if err := os.MkdirAll(filepath.Dir(filepath.Join(dir, name)), 0o700); err != nil {
					t.Fatal(err)
				}
				if err := copyFile(name, filepath.Join(dir, name)); err != nil {
					t.Fatal(err)
				}
			}
			copyGate(t, dir)
			for name, text := range map[string]string{
				"go.mod":    "module example.invalid/kiosk\n\n" + goLine + "\n",
				"k_test.go": "package kiosk\n\nimport \"testing\"\n\n" + c.file + "\n",
			} {
				if err := os.WriteFile(filepath.Join(dir, name), []byte(text), 0o600); err != nil {
					t.Fatal(err)
				}
			}
			cmd := goTask(t, bin, "--silent", "test")
			cmd.Dir = dir
			isolate(cmd)
			cmd.Env = quickExit(cmd.Env)
			out, err := cmd.CombinedOutput()
			kept, _ := filepath.Glob(filepath.Join(dir, "build", "*"))
			if c.verdict == "" {
				if err != nil || len(kept) != 0 {
					t.Fatalf("task test: %v, kept %q, and want a pass that keeps nothing:\n%s", err, kept, out)
				}
				return
			}
			keptRed(t, dir, out, err, c.verdict, through)
		})
	}
}

// keptRed holds a red run of test in dir, err its exit and out its output. The run names hatch's
// exit and what it kept in build/: go test's json ending in a verdict that ends verdict, holding
// go test's fail where the verdict is that tests failed, and the stderr; through testexec, the
// exits file too (keptExits), and with no testexec, the json and the stderr alone.
func keptRed(t *testing.T, dir string, out []byte, err error, verdict string, through bool) {
	t.Helper()
	failed := strings.HasSuffix(verdict, ": red, tests failed")
	kept, _ := filepath.Glob(filepath.Join(dir, "build", "*"))
	named := `(?m)^test: hatch tests exited 1; go test's json and the verdict are kept in (\S+), the stderr in (\S+)\r?$`
	if through {
		named = `(?m)^test: hatch tests exited 1; go test's json and the verdict are kept in (\S+), the stderr in (\S+), each test binary's start and end in (\S+)\r?$`
	}
	m := regexp.MustCompile(named).FindSubmatch(out)
	if err == nil || m == nil {
		t.Fatalf("task test: %v, and want it red, naming what it kept:\n%s", err, out)
	}
	json, jerr := os.ReadFile(filepath.FromSlash(string(m[1])))
	last := strings.TrimRight(string(json), "\r\n")
	last = last[strings.LastIndex(last, "\n")+1:]
	if _, serr := os.Stat(filepath.FromSlash(string(m[2]))); jerr != nil || serr != nil || !strings.HasPrefix(last, "hatch tests: ") || !strings.HasSuffix(last, verdict) {
		t.Fatalf("what was kept: %v, %v, and want go test's json ending in a verdict that ends %q:\n%s", jerr, serr, verdict, json)
	}
	if failed && (!bytes.Contains(json, []byte(`"Action":"fail"`)) || !bytes.Contains(json, []byte("the fuser is cold"))) {
		t.Fatalf("the json kept holds no fail of go test's:\n%s", json)
	}
	said := `(?m)^testred: the stream names no failed test, no test that never ended, no failed package and no failed build\r?$`
	if failed {
		said = `(?m)^testred: FAIL example\.invalid/kiosk TestPress\r?\n(?:    .*\r?\n)*?    .*the fuser is cold\r?$`
	}
	if !regexp.MustCompile(said).Match(out) {
		t.Fatalf("the red run does not name what made it red, %s:\n%s", said, out)
	}
	if exits := bytes.Contains(out, []byte("test: each test binary's start and end, from ")); exits != through {
		t.Fatalf("the red run prints the exits file: %v, and wants %v, as it goes through testexec:\n%s", exits, through, out)
	}
	if rel, err := filepath.Rel(filepath.Join(dir, "build"), filepath.FromSlash(string(m[1]))); err != nil || strings.Contains(rel, string(filepath.Separator)) || strings.HasPrefix(rel, "..") {
		t.Fatalf("the json is kept at %s, and want it in build/", m[1])
	}
	if !through {
		if len(kept) != 2 || !strings.HasSuffix(kept[0], ".err") || !strings.HasSuffix(kept[1], ".out") {
			t.Fatalf("a run with no testexec kept %q, and want the json and the stderr alone:\n%s", kept, out)
		}
		return
	}
	keptExits(t, string(m[3]), failed)
}

// keptExits holds the exits file a red run through internal/cmd/testexec kept at path: it holds
// the test binary's start by testexec, and, where its test failed, the binary's end with exit
// 0x00000001 and FAIL its last line.
func keptExits(t *testing.T, path string, failed bool) {
	t.Helper()
	exits, err := os.ReadFile(filepath.FromSlash(path))
	want := regexp.MustCompile(`(?m) kiosk\.test(\.exe)? pid \d+ started by testexec pid \d+ in `)
	if failed {
		want = regexp.MustCompile(`(?m) kiosk\.test(\.exe)? pid \d+ started by testexec pid \d+ in .*\n.* kiosk\.test(\.exe)? pid \d+ exited 0x00000001 after \d+\.\d+s; its last line: "FAIL"\n`)
	}
	if err != nil || !want.Match(exits) {
		t.Fatalf("the exits file kept: %v, and want it to match %s:\n%s", err, want, exits)
	}
}

// TestTheReleaseTestIsSkippedByTestAndRunInRelease holds the one test test leaves to
// release, to its function's own name, read from the function itself:
// release-tests runs it by that name alone, and release's members include release-tests while
// pre-push's, the leak tier's, do not. The race tests' one command, written out in test and
// test-release, is the only one with a -skip, and
// TestTheTestTaskTakesTestsFromTheCacheAndReleaseRunsEveryOne holds what each tier skips.
//
// What it costs when this fails: the test is renamed and runs in neither tier, or a -skip
// wider than its name leaves other tests to no tier.
func TestTheReleaseTestIsSkippedByTestAndRunInRelease(t *testing.T) {
	t.Parallel()
	raw, err := os.ReadFile("Taskfile.yml")
	if err != nil {
		t.Fatal(err)
	}
	file := string(raw)
	pattern := "'^" + funcName(TestTheVersionCheckRefusesAnythingButOneTag) + "$'"
	for _, c := range []struct{ task, want string }{
		{"test", `-skip '{{if eq .TIER "release"}}` + strings.Trim(pattern, "'") + `{{else}}`},
		{"release-tests", "-run " + pattern + " ."},
		{"release-members", "\n      - release-tests\n"},
	} {
		if !strings.Contains(taskBlock(t, file, c.task), c.want) {
			t.Errorf("%s does not hold %q:\n%s", c.task, c.want, taskBlock(t, file, c.task))
		}
	}
	if n := strings.Count(file, "-skip "); n != 2 {
		t.Errorf("Taskfile.yml has %d -skip flags, and wants the race tests' command's alone, in test and test-release", n)
	}
	for _, task := range []string{"test", "test-release"} {
		if n := strings.Count(taskBlock(t, file, task), "-skip "); n != 1 {
			t.Errorf("%s has %d -skip flags, and wants the race tests' command's one", task, n)
		}
	}
	if strings.Contains(taskBlock(t, file, "pre-push"), "release-tests") {
		t.Errorf("pre-push runs release-tests:\n%s", taskBlock(t, file, "pre-push"))
	}
}

// TestTheRaceTestsRaceWhereGoHasARaceDetector holds the race flag of test, test-release and
// release-tests, the three runs of hatch tests, to Go's own answer, from go-task's dry run of
// test and release, which runs nothing: for a system with a race detector, linux/amd64, each run
// has -race; for one with none, windows/arm64 and freebsd/arm64, no run has -race; each run goes
// through internal/cmd/gate's test or hatch step, which says where it runs without, and why, as
// the gate's own tests hold; and go list failing for any other
// reason, a bad GOFLAGS here, stops the run with what go said, never dropping -race. That run
// is for linux/amd64, which has a race detector: for a system with none, go list says so before
// it reads GOFLAGS, and the run rightly goes on without -race (on windows-11-arm, CI run
// 46577975653).
//
// What it costs when this fails: release goes red at every run on windows-11-arm, where go test
// refuses -race, and every tag's release-tier run with it; a run without the race detector says
// nothing of it; or a broken toolchain drops the race detector on a system that has one.
func TestTheRaceTestsRaceWhereGoHasARaceDetector(t *testing.T) {
	t.Parallel()
	bin := taskBin(t)
	hatchTests := regexp.MustCompile(`(?m)^.*hatch tests --timeout .*$`)
	for _, c := range []struct {
		env  []string
		race bool
	}{
		{[]string{"GOOS=linux", "GOARCH=amd64"}, true},
		{[]string{"GOOS=windows", "GOARCH=arm64"}, false},
		{[]string{"GOOS=freebsd", "GOARCH=arm64"}, false},
	} {
		t.Run(strings.Join(c.env, " "), func(t *testing.T) {
			t.Parallel()
			cmd := goTask(t, bin, "--dry", "test", "release", "VERSION=v0.1.1")
			isolate(cmd)
			cmd.Env = append(cmd.Env, c.env...)
			out, err := cmd.CombinedOutput()
			if err != nil {
				t.Fatalf("task --dry test release: %v:\n%s", err, out)
			}
			runs := hatchTests.FindAllString(string(out), -1)
			if len(runs) != 3 {
				t.Fatalf("task --dry test release ran hatch tests %d times, and wants 3, test's, test-release's and release-tests':\n%s", len(runs), out)
			}
			for _, run := range runs {
				if has := slices.Contains(strings.Fields(run), "-race"); has != c.race {
					t.Errorf("hatch tests runs with -race: %v, and wants %v: %s", has, c.race, run)
				}
				// The gate says a run has no race detector where its line has no -race:
				// internal/cmd/gate's TestWithoutRaceSaysWhyAndWithItSaysNothing holds the line.
				if !strings.Contains(run, "internal/cmd/gate test ") && !strings.Contains(run, "internal/cmd/gate hatch ") {
					t.Errorf("hatch tests runs with no internal/cmd/gate test or hatch step before it, which says where it runs without -race: %s", run)
				}
			}
		})
	}
	t.Run("GOFLAGS=-mod=bogus", func(t *testing.T) {
		t.Parallel()
		cmd := goTask(t, bin, "--dry", "test")
		isolate(cmd)
		cmd.Env = append(cmd.Env, "GOOS=linux", "GOARCH=amd64", "GOFLAGS=-mod=bogus")
		out, err := cmd.CombinedOutput()
		if err == nil || !strings.Contains(string(out), "-mod=bogus") {
			t.Errorf("task --dry test with go list failing: %v, and did not stop with go's line:\n%s", err, out)
		}
	})
}

// gateTest matches each tier's race tests' line in go-task's dry run: the task's name, and the
// flags, the skip and the GORACE option it hands internal/cmd/gate's test step.
const gateTest = `(?m)^task: \[([a-z-]+)\] go run \./internal/cmd/gate test -tier '[a-z]+' -os '[a-z0-9]+' -flags '([^']*)' -skip '([^']*)' -gorace '([^']*)' `

// TestTheTestTaskTakesTestsFromTheCacheAndReleaseRunsEveryOne holds the flags and the skip each
// tier's race tests run with, from go-task's dry run of the two tiers, which runs
// nothing. test's own run has neither -count=1 nor -shuffle, either of which stops Go caching a
// package's pass, and skips release-tests' one, the one test over 1 s that guards no fail-open,
// and the rows of release's run that TestATestMemberIsJudgedByHatchTests holds for test's,
// each by its function's own name. release's test-release has -count=1 and -shuffle=on and skips
// release-tests' one alone. test's own run adds atexit_sleep_ms=0 to GORACE, and release's
// test-release adds nothing, so it keeps the race detector's pause at exit. Each hands its option
// to internal/cmd/gate's test step, -gorace, which adds it after the caller's own GORACE (its
// TestGORACEKeepsTheCallersOptionsFirst), and no line of the two tiers names GORACE, nor any
// line of Taskfile.yml outside its comments, an env: among them, which a dry run does not
// print, so the tier's option is what reaches the race detector.
// release's members hold test-release and not test, and pre-push, the leak tier, holds neither.
// Each of two runs gives one tier's TIER and TASK, both in its environment and on its command
// line, where go-task takes a variable over its special ones, and each tier's must stay its own.
//
// What it costs when this fails: release skips a test test skips, or runs a cached pass in
// place of a run, so no tier runs it again before a tag; release drops the pause at exit, and a
// race in a goroutine still running as a binary ends is red in no tier; a skipped test is
// renamed and its old name skips nothing; test reruns every package where Go's cache would
// have served it; or a caller's variable, `task release VERSION=... TIER=test`, gives release
// test's run.
func TestTheTestTaskTakesTestsFromTheCacheAndReleaseRunsEveryOne(t *testing.T) {
	t.Parallel()
	type run struct{ flags, skip, race string }
	alone := funcName(TestTheVersionCheckRefusesAnythingButOneTag)
	wants := map[string]run{
		"test":         {"", testTierSkip(), "atexit_sleep_ms=0"},
		"test-release": {"-count=1 -shuffle=on", "^" + alone + "$", ""},
	}
	// Each command line ends in the caller's two variables, which its environment repeats.
	for name, dry := range map[string]func(context.Context) *exec.Cmd{
		"test's": func(ctx context.Context) *exec.Cmd {
			return toolTask(ctx, "--dry", "test", "release", "VERSION=v0.1.1", "TIER=test", "TASK=test")
		},
		"release's": func(ctx context.Context) *exec.Cmd {
			return toolTask(ctx, "--dry", "test", "release", "VERSION=v0.1.1", "TIER=release", "TASK=test-release")
		},
	} {
		t.Run(name, func(t *testing.T) {
			t.Parallel()
			cmd := dry(t.Context())
			caller := cmd.Args[len(cmd.Args)-2:]
			isolate(cmd)
			cmd.Env = append(cmd.Env, caller...)
			out, err := toolOutput(cmd)
			if err != nil {
				t.Fatalf("task --dry test release, %q: %v:\n%s", caller, err, out)
			}
			runs := map[string][]run{}
			for _, m := range regexp.MustCompile(gateTest).FindAllStringSubmatch(string(out), -1) {
				runs[m[1]] = append(runs[m[1]], run{m[2], m[3], m[4]})
			}
			var naming []string
			for line := range strings.Lines(string(out)) {
				if strings.Contains(line, "GORACE") {
					naming = append(naming, strings.TrimRight(line, "\r\n"))
				}
			}
			if len(naming) != 0 {
				t.Errorf("%q from the caller: %d lines of the two tiers name GORACE, want none, as the gate's -gorace adds the tier's option:\n%s", caller, len(naming), strings.Join(naming, "\n"))
			}
			for task, want := range wants {
				if got := runs[task]; len(got) != 1 || got[0] != want {
					t.Errorf("%q from the caller: task %s runs its tests as %+v, want one run as %+v:\n%s", caller, task, got, want, out)
				}
			}
		})
	}
	raw, err := os.ReadFile("Taskfile.yml")
	if err != nil {
		t.Fatal(err)
	}
	file := string(raw)
	// A dry run prints no env:, so the file's own lines are read too: outside its comments, no
	// line names GORACE.
	var setting []string
	for line := range strings.Lines(file) {
		if line = strings.TrimSpace(line); !strings.HasPrefix(line, "#") && strings.Contains(line, "GORACE") {
			setting = append(setting, line)
		}
	}
	if len(setting) != 0 {
		t.Errorf("Taskfile.yml's lines that name GORACE, outside its comments, are %q, want none", setting)
	}
	if prePush := taskBlock(t, file, "pre-push"); strings.Contains(prePush, "test") {
		t.Errorf("pre-push runs test, and it is the leak tier alone:\n%s", prePush)
	}
	release := taskBlock(t, file, "release-members")
	if !strings.Contains(release, "\n      - test-release\n") || strings.Contains(release, "\n      - test\n") {
		t.Errorf("release's members hold test, or not test-release:\n%s", release)
	}
}

// TestWarmBuildsAndRunsNothing holds warm, the untimed step before a timed Tag run,
// to building and no test. go-task's dry run of it runs no task but warm, so
// no member, gate or budget step. Its go commands are these and no other: go list -export,
// which compiles and runs nothing it builds, once for each system in SYSTEMS; internal/cmd/gate's
// ports step, once, which runs go list -export with -e for each port go tool dist list names of
// a GOOS SYSTEMS leaves out, the build TestLintReadsEverySystemTheModuleBuildsFor wants to fail;
// go vet, once for each in BUILT, as systems runs it; go test -c, once, for the race build, which
// builds and vets the test binaries and runs none; go install, once, taskBin's build of go-task;
// and the gate's tools step, once, which runs go tool -n for each tool, building it and printing
// where. No other task names warm, so no tier runs it and none of its time is a tier's.
//
// What it costs when this fails: the untimed step runs a test or a gate, so a host's first
// run of the tier goes untimed under another name, or a tier pays for
// the warm-up inside its budget.
func TestWarmBuildsAndRunsNothing(t *testing.T) {
	t.Parallel()
	raw, err := os.ReadFile("Taskfile.yml")
	if err != nil {
		t.Fatal(err)
	}
	file := string(raw)
	for _, m := range regexp.MustCompile(`\n  ([a-z-]+):\n`).FindAllStringSubmatch(file, -1) {
		if m[1] == "warm" {
			continue
		}
		for line := range strings.Lines(taskBlock(t, file, m[1])) {
			if l := strings.TrimSpace(line); !strings.HasPrefix(l, "#") && strings.Contains(l, "warm") {
				t.Errorf("task %s names warm: %s", m[1], l)
			}
		}
	}
	value := func(name string) string {
		m := regexp.MustCompile(`\n  ` + name + `: (.+)\n`).FindStringSubmatch(file)
		if m == nil {
			t.Fatalf("Taskfile.yml has no var %s", name)
		}
		return m[1]
	}
	count := func(name string) int { return len(strings.Fields(value(name))) }
	cmd := toolTask(t.Context(), "--dry", "warm")
	isolate(cmd)
	out, err := toolOutput(cmd)
	if err != nil {
		t.Fatalf("task --dry warm: %v:\n%s", err, out)
	}
	// Each command warm may run, whole, and how many times, by the vars it runs for.
	allowed := map[string]int{
		"go list -export -test -deps ./... > /dev/null": count("SYSTEMS"),
		// The ports SYSTEMS leaves out: internal/cmd/gate's ports step reads go tool dist list
		// and runs go list -e -export -deps for each, and its run_test.go holds which.
		"go run ./internal/cmd/gate ports " + value("SYSTEMS"): 1,
		"go vet ./...":                          count("BUILT"),
		"go test -race -c -o .task/warm/ ./...": 1,
		// taskBin's install, whose link Go caches apart from go tool's build of go-task.
		"go install -modfile=tools/task.mod github.com/go-task/task/v3/cmd/task": 1,
		// go tool -n for each modfile of tools/, by the gate's tools step.
		"go run ./internal/cmd/gate tools": 1,
	}
	runs := map[string]int{}
	for line := range strings.Lines(string(out)) {
		if strings.HasPrefix(line, "task: [") && !strings.HasPrefix(line, "task: [warm] ") {
			t.Errorf("warm runs another task: %s", line)
		}
		for _, g := range regexp.MustCompile(`\bgo [a-z]+.*`).FindAllString(line, -1) {
			if _, ok := allowed[g]; !ok {
				t.Errorf("warm runs %q, which is none of the builds it may run", g)
			}
			runs[g]++
		}
	}
	for g, want := range allowed {
		if runs[g] != want {
			t.Errorf("warm runs %q %d times, want %d:\n%s", g, runs[g], want, out)
		}
	}
}

// testTierSkip is the -skip of test's own tier: the tests it leaves to release, each by its
// function's own name. test.yml's go test skips the same, as
// TestCISkipsWhatTheTestTierLeavesToRelease holds.
func testTierSkip() string {
	return "^(" + funcName(TestTheVersionCheckRefusesAnythingButOneTag) + "|" + funcName(TestWarmBuildsAndRunsNothing) + "|" + funcName(TestAReleaseMemberIsJudgedByHatchTests) + ")$"
}

// darwinOnly is what a pull request's run on macOS leaves to release beyond the test tier's own
// skip: root, the tests of this package that start a tier, hook or tool, and listen, listen's two
// race guards, their rounds whole. Each takes more of darwin's 15 s line than it has on a hosted
// macOS runner; release-tier.yml's macos-latest job runs them before every tag, and Linux and
// Windows run them on every pull request. listen's names are its functions', which
// TestDarwinsRunLeavesItsListToRelease finds in listen's files.
func darwinOnly() (root, listen []string) {
	root = []string{
		funcName(TestEachTierEndsInItsBudget),
		funcName(TestTheSecondAccountTestsAreLeftOutOffCIAlone),
		funcName(TestTheRaceTestsRaceWhereGoHasARaceDetector),
		funcName(TestAMemberKilledBeforeItsStampRunsAgain),
		funcName(TestATestMemberIsJudgedByHatchTests),
		funcName(TestSecretsFailsWhereTheTreeHasNoHistoryOfItsOwn),
		funcName(TestTheBudgetHoldsEachTier),
	}
	listen = []string{
		"TestListenNeverTakesAnotherProgramsSocketForItsOwn",
		"TestARunBeforesSocketAndAProgramThatUnlinksFirstNeverBothListen",
	}
	return root, listen
}

// funcName is the name of f, a test function of this package, read from the function itself, so a
// test renamed is a name changed here too.
func funcName(f func(*testing.T)) string {
	full := runtime.FuncForPC(reflect.ValueOf(f).Pointer()).Name()
	return full[strings.LastIndex(full, ".")+1:]
}

// testAsRelease is file, Taskfile.yml's text, with test's TIER release, as test-release sets it:
// test-release is internal, so no caller runs it alone, and this runs its script.
func testAsRelease(t *testing.T, file string) string {
	t.Helper()
	const own, release, at = "\n      TIER: test\n", "\n      TIER: release\n", "\n  test:\n"
	test := taskBlock(t, file, "test")
	if strings.Count(test, own) != 1 {
		t.Fatalf("test's TIER is not test alone:\n%s", test)
	}
	head, _, _ := strings.Cut(file, at)
	return head + at + strings.Replace(test, own, release, 1) + file[len(head)+len(at)+len(test):]
}

// taskBlock is the task name's lines in file, Taskfile.yml's text: from "  <name>:" to the
// next task's line.
func taskBlock(t *testing.T, file, name string) string {
	t.Helper()
	_, rest, ok := strings.Cut(file, "\n  "+name+":\n")
	if !ok {
		t.Fatalf("Taskfile.yml has no task %s", name)
	}
	if i := regexp.MustCompile(`\n  [a-z-]+:\n`).FindStringIndex(rest); i != nil {
		rest = rest[:i[0]+1]
	}
	return rest
}

// copyTree copies this tree, every file but .git's, go-task's .task's (the checksums and stamps
// of this clone's runs) and build's (the json of the test member, which runs this, written as it
// copies), to dst.
func copyTree(t *testing.T, dst string) {
	t.Helper()
	err := filepath.WalkDir(".", func(p string, d fs.DirEntry, err error) error {
		switch {
		case err != nil:
			return err
		case d.Name() == ".git" || d.Name() == ".task" || p == "build":
			if d.IsDir() {
				return filepath.SkipDir
			}
			return nil
		case d.IsDir():
			return os.MkdirAll(filepath.Join(dst, p), 0o700)
		case !d.Type().IsRegular():
			return nil
		}
		return copyFile(p, filepath.Join(dst, p))
	})
	if err != nil {
		t.Fatalf("copying the tree to %s: %v", dst, err)
	}
}

// copyGate copies internal/cmd/gate's files but its tests into dir, under the same path: the
// command a task's line runs, which a copy of the Taskfile needs beside it.
func copyGate(t *testing.T, dir string) {
	t.Helper()
	gate := filepath.Join("internal", "cmd", "gate")
	names, err := filepath.Glob(filepath.Join(gate, "*.go"))
	if err != nil || len(names) == 0 {
		t.Fatalf("internal/cmd/gate's files: %q, %v", names, err)
	}
	if err := os.MkdirAll(filepath.Join(dir, gate), 0o700); err != nil {
		t.Fatal(err)
	}
	for _, name := range names {
		if strings.HasSuffix(name, "_test.go") {
			continue
		}
		if err := copyFile(name, filepath.Join(dir, name)); err != nil {
			t.Fatal(err)
		}
	}
}

// copyFile copies the plain file src to dst, which it makes.
func copyFile(src, dst string) (err error) {
	in, err := os.Open(src)
	if err != nil {
		return err
	}
	defer func() { err = joinClose(err, in) }()
	out, err := os.OpenFile(dst, os.O_WRONLY|os.O_CREATE|os.O_EXCL, 0o600)
	if err != nil {
		return err
	}
	defer func() { err = joinClose(err, out) }()
	_, err = io.Copy(out, in)
	return err
}

// joinClose is err, or the error closing c when err is nil.
func joinClose(err error, c io.Closer) error {
	if cerr := c.Close(); err == nil {
		return cerr
	}
	return err
}

// git runs cmd, a git command the caller spells out, in dir, isolated, and fails the test if it
// fails.
func git(t *testing.T, dir string, cmd *exec.Cmd) {
	t.Helper()
	cmd.Dir = dir
	isolate(cmd)
	var out bytes.Buffer
	cmd.Stdout, cmd.Stderr = &out, &out
	if err := cmd.Run(); err != nil {
		t.Fatalf("%s in %s: %v:\n%s", strings.Join(cmd.Args, " "), dir, err, out.String())
	}
}

// isolate gives cmd the environment it would have, as exec.Cmd.Environ says it, less every GIT_
// variable, which a hook running the tests may set to this clone's repository, and with no
// global or system git config read.
func isolate(cmd *exec.Cmd) {
	var env []string
	for _, kv := range cmd.Environ() {
		if !strings.HasPrefix(kv, "GIT_") {
			env = append(env, kv)
		}
	}
	cmd.Env = append(env, "GIT_CONFIG_GLOBAL="+os.DevNull, "GIT_CONFIG_NOSYSTEM=1")
}

// quickExit is env with the race detector's pause at exit taken out, for the race test binary a
// row of TestATestMemberIsJudgedByHatchTests has the test member build and run. Built with -race,
// a process that exits 0 first waits GORACE's atexit_sleep_ms, a second unless set, so a goroutine
// still running may report a race; the row's one test starts no goroutine, and the second was
// most of each row's time, eight rows of a push's, as listen's quickExit says for its own
// children. The binary still exits 66 on a race it found, and the options of env's own
// GORACE are kept, the last GORACE in env being the one a process reads.
func quickExit(env []string) []string {
	opts := ""
	for _, kv := range env {
		if v, ok := strings.CutPrefix(kv, "GORACE="); ok {
			opts = v
		}
	}
	return append(env, "GORACE="+strings.TrimSpace(opts+" atexit_sleep_ms=0"))
}

// saysNoHistory says whether a line of out starts with noHistory: the task's own line, not the
// script that says it.
func saysNoHistory(out []byte) bool {
	for line := range strings.Lines(string(out)) {
		if strings.HasPrefix(line, noHistory) {
			return true
		}
	}
	return false
}

// TestTheBudgetHoldsEachTier runs Taskfile.yml's budget task, hatch budget's call, through a
// Taskfile that includes it (budgetRig), in a folder whose gate/budgets.yaml is this tree's with
// its host set to the one the test runs on, so the budgets hold here. The wrapper's end calls
// budget with the TIER, START and LOAD given; its release is the tier's own vars and budget call,
// read from Taskfile.yml.
//
// pre-commit and release are judged by their wall time: within their budget they pass; a
// pre-commit past its budget passes when its start load is above 15, saying the load forgives
// it, and fails at 15 or with no load read; a release past its budget fails at any load. On a
// host the budgets do not name, budget prints the time and passes. A start in the future, or none,
// or not a number, fails. pre-push is no tier of budget's: it is hatch's leak tier alone, so a
// TIER of pre-push is refused. A tier run with START, LOAD and TIER in its environment keeps what
// it measured, as go-task takes a task's own var over the environment's. Two runs of one tier at
// once in one folder each keep their own verdict, and leave the folder as it was.
//
// What it costs when this fails: a tier past its budget passes, or one within it fails; a push is
// judged by a budget it no longer has; or a run reads another's start, or the caller's.
func TestTheBudgetHoldsEachTier(t *testing.T) {
	t.Parallel()
	r := newBudgetRig(t)
	// end is the wrapper's end for tier, started ago seconds back at load.
	end := func(tier string, ago int64, load string) []string {
		return []string{"end", "TIER=" + tier, "START=" + strconv.FormatInt(time.Now().Unix()-ago, 10), "LOAD=" + load}
	}
	within := func(tier string) string { return `(?m)^budget: ` + tier + `-budget took [0-9]+ s of [0-9]+ s\r?$` }
	forgiven := func(tier string) string {
		return `(?m)^budget: ` + tier + `-budget is over budget, the load forgives it: load 16 before the ` + tier + `, above the limit of 15\r?$`
	}
	over := func(tier string) string { return `(?m)^hatch budget: ` + tier + `-budget is over its budget: ` }

	for _, c := range []struct {
		name, budgets string
		args          []string
		pass          bool
		// want is what the run must say.
		want string
	}{
		{"release from its own start", r.here, []string{"release"}, true, within("release")},
		{"pre-commit 1000 s ago at load 16", r.here, end("pre-commit", 1000, "16"), true, forgiven("pre-commit")},
		{"pre-commit 1000 s ago at load 15", r.here, end("pre-commit", 1000, "15"), false, over("pre-commit")},
		{"pre-commit 1000 s ago at load 1", r.here, end("pre-commit", 1000, "1"), false, over("pre-commit")},
		{"pre-commit 1000 s ago with no load", r.here, end("pre-commit", 1000, ""), false, over("pre-commit")},
		{"release 1000 s ago at load 99", r.here, end("release", 1000, "99"), false, over("release")},
		{"release 1000 s ago with no load", r.here, end("release", 1000, ""), false, over("release")},
		{"pre-commit 600 s from now at load 16", r.here, end("pre-commit", -600, "16"), false, `(?m)^hatch budget: pre-commit-budget: --since [0-9]+ is [0-9]+ s after now`},
		{"pre-commit with a start not a number", r.here, []string{"end", "TIER=pre-commit", "START=1795029899.5", "LOAD="}, false, ``},
		{"pre-commit with no start", r.here, []string{"end", "TIER=pre-commit", "START=", "LOAD="}, false, ``},
		{"pre-push, which has no budget", r.here, end("pre-push", 1000, ""), false, `(?m)^budget: TIER is 'pre-push', and wants pre-commit or release\r?$`},
		{"a tier no tier is", r.here, end("pre-pushed", 1000, ""), false, `(?m)^budget: TIER is 'pre-pushed', and wants pre-commit or release\r?$`},
		{"pre-commit 1000 s ago on a host the budgets do not name", r.elsewhere, end("pre-commit", 1000, ""), true, `(?m)^pre-commit took [0-9]+ s; no budget for this kind of host \([a-z0-9]+-[a-z0-9]+\), so none applies\r?$`},
	} {
		t.Run(c.name, func(t *testing.T) {
			t.Parallel()
			out, err := r.run(t, r.folder(t, c.budgets), c.args)
			switch {
			case c.pass && err != nil:
				t.Fatalf("task %s: %v, and want it to pass:\n%s", strings.Join(c.args, " "), err, out)
			case !c.pass && err == nil:
				t.Fatalf("task %s: passed, and want it to fail:\n%s", strings.Join(c.args, " "), out)
			case !regexp.MustCompile(c.want).Match(out):
				t.Fatalf("task %s: %v, and did not say %s:\n%s", strings.Join(c.args, " "), err, c.want, out)
			case !c.pass && bytes.Contains(out, []byte("forgives it")):
				t.Fatalf("task %s: said the load's line, which no failure says:\n%s", strings.Join(c.args, " "), out)
			case c.want == within("release") && bytes.Contains(out, []byte("forgives it")):
				t.Fatalf("task %s: within its budget, and said a relief's line:\n%s", strings.Join(c.args, " "), out)
			}
		})
	}

	// A hosted runner (GITHUB_ACTIONS set) has no budget on any host, the one the budgets name
	// included: the time is printed and the tier passes whatever it took, as gate/budgets.yaml says.
	for _, c := range []struct {
		name string
		args []string
		want string
	}{
		{"release 1000 s ago on a hosted runner", end("release", 1000, ""), `(?m)^release took [0-9]+ s; no budget for this kind of host \([a-z0-9]+-[a-z0-9]+\), so none applies\r?$`},
		{"pre-commit 1000 s ago at load 1 on a hosted runner", end("pre-commit", 1000, "1"), `(?m)^pre-commit took [0-9]+ s; no budget for this kind of host \([a-z0-9]+-[a-z0-9]+\), so none applies\r?$`},
	} {
		t.Run(c.name, func(t *testing.T) {
			t.Parallel()
			out, err := r.run(t, r.folder(t, r.here), c.args, "GITHUB_ACTIONS=true")
			if err != nil || !regexp.MustCompile(c.want).Match(out) {
				t.Fatalf("task %s with GITHUB_ACTIONS set: %v, and want it to pass saying no budget applies:\n%s", strings.Join(c.args, " "), err, out)
			}
		})
	}

	// The caller's variables, each in its environment and on its command line, where go-task takes
	// them over its special ones, as {{.TASK}}.
	t.Run("an environment that names the measures", func(t *testing.T) {
		t.Parallel()
		late := strconv.FormatInt(time.Now().Unix()+600, 10)
		out, err := runAsCaller(t, r.bin, r.folder(t, r.here), "release", "START="+late, "LOAD=1234.5", "TIER=pre-commit", "TASK=pre-commit", "NOW=0")
		if err != nil {
			t.Fatalf("release, START, LOAD and TIER from its caller: %v:\n%s", err, out)
		}
		if !regexp.MustCompile(within("release")).Match(out) || bytes.Contains(out, []byte("1234.5")) {
			t.Fatalf("release, START, LOAD and TIER from its caller, did not keep what it measured:\n%s", out)
		}
	})

	// Two runs of one tier at once in one folder: neither reads the other's start or load, and
	// neither leaves a file.
	t.Run("two runs of one tier at once", func(t *testing.T) {
		t.Parallel()
		dir := r.folder(t, r.here)
		files := func() []string {
			var names []string
			if err := filepath.WalkDir(dir, func(p string, _ fs.DirEntry, err error) error {
				names = append(names, p)
				return err
			}); err != nil {
				t.Fatal(err)
			}
			return names
		}
		before := files()
		var wg sync.WaitGroup
		for _, c := range []struct {
			args []string
			pass bool
			want string
		}{
			{[]string{"release"}, true, within("release")},
			{end("pre-commit", 1000, "16"), true, forgiven("pre-commit")},
			{end("pre-commit", -600, ""), false, `(?m)^hatch budget: pre-commit-budget: --since [0-9]+ is [0-9]+ s after now`},
		} {
			wg.Go(func() {
				out, err := r.run(t, dir, c.args)
				if (err == nil) != c.pass || !regexp.MustCompile(c.want).Match(out) {
					t.Errorf("task %s, beside two other runs: %v, and want it to say %s:\n%s", strings.Join(c.args, " "), err, c.want, out)
				}
			})
		}
		wg.Wait()
		if after := files(); !slices.Equal(before, after) {
			t.Errorf("two runs left the folder %q, and want it as it was, %q", after, before)
		}
	})
}

// budgetRig is what a test that runs Taskfile.yml's budget task through budgetWrapper's Taskfile
// needs: the wrapper, the budgets with this host's line and with one no host has, go.mod's go
// line, and the go-task taskBin built. Making one warms the tools the budget runs.
type budgetRig struct {
	wrapper, here, elsewhere, goLine, bin string
}

func newBudgetRig(t *testing.T) budgetRig {
	t.Helper()
	wrapper, here, elsewhere, goLine := budgetWrapper(t)
	warmBudgetTools(t)
	return budgetRig{wrapper, here, elsewhere, goLine, taskBin(t)}
}

// folder makes a folder with the wrapper, the budgets given, a go.mod, and hatch's and go-task's
// modfiles.
func (r budgetRig) folder(t *testing.T, budgets string) string {
	t.Helper()
	dir := t.TempDir()
	if err := os.MkdirAll(filepath.Join(dir, "gate"), 0o700); err != nil {
		t.Fatal(err)
	}
	if err := os.MkdirAll(filepath.Join(dir, "tools"), 0o700); err != nil {
		t.Fatal(err)
	}
	for name, body := range map[string]string{
		"Taskfile.yml":                        r.wrapper,
		filepath.Join("gate", "budgets.yaml"): budgets,
		"go.mod":                              "module example.invalid/budget\n\n" + r.goLine + "\n",
	} {
		if err := os.WriteFile(filepath.Join(dir, name), []byte(body), 0o600); err != nil {
			t.Fatal(err)
		}
	}
	for _, tool := range []string{"hatch", "task"} {
		for _, ext := range []string{".mod", ".sum"} {
			name := filepath.Join("tools", tool+ext)
			if err := copyFile(name, filepath.Join(dir, name)); err != nil {
				t.Fatal(err)
			}
		}
	}
	copyGate(t, dir)
	return dir
}

// run runs the wrapper with args in dir, GITHUB_ACTIONS taken out of its environment and env put
// in.
func (r budgetRig) run(t *testing.T, dir string, args []string, env ...string) ([]byte, error) {
	t.Helper()
	cmd := goTask(t, r.bin, args...)
	cmd.Dir = dir
	isolate(cmd)
	cmd.Env = append(slices.DeleteFunc(cmd.Env, func(kv string) bool { return strings.HasPrefix(kv, "GITHUB_ACTIONS=") }), env...)
	return cmd.CombinedOutput()
}

// budgetTools is hatch and go-task built once as the budget runs them, go tool's build of
// each, which Go caches apart from taskBin's go install. A tier run whose budget builds
// go-task counts that build in its CPU time, and on a cold build cache, with tests building it at
// once, runs past a hang guard of 10 s.
var budgetTools struct { //nolint:gochecknoglobals // built once, for every test that runs budget
	once sync.Once
	err  error
}

// warmBudgetTools builds budgetTools once, in the test's own environment, as the runs of budget
// have it, and fails the test where a build fails.
func warmBudgetTools(t *testing.T) {
	t.Helper()
	budgetTools.once.Do(func() {
		for _, tool := range []string{"hatch", "task"} {
			cmd := exec.CommandContext(t.Context(), "go", "tool", "-modfile=tools/"+tool+".mod", "-n", tool) //nolint:gosec // G204: go tool and a name spelled out here; no shell reads them
			isolate(cmd)
			if out, err := cmd.CombinedOutput(); err != nil {
				budgetTools.err = fmt.Errorf("go tool -modfile=tools/%s.mod -n %s: %w: %s", tool, tool, err, out)
				return
			}
		}
	})
	if budgetTools.err != nil {
		t.Fatal(budgetTools.err)
	}
}

// runAsCaller runs go-task's task in dir with each of caller's variables both on its command line
// and in its environment, GITHUB_ACTIONS taken out of it.
func runAsCaller(t *testing.T, bin, dir, task string, caller ...string) ([]byte, error) {
	t.Helper()
	cmd := goTask(t, bin, append([]string{task}, caller...)...)
	cmd.Dir = dir
	isolate(cmd)
	cmd.Env = append(slices.DeleteFunc(cmd.Env, func(kv string) bool { return strings.HasPrefix(kv, "GITHUB_ACTIONS=") }), caller...)
	return cmd.CombinedOutput()
}

// budgetWrapper is TestTheBudgetHoldsEachTier's Taskfile, which includes this one: its end calls
// budget with the TIER, START and LOAD given, and its release is that tier's own vars and budget
// call, read from Taskfile.yml, with no member between. It says too
// gate/budgets.yaml with its host set to the one the test runs on, and to one no host is, and
// go.mod's go line.
func budgetWrapper(t *testing.T) (wrapper, here, elsewhere, goLine string) {
	t.Helper()
	raw, err := os.ReadFile("Taskfile.yml")
	if err != nil {
		t.Fatal(err)
	}
	file := string(raw)
	budgets, err := os.ReadFile(filepath.Join("gate", "budgets.yaml"))
	if err != nil {
		t.Fatal(err)
	}
	const mac = "\nhost: darwin-arm64\n"
	if strings.Count(string(budgets), mac) != 1 {
		t.Fatalf("gate/budgets.yaml has not one line %q:\n%s", strings.TrimSpace(mac), budgets)
	}
	// The host as go-task's {{OS}}-{{ARCH}} says it: the task binary is built for this host.
	goenv := exec.CommandContext(t.Context(), "go", "env", "GOHOSTOS", "GOHOSTARCH")
	host, err := goenv.Output()
	if err != nil {
		t.Fatalf("go env GOHOSTOS GOHOSTARCH: %v", err)
	}
	here = strings.Replace(string(budgets), mac, "\nhost: "+strings.Join(strings.Fields(string(host)), "-")+"\n", 1)
	elsewhere = strings.Replace(string(budgets), mac, "\nhost: plan9-mips\n", 1)
	gomod, err := os.ReadFile("go.mod")
	if err != nil {
		t.Fatal(err)
	}
	goLine, _, _ = strings.Cut(string(gomod)[strings.Index(string(gomod), "\ngo ")+1:], "\n")
	hatch := regexp.MustCompile(`\n  HATCH: .+\n`).FindString(file)
	if hatch == "" {
		t.Fatal("Taskfile.yml has no var HATCH")
	}
	abs, err := filepath.Abs("Taskfile.yml")
	if err != nil {
		t.Fatal(err)
	}
	wrapper = "version: '3'\nvars:" + hatch + "includes:\n  lib:\n    taskfile: '" + filepath.ToSlash(abs) + "'\n    dir: .\ntasks:\n" +
		"  end:\n    cmds:\n      - task: lib:budget\n        vars: {TIER: '{{.TIER}}', START: '{{.START}}', LOAD: '{{.LOAD}}'}\n"
	for _, tier := range []string{"release"} {
		block := taskBlock(t, file, tier)
		_, vars, _ := strings.Cut(block, "\n    vars:\n")
		vars, _, _ = strings.Cut(vars, "    cmds:\n")
		call := regexp.MustCompile(`\n      - task: budget\n(        vars: .+\n)`).FindStringSubmatch(block)
		if vars == "" || call == nil {
			t.Fatalf("%s has no vars, or no budget call:\n%s", tier, block)
		}
		wrapper += "  " + tier + ":\n    vars:\n" + vars + "    cmds:\n      - task: lib:budget\n" + call[1]
	}
	return wrapper, here, elsewhere, goLine
}

// TestEachTierEndsInItsBudget holds each tier to its shape: pre-commit and release are their
// members, then budget, their last command, and give budget the tier's own name; pre-push is
// hatch's leak tier alone, with no budget; release checks its VERSION first.
//
// What it costs when this fails: a tier's member runs outside its time, or a tier is held to
// another's budget, and a tier past its budget passes.
func TestEachTierEndsInItsBudget(t *testing.T) {
	t.Parallel()
	// One go-task for the three summaries, which it prints in the order asked, each from
	// its "task: <name>" line: a go tool run costs about a second of CPU. It is the test's one
	// run, so go tool costs less here than taskBin's build.
	cmd := toolTask(t.Context(), "--summary", "pre-commit", "pre-push", "release")
	isolate(cmd)
	out, err := toolOutput(cmd)
	if err != nil {
		t.Fatalf("task --summary pre-commit pre-push release: %v:\n%s", err, out)
	}
	raw, err := os.ReadFile("Taskfile.yml")
	if err != nil {
		t.Fatal(err)
	}
	tiers := []string{"pre-commit", "pre-push", "release"}
	summaries := strings.Split("\n"+string(out), "\ntask: ")
	if len(summaries) != len(tiers)+1 || strings.TrimSpace(summaries[0]) != "" {
		t.Fatalf("task --summary pre-commit pre-push release printed %d summaries, want %d:\n%s", len(summaries)-1, len(tiers), out)
	}
	for i, tier := range tiers {
		name, summary, _ := strings.Cut(summaries[i+1], "\n")
		if name != tier {
			t.Errorf("summary %d is of %q, want %q:\n%s", i+1, name, tier, out)
			continue
		}
		_, cmds, _ := strings.Cut(summary, "\ncommands:\n")
		if tier == "release" {
			// release checks its VERSION before anything else (TestTheVersionCheckRefusesAnythingButOneTag),
			// and then clears its stamps.
			cmds = strings.TrimPrefix(cmds, " - Task: version\n - rm -rf .task/pass\n")
		}
		want := " - Task: " + tier + "-members\n - Task: budget\n"
		if tier == "pre-push" {
			want = " - Task: leak\n"
		}
		if cmds != want && cmds != want+"\n" {
			t.Errorf("%s's commands are %q, and want %q", tier, cmds, want)
		}
		if tier == "pre-push" {
			if block := taskBlock(t, string(raw), tier); strings.Contains(block, "budget") && strings.Contains(block, "task: budget") {
				t.Errorf("pre-push gives budget a call, and it has no budget:\n%s", block)
			}
			continue
		}
		if block := taskBlock(t, string(raw), tier); !strings.Contains(block, "\n      - task: budget\n        vars: {TIER: "+tier+", START: '{{.START}}', ") {
			t.Errorf("%s does not give budget its own name and its START:\n%s", tier, block)
		}
	}
}

// built is go-task as taskBin built it, once for the package's tests: the folder it is in, which
// TestMain removes when they end, and the build's failure, said to each test that asks.
var built struct { //nolint:gochecknoglobals // arch.ports.12: one go-task build shared by the package's tests, which no test can hand another
	once sync.Once
	dir  string
	err  error
}

// TestMain runs the package's tests, removes the folder taskBin built go-task into, as
// testkit.Main removes its own, and exits with the tests' code.
func TestMain(m *testing.M) {
	code := m.Run()
	if built.dir != "" {
		_ = os.RemoveAll(built.dir)
	}
	os.Exit(code)
}

// taskBin builds go-task from tools/task.mod, the one go tool runs, into a folder of the
// package's own, and says its path. A test that runs go-task three times or more takes it so: go
// tool resolves the tool again at each start, about a CPU-second each, most of it the system's
// (0.33 s user and 0.71 s system), where the build, its link cached, costs about two and a
// half once. It is built once for every test that asks, the first
// building it under its own context and the rest waiting: four builds at once, one a test, were
// ten CPU-seconds and the first two seconds of a push's longest package. The
// path is the package's own, not one a tool printed.
func taskBin(t *testing.T) string {
	t.Helper()
	built.once.Do(func() {
		dir, err := os.MkdirTemp("", "go-socket-task-")
		if err != nil {
			built.err = err
			return
		}
		built.dir = dir
		cmd := exec.CommandContext(t.Context(), "go", "install", "-modfile=tools/task.mod", "github.com/go-task/task/v3/cmd/task")
		cmd.Env = append(cmd.Environ(), "GOBIN="+dir)
		if out, err := cmd.CombinedOutput(); err != nil {
			built.err = fmt.Errorf("go install -modfile=tools/task.mod github.com/go-task/task/v3/cmd/task into %s: %w:\n%s", dir, err, out)
		}
	})
	if built.err != nil {
		t.Fatal(built.err)
	}
	// On Windows go install writes task.exe, and exec.Command finds it from this absolute
	// path by PATHEXT, as it finds any absolute path's extension.
	return filepath.Join(built.dir, "task")
}

// goTask is the command that runs bin, the go-task taskBin built for the test, with args, under
// t's context, and with --color=false: go-task colors its output where CI is true, as on a
// release runner, and the tests read that output line by line (on a release run by hand,
// "task: gorelease" came wrapped in escape codes). The flag outranks TASK_COLOR, a taskrc and
// NO_COLOR, so no setting of the runner's turns color back on.
func goTask(t *testing.T, bin string, args ...string) *exec.Cmd {
	t.Helper()
	return exec.CommandContext(t.Context(), bin, append([]string{"--color=false"}, args...)...) //nolint:gosec // G204: the go-task the test built into its own folder (taskBin), with the test's own arguments
}

// toolTask is goTask for a test that runs go-task once and so takes it from go tool rather than
// taskBin's build: go tool -modfile=tools/task.mod task, with --color=false and args, under ctx.
// The release run by hand on v0.5.0 had TestEachTierEndsInItsBudget and
// TestTheTestTaskTakesTestsFromTheCacheAndReleaseRunsEveryOne read no line under CI's color.
func toolTask(ctx context.Context, args ...string) *exec.Cmd {
	return exec.CommandContext(ctx, "go", append([]string{"tool", "-modfile=tools/task.mod", "task", "--color=false"}, args...)...) //nolint:gosec // G204: the module's own go-task, from tools/task.mod, with the test's own arguments
}

// toolOutput runs cmd, a toolTask command, and is its combined output without the lines go tool
// prints as it fetches go-task's modules into a cold module cache, before go-task starts, such as
// "go: downloading cloud.google.com/go v0.123.0". None is go-task's, and a test that reads the
// output line by line took one for its own: warm's read "go v0.123.0" as a go command, and the
// tiers' summaries found text before the first. Any other line of go's, an error among them, stays.
func toolOutput(cmd *exec.Cmd) ([]byte, error) {
	out, err := cmd.CombinedOutput()
	var kept []byte
	for line := range bytes.Lines(out) {
		if !bytes.HasPrefix(line, []byte("go: downloading ")) {
			kept = append(kept, line...)
		}
	}
	return kept, err
}

// TestTheSecondConsumerUsesEveryPackageAndRunsInPreCommit holds internal/second, a program
// on values unlike ours, to what it is for: its files import every package of the module outside
// internal/ that has code, as go list finds them, so a package added later is one the second
// consumer must use too; pre-commit's members include second, and second runs internal/second's
// tests.
//
// What it costs when this fails: a package, or a new one, is never used by a program on values
// unlike ours, or the program stops running in the tier every commit runs, and a value fixed in
// a library goes unseen until a second business meets it.
func TestTheSecondConsumerUsesEveryPackageAndRunsInPreCommit(t *testing.T) {
	t.Parallel()
	listed, err := exec.CommandContext(t.Context(), "go", "list", "-f", "{{if .GoFiles}}{{.ImportPath}}{{end}}", "./...").Output()
	if err != nil {
		t.Fatalf("go list: %v", err)
	}
	var packages []string
	for line := range strings.Lines(string(listed)) {
		p := strings.TrimSpace(line)
		if p != "" && !strings.Contains(p+"/", "/internal/") {
			packages = append(packages, p)
		}
	}
	if len(packages) == 0 {
		t.Fatal("go list finds no package outside internal/")
	}
	files, err := filepath.Glob(filepath.Join("internal", "second", "*.go"))
	if err != nil || len(files) == 0 {
		t.Fatalf("internal/second has no Go files: %v", err)
	}
	imported := map[string]bool{}
	for _, name := range files {
		f, err := parser.ParseFile(token.NewFileSet(), name, nil, parser.ImportsOnly)
		if err != nil {
			t.Fatal(err)
		}
		for _, s := range f.Imports {
			path, err := strconv.Unquote(s.Path.Value)
			if err != nil {
				t.Fatal(err)
			}
			imported[path] = true
		}
	}
	for _, p := range packages {
		if !imported[p] {
			t.Errorf("internal/second does not import %s", p)
		}
	}
	raw, err := os.ReadFile("Taskfile.yml")
	if err != nil {
		t.Fatal(err)
	}
	file := string(raw)
	if m := regexp.MustCompile(`deps: \[([^\]]*)\]`).FindStringSubmatch(taskBlock(t, file, "pre-commit-members")); m == nil || !slices.Contains(strings.Split(m[1], ", "), "second") {
		t.Errorf("pre-commit's members do not include second:\n%s", taskBlock(t, file, "pre-commit-members"))
	}
	if !strings.Contains(taskBlock(t, file, "second"), " ./internal/second/\n") {
		t.Errorf("second does not run internal/second's tests:\n%s", taskBlock(t, file, "second"))
	}
}

// TestThePromiseIndexGateRunsInPreCommit holds the gate on api/contract.txt in the commit tier:
// pre-commit's members include contract, and contract runs internal/contract's
// tests.
//
// What it costs when this fails: a commit drops a promise, or names a test that skips on a system
// it names, and nothing says so until a release.
func TestThePromiseIndexGateRunsInPreCommit(t *testing.T) {
	t.Parallel()
	raw, err := os.ReadFile("Taskfile.yml")
	if err != nil {
		t.Fatal(err)
	}
	file := string(raw)
	if m := regexp.MustCompile(`deps: \[([^\]]*)\]`).FindStringSubmatch(taskBlock(t, file, "pre-commit-members")); m == nil || !slices.Contains(strings.Split(m[1], ", "), "contract") {
		t.Errorf("pre-commit's members do not include contract:\n%s", taskBlock(t, file, "pre-commit-members"))
	}
	if !strings.Contains(taskBlock(t, file, "contract"), " ./internal/contract/\n") {
		t.Errorf("contract does not run internal/contract's tests:\n%s", taskBlock(t, file, "contract"))
	}
}

// TestTheAPIGateRunsInCIAndRelease fails when api, testkit's apigate, is not run by CI on a pull
// request and a member of the release tier: a removed name, or a Windows-only one not in
// api/systems.txt, would otherwise reach a tag with every other test green. pre-push no longer
// runs it: that tier is the leak tier alone.
func TestTheAPIGateRunsInCIAndRelease(t *testing.T) {
	t.Parallel()
	raw, err := os.ReadFile("Taskfile.yml")
	if err != nil {
		t.Fatal(err)
	}
	if release := taskBlock(t, string(raw), "release-members"); !strings.Contains(release, "\n      - api\n") {
		t.Errorf("release's members do not include api:\n%s", release)
	}
	ci, err := os.ReadFile(filepath.Join(".github", "workflows", "test.yml"))
	if err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(string(ci), "task --force api") {
		t.Errorf("CI's test workflow does not run api:\n%s", ci)
	}
}

// TestCIRunsOnAllThreeSystemsForAPullRequest holds .github/workflows/test.yml to one os matrix of
// Linux, Windows and macOS with no switch on the event: a pull request lands on a green run of all
// three, and the pre-push hook runs no test of its own. workflows_test.go holds the matrix's
// runners, by the README's Platforms. Two lines of the scope job alone read the event, once each:
// the checkout's if, which checks out only a pull request, and the EVENT its diff step reads, so a
// pull request that changes only the changelog runs no other job, and a dispatch, which has no
// pull request's diff, runs every job. Any other line that names the event, in scope or in any
// other job, fails.
//
// What it costs when this fails: a pull request lands with no run on macOS, or on a run of the
// push alone, where nothing but the leak tier ran before it.
func TestCIRunsOnAllThreeSystemsForAPullRequest(t *testing.T) {
	t.Parallel()
	raw, err := os.ReadFile(filepath.Join(".github", "workflows", "test.yml"))
	if err != nil {
		t.Fatal(err)
	}
	file := string(raw)
	if !strings.Contains(file, "\n  pull_request:\n") {
		t.Errorf("test.yml does not run on pull_request")
	}
	for _, runner := range []string{"ubuntu-latest", "windows-latest", "macos-latest"} {
		if !regexp.MustCompile(`(?m)^        os: \[[^\]]*\b` + regexp.QuoteMeta(runner) + `\b`).MatchString(file) {
			t.Errorf("test.yml's os matrix does not hold %s", runner)
		}
	}
	head, _, _ := strings.Cut(withoutComments(file), "\njobs:\n")
	texts := map[string]string{"its head": head}
	for name, job := range ciJobs(t) {
		texts["its job "+name] = job
	}
	// The scope job's two lines that read the event, each admitted once.
	admitted := map[string]int{
		"if: ${{ github.event_name == 'pull_request' }}": 1,
		"EVENT: ${{ github.event_name }}":                1,
	}
	for where, text := range texts {
		for line := range strings.Lines(text) {
			if !strings.Contains(line, "github.event_name") {
				continue
			}
			if code := strings.TrimSpace(line); where == "its job scope" && admitted[code] > 0 {
				admitted[code]--
				continue
			}
			t.Errorf("test.yml switches on the event in %s: %s", where, strings.TrimSpace(line))
		}
	}
}

// ciJobs returns each job of .github/workflows/test.yml by its name, its lines with every comment
// cut by withoutComments, workflowText's reader, so a word in a comment never passes for a setting,
// and a run block's lines are read whole.
func ciJobs(t *testing.T) map[string]string {
	t.Helper()
	raw, err := os.ReadFile(filepath.Join(".github", "workflows", "test.yml"))
	if err != nil {
		t.Fatal(err)
	}
	_, body, ok := strings.Cut(withoutComments(string(raw)), "\njobs:\n")
	if !ok {
		t.Fatal("test.yml has no jobs")
	}
	jobName := regexp.MustCompile(`^  ([a-z-]+):$`)
	jobs := map[string]string{}
	name := ""
	for line := range strings.Lines(body) {
		code := strings.TrimRight(line, " \n")
		switch m := jobName.FindStringSubmatch(code); {
		case strings.TrimSpace(code) == "":
		case m != nil:
			name = m[1]
		case !strings.HasPrefix(code, "    "):
			t.Fatalf("test.yml has a line under jobs that is in no job: %q", code)
		default:
			jobs[name] += code + "\n"
		}
	}
	return jobs
}

// TestCIRunsTheTestsAloneInOneMacOSJob holds test.yml to one job that names macOS, whose steps are
// the checkout, Go through setup-go-lib, the module download, go test with -race and its counts,
// and setup-go-lib's save of the cache, and nothing else but the two steps of Windows's second
// account, each on Windows alone:
// birdtable's org has a few macOS runners at once, shared by every repository, and only the
// tests need a Mac. The checks job reads darwin's build by GOOS on Linux.
//
// What it costs when this fails: a run holds a second macOS runner, or keeps its one on a check
// Linux runs as well, and the org's other pull requests queue behind it.
func TestCIRunsTheTestsAloneInOneMacOSJob(t *testing.T) {
	t.Parallel()
	jobs := ciJobs(t)
	var mac []string
	for name, job := range jobs {
		if strings.Contains(job, "macos") {
			mac = append(mac, name)
		}
	}
	if len(mac) != 1 {
		t.Fatalf("test.yml's jobs that name macOS are %q, and want one", mac)
	}
	_, steps, ok := strings.Cut(jobs[mac[0]], "\n    steps:\n")
	if !ok {
		t.Fatalf("test.yml's job %s has no steps", mac[0])
	}
	allowed := []string{
		"      - uses: actions/checkout@",
		"      - uses: birdtable/.github/.github/actions/setup-go-lib@",
		"      - uses: birdtable/.github/.github/actions/setup-go-lib/save@",
		"      - name: go mod download\n",
		"      - name: go test\n",
		"      - name: test counts\n",
		"      - name: make the second account\n        if: runner.os == 'Windows'\n",
		"      - name: delete the second account\n        if: always() && runner.os == 'Windows'\n",
	}
	race := false
	for step := range strings.SplitSeq(steps, "\n      - ") {
		step = "      - " + strings.TrimPrefix(step, "      - ")
		if !slices.ContainsFunc(allowed, func(a string) bool { return strings.HasPrefix(step, a) }) {
			t.Errorf("test.yml's macOS job %s runs a step that is not the tests':\n%s", mac[0], step)
		}
		if strings.HasPrefix(step, "      - name: go test\n") {
			race = strings.Contains(step, "go test -json $race ") && strings.Contains(step, "race=-race; why=\n")
		}
	}
	if !race {
		t.Errorf("test.yml's macOS job %s does not run go test with -race:\n%s", mac[0], steps)
	}
}

// TestCISkipsOnlyAPullRequestThatChangesTheChangelogAlone holds the scope job's diff step to its
// exact script, the comments aside: only a pull request whose merge commit changes files, every
// one of them CHANGELOG.md, under .changes/ or an image outside testdata/, sets code=false and so
// runs no job but scope and verdict. A dispatch, a diff git can't read, an empty diff and a grep
// that fails all run every job. The diff runs
// with --no-renames, so a rename names its old path too: git diff's default prints only the new
// one, and a code file renamed under .changes/ would read as a changelog change.
// The job's one output, code, is that step's own, so no constant can stand in for the filter.
// TestCIRunsOnAllThreeSystemsForAPullRequest admits the EVENT line this script reads, and this
// test holds what the script does with it.
//
// What it costs when this fails: a pull request that changes code lands on a run with no test, no
// lint and no gragas, because a wider filter called it a changelog change, and the run is green.
func TestCISkipsOnlyAPullRequestThatChangesTheChangelogAlone(t *testing.T) {
	t.Parallel()
	const want = `      - id: diff
        timeout-minutes: 2
        shell: bash
        env:
          EVENT: ${{ github.event_name }}
        run: |
          code=true
          if [ "$EVENT" = pull_request ]; then
            # The pull request's merge commit against its first parent, main: exactly what the
            # pull request changes. --no-renames names both sides of a rename, so a code file
            # moved under .changes/ still counts as code.
            files=$(git diff --no-renames --name-only HEAD^1 HEAD) || files=
            # Not code: the changelog, and an image by its extension, unless it is under
            # testdata/, where a test may read it. Each grep reads a here-string, not a pipe. Only
            # exit 1, no line matched, from both greps skips: a grep that fails exits 2 and leaves
            # code=true.
            other=0
            grep -qvE '^(CHANGELOG\.md|\.changes/.+|.+\.(svg|png|jpe?g|gif|webp))$' <<<"$files" ||
              other=$?
            fixture=0
            grep -qE '(^|/)testdata/' <<<"$files" || fixture=$?
            if [ -n "$files" ] && [ "$other" = 1 ] && [ "$fixture" = 1 ]; then
              code=false
            fi
          fi
          echo "changed files: ${files:-(not a pull request)}; code=$code"
          echo "code=$code" >> "$GITHUB_OUTPUT"
`
	scope := ciJobs(t)["scope"]
	if !strings.Contains(scope, "git diff --no-renames --name-only HEAD^1 HEAD") {
		t.Errorf("test.yml's scope job diffs the pull request without --no-renames, and a code "+
			"file renamed under .changes/ reads as a changelog change:\n%s", scope)
	}
	if n := strings.Count(scope, want); n != 1 {
		t.Errorf("test.yml's scope job holds its diff step's script %d times, and wants it once, "+
			"exactly:\n%s\nThe job:\n%s", n, want, scope)
	}
	const output = "    outputs:\n      code: ${{ steps.diff.outputs.code }}\n    steps:\n"
	if n := strings.Count(scope, "outputs"); !strings.Contains(scope, output) || n != 2 {
		t.Errorf("test.yml's scope job names outputs %d times, and wants one output, the diff "+
			"step's code, exactly:\n%s\nThe job:\n%s", n, output, scope)
	}
	if n := strings.Count(scope, "code=false"); n != 1 {
		t.Errorf("test.yml's scope job sets code=false %d times, and wants it once, in the "+
			"changelog filter:\n%s", n, scope)
	}
}

// TestCIScopesAPullRequestThatChangesCodeAsCodeHoweverManyFilesItChanges runs the scope job's diff
// step as the job does, with bash -e -o pipefail, its script read from test.yml as written, and a
// stand-in git that prints the pull request's files: one code path, then thousands of the
// changelog's, which wants code=true; and the changelog's alone, which wants code=false. The
// filter reads the list from a here-string, not a pipe: grep -q leaves at the first code path, a
// printf still writing a long list into the pipe dies on it, and pipefail turned that into "every
// file is the changelog's". Where git is Git for Windows', the step's bash is the bin/bash.exe
// beside it, as a workflow's shell: bash is on Windows.
//
// Images: docs/mark's five marks, alone or with the changelog, and an image of each kind outside
// testdata/ want code=false. An image beside a code path, an image under testdata/, a Go file
// named x.svg.go or docs/mark.go, and a Go or text file in docs/mark/ want code=true, and so do the
// marks when grep fails: a stand-in grep in front of the script exits 2 when GREP_FAILS is set.
//
// What it costs when this fails: a pull request that changes code and a long list of other files,
// as a corpus or a vendored tree does, lands on a run with no test, no lint and no gragas, and the
// run is green. A filter that reads any image as no code, or grep's exit 2 as "no code path",
// lands a code change the same way; one that reads no image as no code runs every job on a change
// of marks alone, and verdict waits on the slowest runner for a change no test reads.
func TestCIScopesAPullRequestThatChangesCodeAsCodeHoweverManyFilesItChanges(t *testing.T) {
	t.Parallel()
	raw, err := os.ReadFile(filepath.Join(".github", "workflows", "test.yml"))
	if err != nil {
		t.Fatal(err)
	}
	_, step, ok := strings.Cut(string(raw), "\n      - id: diff\n")
	_, run, ok2 := strings.Cut(step, "\n        run: |\n")
	if !ok || !ok2 {
		t.Fatal("test.yml's scope job has no diff step with a run: | script")
	}
	script := ""
	for line := range strings.Lines(run) {
		if strings.TrimSpace(line) != "" && !strings.HasPrefix(line, strings.Repeat(" ", 10)) {
			break
		}
		script += strings.TrimPrefix(line, strings.Repeat(" ", 10))
	}
	bash := "bash"
	if git, err := exec.LookPath("git"); err == nil {
		// Git for Windows' git.exe is in cmd\, bin\ or ucrt64\bin\ under its root.
		for d, i := filepath.Dir(git), 0; i < 3 && bash == "bash"; d, i = filepath.Dir(d), i+1 {
			b := filepath.Join(d, "bin", "bash.exe")
			if _, err := os.Stat(b); err == nil {
				bash = b
			}
		}
	}
	changelog := ""
	for i := range 5000 {
		changelog += fmt.Sprintf(".changes/unreleased/Changed-20261209-%05d-a-long-name.yaml\n", i)
	}
	marks := "docs/mark/go-socket-banner-dark.svg\ndocs/mark/go-socket-banner-light.svg\n" +
		"docs/mark/go-socket-dark.svg\ndocs/mark/go-socket-light.svg\ndocs/mark/go-socket-small.svg\n"
	for _, c := range []struct {
		name, files, want string
		grepFails         bool
	}{
		{"one code path and 5,000 of the changelog's", "cmd/kiosk/main.go\n" + changelog, "code=true\n", false},
		{"5,000 of the changelog's alone", changelog, "code=false\n", false},
		{"docs/mark's five marks", marks, "code=false\n", false},
		{"docs/mark's five marks and CHANGELOG.md", marks + "CHANGELOG.md\n", "code=false\n", false},
		{"an image of each kind outside testdata/", "a.svg\nb/c.png\nd.jpg\ne/f.jpeg\ng.gif\nh/i.webp\n", "code=false\n", false},
		{"an SVG and one code path", "docs/mark/go-socket-light.svg\ncmd/kiosk/main.go\n", "code=true\n", false},
		{"an image under testdata/", "kiosk/testdata/golden.png\n", "code=true\n", false},
		{"a Go file named x.svg.go", "x.svg.go\n", "code=true\n", false},
		{"a Go file named docs/mark.go", "docs/mark.go\n", "code=true\n", false},
		{"a Go file in docs/mark/", "docs/mark/x.go\n", "code=true\n", false},
		{"a text file in docs/mark/", "docs/mark/README.md\n", "code=true\n", false},
		{"docs/mark's five marks, with grep failing", marks, "code=true\n", true},
	} {
		dir := t.TempDir()
		files, output := filepath.Join(dir, "files"), filepath.Join(dir, "output")
		if err := os.WriteFile(files, []byte(c.files), 0o600); err != nil {
			t.Fatal(err)
		}
		stand := "git() { cat \"$FILES\"; }\n" +
			"grep() { if [ -n \"${GREP_FAILS-}\" ]; then return 2; fi; command grep \"$@\"; }\n"
		if err := os.WriteFile(filepath.Join(dir, "step.sh"), []byte(stand+script), 0o600); err != nil {
			t.Fatal(err)
		}
		cmd := exec.CommandContext(t.Context(), bash, "--noprofile", "--norc", "-e", "-o", "pipefail", "step.sh")
		cmd.Dir = dir
		cmd.Env = append(os.Environ(), "EVENT=pull_request", "FILES="+filepath.ToSlash(files),
			"GITHUB_OUTPUT="+filepath.ToSlash(output))
		if c.grepFails {
			cmd.Env = append(cmd.Env, "GREP_FAILS=1")
		}
		if out, err := cmd.CombinedOutput(); err != nil {
			t.Fatalf("test.yml's diff step, for %s: %v\n%.500s", c.name, err, out)
		}
		got, err := os.ReadFile(output)
		if err != nil {
			t.Fatal(err)
		}
		if string(got) != c.want {
			t.Errorf("test.yml's diff step, run as the job runs it, for a pull request of %s, "+
				"writes %q, and wants %q", c.name, got, c.want)
		}
	}
}

// TestCICancelsTheRunANewerPushSupersedes holds test.yml to one concurrency group per workflow
// and ref, which cancels the run still going: a push to a pull request's branch frees the macOS
// runner its older head held.
//
// What it costs when this fails: every push of a pull request holds a macOS runner until its run
// ends, and the org's few are spent on heads nobody will land.
func TestCICancelsTheRunANewerPushSupersedes(t *testing.T) {
	t.Parallel()
	raw, err := os.ReadFile(filepath.Join(".github", "workflows", "test.yml"))
	if err != nil {
		t.Fatal(err)
	}
	_, block, ok := strings.Cut(string(raw), "\nconcurrency:\n")
	if !ok {
		t.Fatal("test.yml has no concurrency group of its own")
	}
	if i := regexp.MustCompile(`\n[^ ]`).FindStringIndex(block); i != nil {
		block = block[:i[0]+1]
	}
	for _, want := range []string{
		"  group: ${{ github.workflow }}-${{ github.ref }}\n",
		"  cancel-in-progress: true\n",
	} {
		if !strings.Contains(block, want) {
			t.Errorf("test.yml's concurrency has no line %q:\n%s", want, block)
		}
	}
}

// TestCILinesAreUnder100Characters holds every line of test.yml under 100 characters, but a step
// that is a uses: line alone, an action at its full commit sha, which YAML can't break and the
// sha alone makes long.
//
// What it costs when this fails: a step's shell is read in a side-scrolled view, where a review
// misses what the end of a line does.
func TestCILinesAreUnder100Characters(t *testing.T) {
	t.Parallel()
	pinnedUses := regexp.MustCompile(`^      - uses: [A-Za-z0-9./_-]+@[0-9a-f]{40}$`)
	raw, err := os.ReadFile(filepath.Join(".github", "workflows", "test.yml"))
	if err != nil {
		t.Fatal(err)
	}
	n := 0
	for line := range strings.Lines(string(raw)) {
		n++
		if pinnedUses.MatchString(strings.TrimRight(line, "\r\n")) {
			continue
		}
		if w := len([]rune(strings.TrimRight(line, "\r\n"))); w >= 100 {
			t.Errorf("test.yml:%d is %d characters, and wants under 100", n, w)
		}
	}
}

// TestTheHooksTaskArmsTheClone holds the hooks task to hatch hook arm, the pinned hatch's, with a
// timeout that guards a hang, and the leak task, which pre-push runs on demand, to hatch leak with
// the names list's variable, as the hook's own leak has it. The hook itself is held by
// TestPrePushRunsTheArmedCheckAndTheArmedHatchWhateverTheRemote.
//
// What it costs when this fails: task hooks points the clone at a folder a branch can change, so a
// branch's own hook checks the branch's push; or the private-names list never reaches leak.
func TestTheHooksTaskArmsTheClone(t *testing.T) {
	t.Parallel()
	taskfile, err := os.ReadFile("Taskfile.yml")
	if err != nil {
		t.Fatal(err)
	}
	if hooks := taskBlock(t, string(taskfile), "hooks"); !strings.Contains(hooks, "\n      - cmd: '{{.HATCH}} hook arm'\n        timeout: 5m\n") {
		t.Errorf("the hooks task does not run the pinned hatch's hook arm, under a 5m timeout:\n%s", hooks)
	}
	if leak := taskBlock(t, string(taskfile), "leak"); !strings.Contains(leak, "{{.HATCH}} leak --names-list-env GRAGAS_NAMES_FILE") {
		t.Errorf("the leak task does not run hatch leak with the names list's variable:\n%s", leak)
	}
}

// TestAMemberThatBuildsOrDownloadsHasATimeoutThatGuardsAHang holds the timeout of each command of the
// release members that build a tool, download modules or build for a system (tidy, systems, lint, api,
// size, verify, gorelease, changelog) to 10 minutes or more, and test-release's and lint-release's to
// 20 minutes or more.
// A cold CI runner builds apidiff, gorelease and golangci-lint from nothing and downloads the module
// graph, and a timeout of 2 minutes there failed api by speed (the first release-tier run); the Mac's
// budget judges speed. test-release runs every race test again on a runner shared with every other
// member, and 10 minutes cut it short on macOS (release-tier run 46536882398). lint-release is lint
// with 20 minutes on each command, and release's members hold it and not lint: beside the race
// tests, lint's 10 minutes fell on hosted macOS with nothing hung (release-tier run 46593014979).
// CI's checks job runs lint, whose commands keep 10 minutes each; pre-push is the leak tier alone.
//
// It also holds each run of hatch tests to its own three limits, read from go-task's dry run of
// test and release, which runs nothing, and its task's one timeout:. test runs go test at 9m and
// hatch at 9m30s under its 10m, release-tests the same, and release's test-release 18m and 18m30s
// under its 20m: at 9m30s a cold hosted macOS runner was still building the module for each system
// in the tests that run hatch, with nothing hung (release-tier run 46587347625). In each, go test's
// limit is under hatch's and hatch's under the task's, so a hang is reported by go test, with every
// goroutine's stack, before either kills the run.
//
// What it costs when this fails: the release tier fails a member on a cold runner for being slow, and
// a tag waits on a rerun, with nothing hung; a push waits 20 minutes on a hang; or hatch kills a hung
// run before go test names the test.
func TestAMemberThatBuildsOrDownloadsHasATimeoutThatGuardsAHang(t *testing.T) {
	t.Parallel()
	raw, err := os.ReadFile("Taskfile.yml")
	if err != nil {
		t.Fatal(err)
	}
	minutes := regexp.MustCompile(`timeout: (\d+)m`)
	for _, row := range []struct {
		task  string
		least int
	}{
		{"tidy", 10}, {"systems", 10}, {"lint", 10}, {"api", 10}, {"size", 10}, {"verify", 10}, {"gorelease", 10}, {"changelog", 10},
		{"test-release", 20}, {"lint-release", 20},
	} {
		block := taskBlock(t, string(raw), row.task)
		found := minutes.FindAllStringSubmatch(block, -1)
		if len(found) == 0 {
			t.Errorf("%s has no timeout in minutes", row.task)
		}
		for _, m := range found {
			if n, _ := strconv.Atoi(m[1]); n < row.least {
				t.Errorf("%s has a timeout of %d minutes, and want %d or more: it guards a hang, not speed", row.task, n, row.least)
			}
		}
	}

	for _, c := range []struct {
		task  string
		limit string
	}{{"lint", "10"}, {"lint-release", "20"}} {
		var limits []string
		for _, m := range minutes.FindAllStringSubmatch(taskBlock(t, string(raw), c.task), -1) {
			limits = append(limits, m[1]+"m")
		}
		if !slices.Equal(limits, []string{c.limit + "m", c.limit + "m"}) {
			t.Errorf("%s's commands have the timeouts %v, and want two, each %sm", c.task, limits, c.limit)
		}
	}
	if ci, err := os.ReadFile(filepath.Join(".github", "workflows", "test.yml")); err != nil {
		t.Error(err)
	} else if !strings.Contains(string(ci), "task --force lint\n") || strings.Contains(string(ci), "lint-release") {
		t.Errorf("CI's test workflow runs lint-release, or not lint:\n%s", ci)
	}
	if release := taskBlock(t, string(raw), "release-members"); !strings.Contains(release, "\n      - lint-release\n") || strings.Contains(release, "\n      - lint\n") {
		t.Errorf("release's members hold lint, or not lint-release:\n%s", release)
	}

	cmd := toolTask(t.Context(), "--dry", "test", "release", "VERSION=v0.1.1")
	isolate(cmd)
	out, err := toolOutput(cmd)
	if err != nil {
		t.Fatalf("task --dry test release: %v:\n%s", err, out)
	}
	text := strings.ReplaceAll(string(out), "\r\n", "\n")
	// Each command go-task prints starts with its task's name; a script's lines follow it.
	starts := regexp.MustCompile(`(?m)^task: \[([a-z-]+)\] `).FindAllStringSubmatchIndex(text, -1)
	hatchLimit := regexp.MustCompile(`hatch tests --timeout (\S+) `)
	goLimit := regexp.MustCompile(` -timeout=(\S+) `)
	runs := map[string][][2]string{} // each task's runs of hatch tests: go test's -timeout and hatch's --timeout
	for i, s := range starts {
		end := len(text)
		if i+1 < len(starts) {
			end = starts[i+1][0]
		}
		for line := range strings.Lines(text[s[0]:end]) {
			if !strings.Contains(line, "hatch tests --timeout") {
				continue
			}
			h, g := hatchLimit.FindStringSubmatch(line), goLimit.FindStringSubmatch(line)
			if h == nil || g == nil {
				t.Fatalf("task %s runs hatch tests with no --timeout or no -timeout= the test reads: %s", text[s[2]:s[3]], line)
			}
			runs[text[s[2]:s[3]]] = append(runs[text[s[2]:s[3]]], [2]string{g[1], h[1]})
		}
	}
	for _, c := range []struct{ task, goT, hatchT, taskT string }{
		{"test", "9m", "9m30s", "10m"},
		{"release-tests", "9m", "9m30s", "10m"},
		{"test-release", "18m", "18m30s", "20m"},
	} {
		got := runs[c.task]
		if len(got) != 1 {
			t.Errorf("task --dry test release runs hatch tests %d times in %s, and want once:\n%s", len(got), c.task, out)
			continue
		}
		found := minutes.FindAllStringSubmatch(taskBlock(t, string(raw), c.task), -1)
		if len(found) != 1 {
			t.Errorf("%s has %d timeouts in minutes, and want one, over its run of hatch tests", c.task, len(found))
			continue
		}
		have := [3]string{got[0][0], got[0][1], found[0][1] + "m"}
		if want := [3]string{c.goT, c.hatchT, c.taskT}; have != want {
			t.Errorf("%s runs go test with -timeout=%s, hatch with --timeout %s and has the timeout: %s, and want %s, %s and %s, each under the next", c.task, have[0], have[1], have[2], want[0], want[1], want[2])
		}
	}
}
