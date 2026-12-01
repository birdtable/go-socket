package main

import (
	"bytes"
	"fmt"
	"os"
	"path/filepath"
	"regexp"
	"strings"
	"testing"
)

// ev is one line of a go test -json stream, for the streams the tests write.
func ev(action, pkg, test, output string) string {
	line := fmt.Sprintf(`{"Time":"2026-12-01T05:00:00Z","Action":%q,"Package":%q`, action, pkg)
	if test != "" {
		line += fmt.Sprintf(`,"Test":%q`, test)
	}
	if action == "output" {
		line += fmt.Sprintf(`,"Output":%q`, output+"\n")
	}
	return line + "}"
}

// lines joins a stream's lines.
func lines(l ...string) string { return strings.Join(l, "\n") + "\n" }

// TestItNamesWhatMadeTheRunRed holds testred's report of each kind of red stream: a failed
// test, with its message, and not its parent, nor a test that passed; a test that never ended, as
// a run cut short leaves it, with its panic's line though its output is long; a package that
// failed with no test of its, as TestMain's exit leaves it; a package that never ended; a failed
// build; the lines that are not JSON, hatch's verdict aside; and a stream that names none of
// these, which says so.
//
// What it costs when this fails: a red release-tier job names no test, as windows-11-arm's and
// macos-latest's did in go-socket's run 46583124322, and the red is read again on a rerun.
func TestItNamesWhatMadeTheRunRed(t *testing.T) {
	t.Parallel()
	const p = "example.invalid/kiosk"
	long := []string{ev("run", p, "TestHangs", ""), ev("output", p, "TestHangs", "panic: test timed out after 9m0s")}
	for i := range 40 {
		long = append(long, ev("output", p, "TestHangs", fmt.Sprintf("frame %d", i)))
	}
	for _, c := range []struct {
		name, stream string
		want         []string
		not          []string
	}{
		{
			"a failed subtest, its parent and a pass",
			lines(
				ev("start", p, "", ""),
				ev("run", p, "TestPasses", ""), ev("pass", p, "TestPasses", ""),
				ev("run", p, "TestParent", ""), ev("run", p, "TestParent/fails", ""),
				ev("output", p, "TestParent/fails", "    k_test.go:9: the fuser is cold"),
				ev("fail", p, "TestParent/fails", ""), ev("fail", p, "TestParent", ""),
				ev("output", p, "", "FAIL"), ev("fail", p, "", ""),
				"hatch tests: 1 passed, 1 failed, 0 skipped: red, tests failed",
			),
			[]string{`(?m)^testred: FAIL example\.invalid/kiosk TestParent/fails\n        k_test\.go:9: the fuser is cold\n`},
			[]string{`TestPasses`, `FAIL example\.invalid/kiosk TestParent\n`, `, the package`, `not go test's JSON`, `names no`},
		},
		{
			"a test that never ended, its output long",
			lines(long...),
			[]string{
				`(?m)^testred: NO END example\.invalid/kiosk TestHangs: it started and never ended\n    panic: test timed out after 9m0s\n`,
				`(?m)^    frame 8\n    \(11 lines left out\)\n    frame 20\n`,
				`(?m)^    frame 39\n\z`,
			},
			[]string{`frame 19\n`, `, the package`},
		},
		{
			"a package that failed with no test of its",
			lines(ev("start", p, "", ""), ev("output", p, "", "TestMain exited 1"), ev("fail", p, "", "")),
			[]string{`(?m)^testred: FAIL example\.invalid/kiosk, the package, with no test of its failed\n    TestMain exited 1\n`},
			nil,
		},
		{
			"a package that never ended",
			lines(ev("start", p, "", ""), ev("run", p, "TestPasses", ""), ev("pass", p, "TestPasses", "")),
			[]string{`(?m)^testred: NO END example\.invalid/kiosk, the package: it started and never ended\n`},
			[]string{`TestPasses`},
		},
		{
			"a failed build",
			lines(
				`{"ImportPath":"example.invalid/kiosk [example.invalid/kiosk.test]","Action":"build-output","Output":"k_test.go:3:1: syntax error\n"}`,
				`{"ImportPath":"example.invalid/kiosk [example.invalid/kiosk.test]","Action":"build-fail"}`,
			),
			[]string{`(?m)^testred: BUILD FAIL example\.invalid/kiosk \[example\.invalid/kiosk\.test\]\n    k_test\.go:3:1: syntax error\n`},
			nil,
		},
		{
			"lines that are not JSON",
			lines("a line no JSON reader takes", ev("start", p, "", ""), ev("pass", p, "", ""), "hatch tests: red, timed out after 9m30s"),
			[]string{`(?m)^testred: 1 lines of the stream are not go test's JSON\n    a line no JSON reader takes\n`, `(?m)^testred: the stream names no failed test`},
			[]string{`hatch tests:`},
		},
		{
			"a test run again that passed",
			lines(ev("start", p, "", ""), ev("run", p, "TestTwice", ""), ev("fail", p, "TestTwice", ""), ev("run", p, "TestTwice", ""), ev("pass", p, "TestTwice", ""), ev("pass", p, "", "")),
			[]string{`(?m)^testred: the stream names no failed test, no test that never ended, no failed package and no failed build\n\z`},
			[]string{`TestTwice`},
		},
	} {
		t.Run(c.name, func(t *testing.T) {
			t.Parallel()
			file := filepath.Join(t.TempDir(), "run.out")
			if err := os.WriteFile(file, []byte(c.stream), 0o600); err != nil {
				t.Fatal(err)
			}
			var out, errOut bytes.Buffer
			if code := run([]string{file}, &out, &errOut); code != 0 {
				t.Fatalf("testred exited %d, and wants 0: %s", code, errOut.String())
			}
			for _, w := range c.want {
				if !regexp.MustCompile(w).MatchString(out.String()) {
					t.Errorf("testred does not say %s:\n%s", w, out.String())
				}
			}
			for _, n := range c.not {
				if regexp.MustCompile(n).MatchString(out.String()) {
					t.Errorf("testred says %s, and should not:\n%s", n, out.String())
				}
			}
		})
	}
}

// TestItRefusesNoStream holds testred's exit on a file it cannot read and on a wrong call: 2,
// with a line on stderr, so the member's red run says the reader failed.
//
// What it costs when this fails: a red run whose json is missing says nothing of it.
func TestItRefusesNoStream(t *testing.T) {
	t.Parallel()
	for _, args := range [][]string{nil, {filepath.Join(t.TempDir(), "none.out")}, {"a", "b"}} {
		var out, errOut bytes.Buffer
		if code := run(args, &out, &errOut); code != 2 || errOut.Len() == 0 || out.Len() != 0 {
			t.Errorf("testred %q: exit %d, stderr %q, stdout %q; wants 2, a line on stderr and nothing on stdout", args, code, errOut.String(), out.String())
		}
	}
}
