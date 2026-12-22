package gosocket_test

import (
	"go/ast"
	"go/parser"
	"go/token"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

// secondAccountFiles is the files of peer's tests of a second account, in order: the package's
// own, and its external tests', which dial the second account's pipe through dial and have the
// second account dial listen's.
func secondAccountFiles() []string {
	return []string{
		filepath.Join("peer", "secondaccount_windows_test.go"),
		filepath.Join("peer", "secondaccount_dial_windows_test.go"),
		filepath.Join("peer", "secondaccount_listen_windows_test.go"),
	}
}

// secondAccountNames is the names of peer's tests of a second account: every Test function of
// secondAccountFiles, read from their source, in their order.
func secondAccountNames(t *testing.T) []string {
	t.Helper()
	var names []string
	for _, file := range secondAccountFiles() {
		f, err := parser.ParseFile(token.NewFileSet(), file, nil, parser.SkipObjectResolution)
		if err != nil {
			t.Fatal(err)
		}
		for _, d := range f.Decls {
			if fn, ok := d.(*ast.FuncDecl); ok && fn.Recv == nil && strings.HasPrefix(fn.Name.Name, "Test") {
				names = append(names, fn.Name.Name)
			}
		}
	}
	return names
}

// leftOutLine is the line the test task prints where it leaves peer's tests of a second account
// out, before the names it leaves out.
const leftOutLine = "test: no second account here (TESTENV_OTHER_ACCOUNT is unset), so peer's tests that run as one are left out by name: "

// refusedLine starts the line the test task prints where TESTENV_OTHER_ACCOUNT is unset under
// GitHub Actions, and ends red.
const refusedLine = "test: TESTENV_OTHER_ACCOUNT is unset under GitHub Actions"

// TestTheSecondAccountTestsAreLeftOutOffCIAlone runs test, as Taskfile.yml has it, in a module of
// its own (as TestATestMemberIsJudgedByHatchTests does) whose tests are one that passes and one
// that fails under each name of peer's tests of a second account, which the Taskfile's list holds,
// read from secondAccountFiles. On Windows, with TESTENV_OTHER_ACCOUNT unset and
// no GitHub Actions, the task leaves the named tests out, says so with leftOutLine and the names,
// and passes; under GitHub Actions (GITHUB_ACTIONS=true) it is red with refusedLine before any test
// runs, and with TESTENV_OTHER_ACCOUNT set it runs them, red here. On any other system, where the
// tests do not build, it leaves nothing out, so the named tests run and are red in each case.
//
// What it costs when this fails: a CI job on Windows whose second account was never made passes
// with the second account's tests left out, so no Windows job proves them; a machine with no second
// account cannot run the tier; or a test renamed leaves its old name in the list and runs red on
// every machine with no second account.
func TestTheSecondAccountTestsAreLeftOutOffCIAlone(t *testing.T) {
	t.Parallel()
	names := secondAccountNames(t)
	if len(names) != 6 {
		t.Fatalf("peer's files of a second account have the tests %q, and want the six of a second account", names)
	}
	taskfile, err := os.ReadFile("Taskfile.yml")
	if err != nil {
		t.Fatal(err)
	}
	listed := "-other '" + strings.Join(names, "|") + "'"
	if strings.Count(string(taskfile), listed) != 1 {
		t.Fatalf("Taskfile.yml does not list peer's tests of a second account once, as %s", listed)
	}
	bin := taskBin(t)
	gomod, err := os.ReadFile("go.mod")
	if err != nil {
		t.Fatal(err)
	}
	goLine, _, _ := strings.Cut(string(gomod)[strings.Index(string(gomod), "\ngo ")+1:], "\n")
	tests := "func TestPress(t *testing.T) { t.Log(\"warm\") }\n"
	for _, n := range names {
		tests += "func " + n + "(t *testing.T) { t.Fatal(\"no second account\") }\n"
	}
	for _, c := range []struct {
		name string
		env  []string
		// green is whether the run passes, and leftOut whether it says it left the tests out;
		// refused whether it is red under GitHub Actions before any test runs.
		green, leftOut, refused bool
	}{
		{"no second account, off CI", nil, secondAccountTestsLeftOut, secondAccountTestsLeftOut, false},
		{"no second account, under GitHub Actions", []string{"GITHUB_ACTIONS=true"}, false, false, secondAccountTestsLeftOut},
		{"a second account", []string{"TESTENV_OTHER_ACCOUNT=kiosk"}, false, false, false},
	} {
		t.Run(c.name, func(t *testing.T) {
			t.Parallel()
			dir := t.TempDir()
			for _, name := range []string{
				"Taskfile.yml",
				filepath.Join("tools", "hatch.mod"),
				filepath.Join("tools", "hatch.sum"),
				filepath.Join("internal", "cmd", "testexec", "main.go"),
				filepath.Join("internal", "cmd", "testexec", "run.go"),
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
				"k_test.go": "package kiosk\n\nimport \"testing\"\n\n" + tests,
			} {
				if err := os.WriteFile(filepath.Join(dir, name), []byte(text), 0o600); err != nil {
					t.Fatal(err)
				}
			}
			cmd := goTask(t, bin, "--silent", "test")
			cmd.Dir = dir
			isolate(cmd)
			var env []string
			for _, kv := range quickExit(cmd.Env) {
				if k, _, _ := strings.Cut(kv, "="); !strings.EqualFold(k, "GITHUB_ACTIONS") && !strings.HasPrefix(strings.ToUpper(k), "TESTENV_OTHER_ACCOUNT") {
					env = append(env, kv)
				}
			}
			cmd.Env = append(env, c.env...)
			out, err := cmd.CombinedOutput()
			if said := strings.Contains(string(out), leftOutLine+strings.Join(names, "|")+"\n"); said != c.leftOut {
				t.Errorf("task test says it left the second account's tests out: %v, and want %v:\n%s", said, c.leftOut, out)
			}
			switch {
			case c.green:
				if err != nil {
					t.Errorf("task test: %v, and want a pass:\n%s", err, out)
				}
			case c.refused:
				if err == nil || !strings.Contains(string(out), refusedLine) || strings.Contains(string(out), "hatch tests") {
					t.Errorf("task test: %v, and want it red with %q before any test runs:\n%s", err, refusedLine, out)
				}
			default:
				if err == nil || strings.Contains(string(out), refusedLine) || !strings.Contains(string(out), ": red, tests failed") {
					t.Errorf("task test: %v, and want the second account's tests run and red:\n%s", err, out)
				}
			}
		})
	}
}
