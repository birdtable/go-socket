package main

import (
	"errors"
	"fmt"
	"io/fs"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"time"
)

// testRun is one run of the race tests: the tier's choices, as the test task's flags give them.
type testRun struct {
	tier   string // test or release
	goos   string // the system go-task runs on
	flags  string // go test's flags the tier adds, space-separated
	skip   string // go test's -skip
	gorace string // the race detector's option the tier adds to GORACE, or empty
	other  string // peer's tests of a second account, as a pattern of alternatives
}

// test runs the race tests with the program after --, hatch tests and its arguments, the package
// pattern last: the tier's flags and skip are added before the pattern, and -exec with
// internal/cmd/testexec in release and on Windows. hatch's stdout and stderr go to files in
// build/, named by the gate's pid and the time; a green prints both and removes them, a red
// keeps them, says what made it red and names them.
func (g gate) test(args []string) int {
	set := g.flags("test")
	var t testRun
	set.StringVar(&t.tier, "tier", "", "test or release")
	set.StringVar(&t.goos, "os", "", "the system go-task runs on")
	set.StringVar(&t.flags, "flags", "", "go test's flags the tier adds")
	set.StringVar(&t.skip, "skip", "", "go test's -skip")
	set.StringVar(&t.gorace, "gorace", "", "the option the tier adds to GORACE")
	set.StringVar(&t.other, "other", "", "peer's tests of a second account")
	if set.Parse(args) != nil {
		return 2
	}
	prog, ok := g.program("test", set)
	if !ok {
		return 2
	}
	if t.tier != "test" && t.tier != "release" {
		fmt.Fprintf(g.stderr, "test: TIER is '%s', and wants test or release\n", t.tier)
		return 1
	}
	g.without("test", prog)
	skip, ok := g.secondAccount(t)
	if !ok {
		return 1
	}
	run, err := g.runPath()
	if err != nil {
		fmt.Fprintf(g.stderr, "test: %v\n", err)
		return 1
	}
	var exec []string
	exits := ""
	through := t.tier == "release" || t.goos == "windows"
	if through {
		bin, err := g.buildTestexec(run, t.goos)
		if err != nil {
			return g.code("test", err)
		}
		exec = []string{"-exec", "'" + bin + "'"}
		exits = ", each test binary's start and end in " + run + ".exits"
		defer g.removeTestexec(bin)
	}
	argv := testArgs(prog, exec, strings.Fields(t.flags), skip)
	return g.hatchTests(run, argv, gorace(g.getenv("GORACE"), t.gorace), exits)
}

// without says, under step's name, that the run has no race detector, where argv has no -race:
// go-task's RACE is empty where go list -race says Go has none for the system.
func (g gate) without(step string, argv []string) {
	if slices.Contains(argv, "-race") {
		return
	}
	out, err := g.output("go", "env", "GOOS", "GOARCH")
	system := strings.Join(strings.Fields(out), "/")
	if err != nil {
		system = fmt.Sprintf("this system (go env: %v)", err)
	}
	fmt.Fprintf(g.stdout, "%s: without -race: Go has no race detector for %s, as go list -race says\n", step, system)
}

// secondAccount is the skip for t: its own, or, on Windows with no second account named
// (TESTENV_OTHER_ACCOUNT unset), with peer's tests that run as one left out by name, saying so.
// Under GitHub Actions, where every Windows job makes the account, it says so and is false.
func (g gate) secondAccount(t testRun) (string, bool) {
	if t.goos != "windows" || g.getenv("TESTENV_OTHER_ACCOUNT") != "" {
		return t.skip, true
	}
	if g.getenv("GITHUB_ACTIONS") == "true" {
		fmt.Fprintln(g.stderr, "test: TESTENV_OTHER_ACCOUNT is unset under GitHub Actions, where every Windows job makes the second account that peer's tests of one run as; none is left out there")
		return "", false
	}
	fmt.Fprintf(g.stdout, "test: no second account here (TESTENV_OTHER_ACCOUNT is unset), so peer's tests that run as one are left out by name: %s\n", t.other)
	return t.skip + "|^(" + t.other + ")$", true
}

// gorace is GORACE with the tier's option after the caller's own, or the caller's alone where the
// tier adds none.
func gorace(caller, tier string) string {
	if tier == "" || caller == "" {
		return caller + tier
	}
	return caller + " " + tier
}

// testArgs is prog with go test's -exec, the tier's flags and its skip added: -exec and the flags
// before go test's -timeout, as hatch passes go test its own arguments after -race, and the skip
// before the package pattern, prog's last.
func testArgs(prog, exec, flags []string, skip string) []string {
	at := slices.IndexFunc(prog, func(a string) bool { return strings.HasPrefix(a, "-timeout=") })
	if at < 0 {
		at = len(prog) - 1
	}
	return slices.Concat(prog[:at], exec, flags, prog[at:len(prog)-1], []string{"-skip", skip}, prog[len(prog)-1:])
}

// runPath is the path, in slashes, that names the run's files in build/, made where it is not
// there: build/test-<pid>-<time>, so two runs never share a file.
func (g gate) runPath() (string, error) {
	dir, err := filepath.Abs("build")
	if err != nil {
		return "", err
	}
	if err := os.MkdirAll(dir, 0o750); err != nil {
		return "", err
	}
	name := fmt.Sprintf("test-%d-%s", os.Getpid(), time.Now().Format("20060102T150405.000000000"))
	return filepath.ToSlash(filepath.Join(dir, name)), nil
}

// buildTestexec builds internal/cmd/testexec beside the run's files, for goos, and is its path.
func (g gate) buildTestexec(run, goos string) (string, error) {
	bin := run + ".testexec"
	if goos == "windows" {
		bin += ".exe"
	}
	return bin, g.command([]string{"CGO_ENABLED=0"}, "go", "build", "-o", bin, "./internal/cmd/testexec").Run()
}

// removeTestexec removes the testexec at bin, and says so where it is still there.
func (g gate) removeTestexec(bin string) {
	if err := os.Remove(bin); err != nil && !errors.Is(err, fs.ErrNotExist) {
		fmt.Fprintf(g.stderr, "test: %s is still there after rm -f (%v); on Windows something may hold it open\n", bin, err)
	}
}

// show prints the file at path to the gate's stdout, saying on its stderr where it cannot.
func (g gate) show(path string) {
	if err := cat(g.stdout, path); err != nil {
		fmt.Fprintf(g.stderr, "test: %v\n", err)
	}
}

// hatchTests runs hatch tests as argv, cgo on and GORACE race where it is set, its stdout to
// run.out and its stderr to run.err, and judges what it left: exits names the testexec file in
// the red line, or is empty.
func (g gate) hatchTests(run string, argv []string, race, exits string) int {
	env := []string{"CGO_ENABLED=1", "GO_SOCKET_TEST_EXITS=" + run + ".exits"}
	if race != "" {
		env = append(env, "GORACE="+race)
	}
	code := g.toFiles(run, env, argv)
	if code < 0 {
		return 1
	}
	g.show(run + ".err")
	if code != 0 {
		return g.red(run, code, exits)
	}
	g.show(run + ".out")
	for _, ext := range []string{".out", ".err", ".exits"} {
		if err := os.Remove(run + ext); err != nil && !errors.Is(err, fs.ErrNotExist) {
			fmt.Fprintf(g.stderr, "test: %v\n", err)
		}
	}
	return 0
}

// toFiles runs argv with env added, its stdout to run.out and its stderr to run.err, and is its
// exit code, or -1, saying why, where the files could not be made or closed.
func (g gate) toFiles(run string, env, argv []string) int {
	out, err := os.Create(run + ".out")
	if err != nil {
		fmt.Fprintf(g.stderr, "test: %v\n", err)
		return -1
	}
	errs, err := os.Create(run + ".err")
	if err != nil {
		fmt.Fprintf(g.stderr, "test: %v\n", errors.Join(err, out.Close()))
		return -1
	}
	cmd := g.command(env, argv...)
	cmd.Stdout, cmd.Stderr = out, errs
	code := g.code("test", cmd.Run())
	if err := errors.Join(out.Close(), errs.Close()); err != nil {
		fmt.Fprintf(g.stderr, "test: %v\n", err)
		return -1
	}
	return code
}

// red says what made the run red, by name, from what it kept: internal/cmd/testred's read of the
// json, each test binary's start and end where testexec wrote them, hatch's verdict, and where
// each file is.
func (g gate) red(run string, code int, exits string) int {
	testred := g.command([]string{"CGO_ENABLED=0"}, "go", "run", "./internal/cmd/testred", run+".out")
	if testred.Run() != nil {
		fmt.Fprintf(g.stderr, "test: internal/cmd/testred could not read %s.out\n", run)
	}
	if b, err := os.ReadFile(run + ".exits"); err == nil && len(b) > 0 {
		fmt.Fprintf(g.stdout, "test: each test binary's start and end, from %s.exits:\n", run)
		fmt.Fprint(g.stdout, string(b))
	}
	out, err := os.ReadFile(run + ".out")
	if err != nil {
		fmt.Fprintf(g.stderr, "test: %v\n", err)
	}
	if last := lastLine(out); last != "" {
		fmt.Fprintln(g.stdout, last)
	}
	kept := "empty"
	if len(out) > 0 {
		kept = "kept"
	}
	fmt.Fprintf(g.stdout, "test: hatch tests exited %d; go test's json and the verdict are %s in %s.out, the stderr in %s.err%s\n", code, kept, run, run, exits)
	return code
}

// lastLine is b's last line, as tail -n 1 prints it, less its newline.
func lastLine(b []byte) string {
	s := strings.TrimSuffix(string(b), "\n")
	return s[strings.LastIndexByte(s, '\n')+1:]
}

// hatch runs the program after --, hatch tests and its arguments, cgo on, saying under -name's
// name where it runs without -race, and is its exit code.
func (g gate) hatch(args []string) int {
	set := g.flags("hatch")
	name := set.String("name", "hatch", "the task's name, for the line it says")
	if set.Parse(args) != nil {
		return 2
	}
	prog, ok := g.program("hatch", set)
	if !ok {
		return 2
	}
	g.without(*name, prog)
	return g.code(*name, g.command([]string{"CGO_ENABLED=1"}, prog...).Run())
}
