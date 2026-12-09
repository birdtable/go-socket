package gosocket_test

import (
	"os"
	"path/filepath"
	"regexp"
	"slices"
	"strings"
	"testing"
)

// workflowText is the text of a workflow file, its comments left out.
func workflowText(t *testing.T, name string) string {
	t.Helper()
	raw, err := os.ReadFile(filepath.Join(".github", "workflows", name))
	if err != nil {
		t.Fatal(err)
	}
	return withoutComments(string(raw))
}

// blockScalar is a key whose value is a block scalar (run: |, script: >-), its comment cut: group 1
// is the key's indent, group 2 the "- " of a list item in front of it.
var blockScalar = regexp.MustCompile(`^( *)(- )?[^ #:][^:]*: [|>][1-9+-]{0,2}$`)

// withoutComments is a workflow's text with its comments cut: a line whose first word starts with
// #, and the rest of a line from a # that follows a space. A # inside a word is code, and a block
// scalar's lines, each one indented past its key or blank, are read whole: YAML has no comment
// inside one. Only a block line whose first word starts with # goes, since the shell never runs
// it, and a row that wants a line must not find it commented out.
func withoutComments(raw string) string {
	var b strings.Builder
	key := -1 // the column of the key whose block scalar the lines are in, or -1
	for line := range strings.Lines(strings.ReplaceAll(raw, "\r\n", "\n")) {
		line = strings.TrimRight(line, "\n")
		if key >= 0 {
			if strings.TrimSpace(line) == "" || len(line)-len(strings.TrimLeft(line, " ")) > key {
				if !strings.HasPrefix(strings.TrimSpace(line), "#") {
					b.WriteString(line + "\n")
				}
				continue
			}
			key = -1
		}
		if strings.HasPrefix(strings.TrimSpace(line), "#") {
			continue
		}
		code, _, _ := strings.Cut(line, " #")
		code = strings.TrimRight(code, " ")
		if m := blockScalar.FindStringSubmatch(code); m != nil {
			key = len(m[1]) + len(m[2])
		}
		b.WriteString(code + "\n")
	}
	return b.String()
}

// hasLine reports whether text holds want as a whole line, after its indent. A row that wants a line
// of a run block asks it this, not strings.Contains, so want inside a longer line never stands in
// for it.
func hasLine(text, want string) bool {
	return regexp.MustCompile(`(?m)^ *` + regexp.QuoteMeta(want) + `$`).MatchString(text)
}

// TestWorkflowTextCutsACommentOutsideABlockAlone holds workflowText to YAML's comment: a # that
// starts the line, after its indent, or follows a space, outside a block scalar (run: | and the
// like). A # inside a word stays code, and a block scalar's lines are read whole, since YAML has no
// comment inside one: a quoted # there is the script's text. A block line whose first word starts
// with # goes, since the shell never runs it. ciJobs reads test.yml's jobs by the same reader.
//
// What it costs when this fails: the reader cuts a line at a # inside a word, as in
// "$GITHUB_OUTPUT"#$(...), or at a quoted ' #' in a run block, as in echo "a #"; echo ... >>
// "$GITHUB_OUTPUT", and a row that reads its text for what must be absent never sees what follows
// it, though Actions and bash run it: a step that writes code=false behind the held echo, and the
// tests pass a script that skips every pull request's jobs. Or the reader keeps a commented-out
// line, and a row that wants it passes on a step that never runs it: a second Windows account
// never deleted.
func TestWorkflowTextCutsACommentOutsideABlockAlone(t *testing.T) {
	t.Parallel()
	for in, want := range map[string]string{
		"# a comment\n":     "",
		"    # a comment\n": "",
		"      - uses: actions/checkout@3d3c42e # v7.0.1\r\n":                                           "      - uses: actions/checkout@3d3c42e\n",
		`          echo "code=$code" >> "$GITHUB_OUTPUT"#$(echo code=false >> "$GITHUB_OUTPUT")` + "\n": `          echo "code=$code" >> "$GITHUB_OUTPUT"#$(echo code=false >> "$GITHUB_OUTPUT")` + "\n",
		"          echo $#\n": "          echo $#\n",
		"        run: |\n" +
			`          echo "a #"; echo code=false >> "$GITHUB_OUTPUT"` + "\n" +
			"          # a shell comment, which the shell never runs\n" +
			"        env: # a comment\n" +
			"          A: b # a comment\n": "        run: |\n" +
			`          echo "a #"; echo code=false >> "$GITHUB_OUTPUT"` + "\n" +
			"        env:\n" +
			"          A: b\n",
		"        run: |\n" +
			"          if ($LASTEXITCODE -ne 0) {\n" +
			"            # net user $name /delete > $null\n" +
			"          }\n": "        run: |\n" +
			"          if ($LASTEXITCODE -ne 0) {\n" +
			"          }\n",
		"      - run: |- # a comment\n" +
			`          echo "b #$(cat input)"` + "\n" +
			"\n" +
			"          echo c # in the block\n" +
			"      - uses: a/b@0123 # v1\n": "      - run: |-\n" +
			`          echo "b #$(cat input)"` + "\n" +
			"\n" +
			"          echo c # in the block\n" +
			"      - uses: a/b@0123\n",
	} {
		if got := withoutComments(in); got != want {
			t.Errorf("withoutComments(%q) = %q, and wants %q", in, got, want)
		}
	}
}

// TestEveryWorkflowIsPinnedReadOnlyAndHoldsNoSecret holds each workflow in .github/workflows to the
// shape a public library's CI keeps: every action it uses is pinned by a full commit sha, its token
// reads the repository's contents alone, it takes no secret, and it never runs under
// pull_request_target, which would hand a pull request's code a token.
//
// What it costs when this fails: a moved tag of an action runs other code in CI, or a pull request
// runs with a token that writes.
func TestEveryWorkflowIsPinnedReadOnlyAndHoldsNoSecret(t *testing.T) {
	t.Parallel()
	files, err := filepath.Glob(filepath.Join(".github", "workflows", "*.yml"))
	if err != nil || len(files) < 2 {
		t.Fatalf("workflows: %v, %v, and want test.yml, public-text.yml and release-tier.yml at least", files, err)
	}
	pinned := regexp.MustCompile(`@[0-9a-f]{40}\b`)
	for _, f := range files {
		name := filepath.Base(f)
		text := workflowText(t, name)
		for line := range strings.Lines(text) {
			if _, uses, ok := strings.Cut(line, "uses:"); ok && !pinned.MatchString(uses) {
				t.Errorf("%s: %q is not pinned by a full commit sha", name, strings.TrimSpace(line))
			}
		}
		if !regexp.MustCompile(`(?m)^permissions:\n  contents: read\n`).MatchString(text) {
			t.Errorf("%s: its top-level permissions are not contents: read alone", name)
		}
		if strings.Contains(text, "write") || strings.Contains(text, "pull_request_target") || strings.Contains(text, "secrets.") {
			t.Errorf("%s: it names write, pull_request_target or a secret", name)
		}
	}
}

// TestTheReleaseTierWorkflowRunsTheTierByHandAtOneShaAndPublishesNothing holds release-tier.yml to
// its job: started by hand alone, with the full sha and the tag as required inputs; the checkout is
// that sha; one job each on Linux and Windows on amd64 and arm64, and on macOS on arm64, runs go
// tool task release in a step capped at 40 minutes, three times the slowest job of the first green
// run (6m42s, 12m40s, 4m33s), each to its end whatever another does; one run of a sha at a time;
// nothing is published.
//
// What it costs when this fails: the release tier runs at a commit other than the one a run says
// it proved, on fewer systems than a tag claims, on a push or a pull request, or publishes a tag.
func TestTheReleaseTierWorkflowRunsTheTierByHandAtOneShaAndPublishesNothing(t *testing.T) {
	t.Parallel()
	text := workflowText(t, "release-tier.yml")
	for _, want := range []struct{ what, re string }{
		{"starts by hand alone", `(?m)^on:\n  workflow_dispatch:\n    inputs:\n`},
		{"takes the sha as a required input", `(?m)^      sha:\n(?:        .*\n)*?        required: true\n`},
		{"takes the tag as a required input", `(?m)^      version:\n(?:        .*\n)*?        required: true\n`},
		{"is one run of a sha at a time", `(?m)^concurrency:\n  group: release-tier-\$\{\{ inputs\.sha \}\}\n  cancel-in-progress: false\n`},
		{"runs on Linux and Windows on amd64 and arm64, and on macOS", `(?m)^        os: \[ubuntu-latest, windows-latest, ubuntu-24\.04-arm, windows-11-arm, macos-latest\]\n`},
		{"runs every job to its end whatever another job does", `(?m)^      fail-fast: false\n`},
		{"checks out the sha asked for", `ref: \$\{\{ inputs\.sha \}\}`},
		{"checks the checkout is that sha", `"\$head" != "\$SHA"`},
		{"runs the release tier through go-task", `task release VERSION="\$VERSION"`},
		{"names its run by the tag and the sha", `(?m)^run-name: release-tier \$\{\{ inputs\.version \}\} at \$\{\{ inputs\.sha \}\}$`},
		{"prints the sha it runs at", `echo "the release tier runs at \$head"`},
		{"caps its release step at 40 minutes, three times the first green run's slowest", `(?m)^      - name: release\n(?:        .*\n)*?        timeout-minutes: 40\n`},
	} {
		if !regexp.MustCompile(want.re).MatchString(text) {
			t.Errorf("release-tier.yml: it does not hold that it %s (/%s/)", want.what, want.re)
		}
	}
	for _, bad := range []string{"push:", "pull_request", "schedule:", "gh release", "git push", "git tag", "gh api", "upload-artifact", "continue-on-error", "cancel-in-progress: true"} {
		if strings.Contains(text, bad) {
			t.Errorf("release-tier.yml names %q: it starts on more than a hand, or publishes", bad)
		}
	}
}

// TestEveryWorkflowJobHoldsThreeHoursAndEachGoStepItsOwnLimit holds every workflow's time limits:
// each job holds timeout-minutes: 180, a cap on a runner held by a hang, and each step that runs
// go, a test or a tool through go tool holds a limit of its own, where only that step's running
// time counts. A job that calls a reusable workflow is the one left out: GitHub takes no
// timeout-minutes there, and the called workflow's jobs hold their own.
//
// What it costs when this fails: a hung job holds its runner for GitHub's six hours, a macOS one
// among birdtable's few; a job's tight limit counts the time its runner took to start and ends a
// run that was well within its tests' time; or a step that runs the tests or a tool runs with no
// limit but the job's.
func TestEveryWorkflowJobHoldsThreeHoursAndEachGoStepItsOwnLimit(t *testing.T) {
	t.Parallel()
	files, err := filepath.Glob(filepath.Join(".github", "workflows", "*.yml"))
	if err != nil || len(files) < 2 {
		t.Fatalf("workflows: %v, %v, and want test.yml, public-text.yml and release-tier.yml at least", files, err)
	}
	jobStart := regexp.MustCompile(`(?m)^  ([a-z][a-z0-9-]*):\n`)
	jobLimit := regexp.MustCompile(`(?m)^    timeout-minutes: .*$`)
	runsGo := regexp.MustCompile(`(?m)(^|[\s$(])go (tool|test|mod|run|build|vet|env|list)\b`)
	for _, f := range files {
		name := filepath.Base(f)
		text := workflowText(t, name)
		_, jobs, ok := strings.Cut(text, "\njobs:\n")
		if !ok {
			t.Fatalf("%s has no jobs", name)
		}
		starts := jobStart.FindAllStringSubmatchIndex(jobs, -1)
		if len(starts) == 0 {
			t.Fatalf("%s: no job found under jobs:", name)
		}
		for i, s := range starts {
			end := len(jobs)
			if i+1 < len(starts) {
				end = starts[i+1][0]
			}
			job, body := jobs[s[2]:s[3]], jobs[s[1]:end]
			limits := jobLimit.FindAllString(body, -1)
			if strings.HasPrefix(body, "    uses: ") || strings.Contains(body, "\n    uses: ") {
				if len(limits) != 0 {
					t.Errorf("%s: job %s calls a reusable workflow and holds %q, which GitHub refuses there", name, job, limits)
				}
				continue
			}
			if !slices.Equal(limits, []string{"    timeout-minutes: 180"}) {
				t.Errorf("%s: job %s holds the job limits %q, and wants timeout-minutes: 180 alone", name, job, limits)
			}
			for step := range strings.SplitSeq(body, "\n      - ") {
				if runsGo.MatchString(step) && !strings.Contains(step, "\n        timeout-minutes: ") {
					t.Errorf("%s: job %s has a step that runs go with no timeout-minutes of its own:\n%s", name, job, step)
				}
			}
		}
	}
}

// workflowSteps is the steps of a workflow's one job, each its text from its "- " on, comments left
// out, in order.
func workflowSteps(t *testing.T, name string) []string {
	t.Helper()
	_, steps, ok := strings.Cut(workflowText(t, name), "\n    steps:\n")
	if !ok {
		t.Fatalf("%s has no steps", name)
	}
	var out []string
	for i, s := range strings.Split(steps, "\n      - ") {
		if i == 0 {
			s = strings.TrimPrefix(s, "      - ")
		}
		out = append(out, s)
	}
	return out
}

// TestEveryWindowsJobMakesTheSecondAccountAndDeletesIt holds each workflow that runs a job on
// Windows to the second account peer's tests of one run as (peer/secondaccount_windows_test.go):
// a step on Windows alone makes it before the step that runs the tests, and a step after that one
// deletes it on every path and blanks its password. The password is masked before its first use,
// and named on five lines alone: its making from a random source in two, under 100 characters
// each, its mask, net user's add, and the line that hands it to the steps after through
// GITHUB_ENV; nothing else in the workflow names
// it, or the variable that holds it, but the delete step's blanking. A workflow on Windows that
// this test does not know the test step of is red, so a new one is held too.
//
// What it costs when this fails: a Windows job runs with no second account, and its tests of one
// are red or, through the tier, left out; the password is printed in a public log; or an account
// with a known password is left on a runner.
func TestEveryWindowsJobMakesTheSecondAccountAndDeletesIt(t *testing.T) {
	t.Parallel()
	files, err := filepath.Glob(filepath.Join(".github", "workflows", "*.yml"))
	if err != nil {
		t.Fatal(err)
	}
	// testStep is the command, by workflow, of the step that runs peer's tests on Windows.
	testStep := map[string]string{
		"test.yml":         "go test -json $race -shuffle=on -count=1 ./...",
		"release-tier.yml": `task release VERSION="$VERSION"`,
	}
	pwLines := []string{
		`$pw = [System.Convert]::ToBase64String($p) -replace '[+/]', 'x'`,
		`$pw = $pw.Substring(0, 11) + 'aZ7'`,
		`"::add-mask::$pw"`,
		`net user $name $pw /add /expires:never > $null`,
		`"TESTENV_OTHER_ACCOUNT_PASSWORD=$pw" >> $env:GITHUB_ENV`,
	}
	windows := 0
	for _, f := range files {
		name := filepath.Base(f)
		text := workflowText(t, name)
		if !strings.Contains(strings.ToLower(text), "windows-") {
			continue
		}
		windows++
		run, known := testStep[name]
		if !known {
			t.Errorf("%s runs a job on Windows, and this test does not know its step that runs the tests", name)
			continue
		}
		made, tested, deleted := -1, -1, -1
		for i, s := range workflowSteps(t, name) {
			switch {
			case strings.HasPrefix(s, "name: make the second account\n"):
				made = i
				if !strings.Contains(s, "\n        if: runner.os == 'Windows'\n        shell: pwsh\n") {
					t.Errorf("%s: its step that makes the second account is not on Windows alone, in pwsh", name)
				}
				if !hasLine(s, "$rng = [System.Security.Cryptography.RandomNumberGenerator]::Create()") ||
					!hasLine(s, "$p = [byte[]]::new(9); $rng.GetBytes($p)") {
					t.Errorf("%s: its step that makes the second account takes no cryptographic random source "+
						"for the password's bytes", name)
				}
				var named []string
				for line := range strings.Lines(s) {
					if strings.Contains(line, "$pw") {
						named = append(named, strings.TrimSpace(line))
					}
				}
				if !slices.Equal(named, pwLines) {
					t.Errorf("%s: the lines that name the password are %q, and want %q, its mask before its first use", name, named, pwLines)
				}
			case strings.HasPrefix(s, "name: delete the second account\n"):
				deleted = i
				if !strings.Contains(s, "\n        if: always() && runner.os == 'Windows'\n        shell: pwsh\n") {
					t.Errorf("%s: its step that deletes the second account is not on Windows alone, in pwsh, "+
						"whatever the tests did", name)
				}
				for _, want := range []string{`"TESTENV_OTHER_ACCOUNT_PASSWORD=" >> $env:GITHUB_ENV`, "net user $name /delete > $null"} {
					if !hasLine(s, want) {
						t.Errorf("%s: its step that deletes the second account does not hold the line %q", name, want)
					}
				}
			case strings.Contains(s, run):
				tested = i
			}
			if strings.Contains(s, "TESTENV_OTHER_ACCOUNT_PASSWORD") && i != made && i != deleted {
				t.Errorf("%s: a step but the two of the second account names its password's variable:\n%s", name, s)
			}
		}
		if made < 0 || tested < 0 || deleted < 0 || made >= tested || tested >= deleted {
			t.Errorf("%s: the second account's steps are at %d and %d, and the tests' at %d: want it made before the tests and deleted after them", name, made, deleted, tested)
		}
	}
	if windows != len(testStep) {
		t.Errorf("%d workflows run a job on Windows, and want the %d this test knows", windows, len(testStep))
	}
}

// TestTheTestWorkflowRunsOnEveryRunnerTheREADMECallsTested holds test.yml's matrix: every run, a
// pull request's as well as a push's, a v tag's and one by hand, tests on Linux and Windows on
// amd64 and arm64 and on macOS, every job to its end whatever another job does. A pull request
// lands on that run, since the pre-push hook runs the leak tier alone.
//
// What it costs when this fails: the README calls a system tested that no job tests, a pull
// request lands with no run on a system the README names, or one red job cancels the others and
// hides what they would have shown.
func TestTheTestWorkflowRunsOnEveryRunnerTheREADMECallsTested(t *testing.T) {
	t.Parallel()
	text := workflowText(t, "test.yml")
	want := "\n        os: [ubuntu-latest, windows-latest, ubuntu-24.04-arm, windows-11-arm, macos-latest]\n"
	if !strings.Contains(text, want) {
		t.Errorf("test.yml: its os matrix is not %q", strings.TrimSpace(want))
	}
	if !regexp.MustCompile(`(?m)^      fail-fast: false\n`).MatchString(text) {
		t.Error("test.yml: its matrix is not fail-fast: false")
	}
}

// TestCISkipsWhatTheTestTierLeavesToRelease holds test.yml's go test to the test tier's own
// -skip, testTierSkip: one skip= line in the workflow, then any skip+= lines, as
// TestCILinesAreUnder100Characters wants once the names outgrow one line, their pieces in order
// the tier's names and no other; and the one go test run that takes it. Those tests run in
// release, which release-tier.yml runs on every system a tag claims, so CI's run of a pull
// request is the test tier's, held to its line.
//
// What it costs when this fails: CI runs a test the tier leaves to release, and a pull request's
// run holds a release test's time against the test tier's line; or CI skips a test the tier
// runs, and no pull request's run proves it.
func TestCISkipsWhatTheTestTierLeavesToRelease(t *testing.T) {
	t.Parallel()
	text := workflowText(t, "test.yml")
	skips := regexp.MustCompile(`(?m)^ +skip(\+?)='([^']*)'$`).FindAllStringSubmatch(text, -1)
	var pattern string
	firsts := 0
	for _, s := range skips {
		if s[1] == "" {
			firsts++
		}
		pattern += s[2]
	}
	if len(skips) == 0 || skips[0][1] != "" || firsts != 1 || pattern != testTierSkip() {
		t.Errorf("test.yml's skip= and skip+= lines are %q, and want one skip= then any skip+=, which read in order as '%s', the test tier's", skips, testTierSkip())
	}
	const run = `go test -json $race -shuffle=on -count=1 ./... -skip "$skip" `
	if n := strings.Count(text, "go test -json"); n != 1 || !strings.Contains(text, run) {
		t.Errorf("test.yml has %d go test -json runs, and wants one, %q", n, run)
	}
}

// TestDarwinsRunLeavesItsListToRelease holds test.yml's macOS-only skip to darwinOnly: inside one
// macOS check before go test, one darwin= line then any darwin+= lines, which read in order as
// darwinOnly's names, added to the tier's skip. Each name is a test function, of this package
// or of listen. Release's skip names none of them, and release-tier.yml runs release on
// macos-latest, so every one runs on darwin before every tag.
//
// What it costs when this fails: darwin's pull request run skips a test the list does not name,
// or on every system and not on macOS alone; a name is no test's, so the skip hides nothing it
// says; or release skips one too, and no run on darwin ever proves it.
func TestDarwinsRunLeavesItsListToRelease(t *testing.T) {
	t.Parallel()
	text := workflowText(t, "test.yml")
	root, listen := darwinOnly()
	names := slices.Concat(root, listen)
	want := "^(" + strings.Join(names, "|") + ")$"
	at := regexp.MustCompile(`(?m)^ +darwin(\+?)='([^']*)'$`).FindAllStringSubmatchIndex(text, -1)
	var pattern string
	firsts := 0
	for _, m := range at {
		if m[3] == m[2] {
			firsts++
		}
		pattern += text[m[4]:m[5]]
	}
	if len(at) == 0 || at[0][3] != at[0][2] || firsts != 1 || pattern != want {
		t.Fatalf("test.yml's darwin= and darwin+= lines read %q, and want one darwin= then any darwin+=, which read in order as '%s'", pattern, want)
	}
	const open, join = "\n          if [ \"$RUNNER_OS\" = macOS ]; then\n", "\n            skip=\"$skip|$darwin\"\n          fi\n"
	const run = `go test -json $race -shuffle=on -count=1 ./... -skip "$skip" `
	o, j, r := strings.Index(text, open), strings.Index(text, join), strings.Index(text, run)
	if strings.Count(text, open) != 1 || strings.Count(text, join) != 1 || o < 0 || j < 0 || r < 0 ||
		o+len(open) != at[0][0] || at[len(at)-1][1] != j || j > r {
		t.Errorf("test.yml: the darwin lines are not alone in one %q, ended by %q, before %q", strings.TrimSpace(open), strings.TrimSpace(join), run)
	}
	listenDeclares(t, listen)
	taskfile, err := os.ReadFile("Taskfile.yml")
	if err != nil {
		t.Fatal(err)
	}
	m := regexp.MustCompile(`-skip '\{\{if eq \.TIER "release"\}\}([^{]+)\{\{else\}\}`).FindSubmatch(taskfile)
	if m == nil {
		t.Fatal("Taskfile.yml's test task names no skip for release")
	}
	release := regexp.MustCompile(string(m[1]))
	for _, name := range names {
		if release.MatchString(name) {
			t.Errorf("release's skip %s takes %s, which darwin's pull request run leaves to release", m[1], name)
		}
	}
	if !strings.Contains(workflowText(t, "release-tier.yml"), "\n        os: [ubuntu-latest, windows-latest, ubuntu-24.04-arm, windows-11-arm, macos-latest]\n") {
		t.Error("release-tier.yml's matrix does not hold macos-latest")
	}
}

// listenDeclares fails t unless listen's test files declare each of names once, as a test
// function: a name no test has would make a skip that hides nothing it says.
func listenDeclares(t *testing.T, names []string) {
	t.Helper()
	files, err := filepath.Glob(filepath.Join("listen", "*_test.go"))
	if err != nil || len(files) == 0 {
		t.Fatalf("listen's test files: %v, %d", err, len(files))
	}
	var src strings.Builder
	for _, f := range files {
		raw, err := os.ReadFile(f)
		if err != nil {
			t.Fatal(err)
		}
		src.Write(raw)
	}
	for _, name := range names {
		decl := regexp.MustCompile(`(?m)^func ` + regexp.QuoteMeta(name) + `\(t \*testing\.T\) \{$`)
		if n := len(decl.FindAllString(src.String(), -1)); n != 1 {
			t.Errorf("listen's test files declare func %s %d times, and want once", name, n)
		}
	}
}
