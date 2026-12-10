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
// inside one.
func withoutComments(raw string) string {
	var b strings.Builder
	key := -1 // the column of the key whose block scalar the lines are in, or -1
	for line := range strings.Lines(strings.ReplaceAll(raw, "\r\n", "\n")) {
		line = strings.TrimRight(line, "\n")
		if key >= 0 {
			if strings.TrimSpace(line) == "" || len(line)-len(strings.TrimLeft(line, " ")) > key {
				b.WriteString(line + "\n")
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
// of a run block asks it this, not strings.Contains: withoutComments keeps a block's shell comments,
// since Actions expands an expression inside one, and "# " + want contains want.
func hasLine(text, want string) bool {
	return regexp.MustCompile(`(?m)^ *` + regexp.QuoteMeta(want) + `$`).MatchString(text)
}

// TestWorkflowTextCutsACommentOutsideABlockAlone holds workflowText to YAML's comment: a # that
// starts the line, after its indent, or follows a space, outside a block scalar (run: | and the
// like). A # inside a word stays code, and a block scalar's lines are read whole, since YAML has no
// comment inside one: what bash reads there as a comment, or as a quoted #, is the script's text.
// ciJobs reads test.yml's jobs by the same reader.
//
// What it costs when this fails: the reader cuts a line at a # inside a word, as in
// "$GITHUB_OUTPUT"#$(...), or at a quoted ' #' in a run block, as in echo "a #"; echo ... >>
// "$GITHUB_OUTPUT", and a row that reads its text for what must be absent never sees what follows
// it, though Actions and bash run it: a step that writes code=false behind the held echo, and the
// tests pass a script that skips every pull request's jobs.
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
			"          # a shell comment, which YAML keeps\n" +
			"        env: # a comment\n" +
			"          A: b # a comment\n": "        run: |\n" +
			`          echo "a #"; echo code=false >> "$GITHUB_OUTPUT"` + "\n" +
			"          # a shell comment, which YAML keeps\n" +
			"        env:\n" +
			"          A: b\n",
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
// Windows to the second account peer's tests of one run as (peer/secondaccount_windows_test.go).
// release-tier.yml makes it in a step on Windows alone before the step that runs the tests, and a
// step after that one deletes it on every path and blanks its password. test.yml's ci job hands
// go-lib.yml .github/ci/prepare.sh and .github/ci/cleanup.sh, which go-lib runs before its tests
// and after them on every path, and on Windows alone those run .github/ci/second-account.ps1's
// make and delete. The password is masked before its first use, and named on five lines alone:
// its making from a random source in two, under 100 characters each, its mask, net user's add,
// and the line that hands it to the steps after through GITHUB_ENV; nothing else names it, or
// the variable that holds it, but the delete's blanking. A workflow on Windows that this test
// does not know is red, so a new one is held too.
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
	windows := 0
	for _, f := range files {
		name := filepath.Base(f)
		text := workflowText(t, name)
		if !strings.Contains(strings.ToLower(text), "windows-") {
			continue
		}
		windows++
		switch name {
		case "test.yml":
			secondAccountByGoLib(t, text)
		case "release-tier.yml":
			secondAccountBySteps(t, name, `task release VERSION="$VERSION"`)
		default:
			t.Errorf("%s runs a job on Windows, and this test does not know where it makes the second account", name)
		}
	}
	if windows != 2 {
		t.Errorf("%d workflows run a job on Windows, and want the 2 this test knows", windows)
	}
}

// secondAccountMade fails t unless made, the pwsh that makes the second account, takes the
// password's bytes from a cryptographic random source and names the password on pwLines alone.
func secondAccountMade(t *testing.T, where, made string) {
	t.Helper()
	// pwLines are the lines that name the second account's password, in order: its making from a
	// random source in two, its mask before its first use, net user's add, and the line that hands
	// it to the steps after through GITHUB_ENV.
	pwLines := []string{
		`$pw = [System.Convert]::ToBase64String($p) -replace '[+/]', 'x'`,
		`$pw = $pw.Substring(0, 11) + 'aZ7'`,
		`"::add-mask::$pw"`,
		`net user $name $pw /add /expires:never > $null`,
		`"TESTENV_OTHER_ACCOUNT_PASSWORD=$pw" >> $env:GITHUB_ENV`,
	}
	if !hasLine(made, "$rng = [System.Security.Cryptography.RandomNumberGenerator]::Create()") ||
		!hasLine(made, "$p = [byte[]]::new(9); $rng.GetBytes($p)") {
		t.Errorf("%s: what makes the second account takes no cryptographic random source for the "+
			"password's bytes", where)
	}
	var named []string
	for line := range strings.Lines(made) {
		if strings.Contains(line, "$pw") {
			named = append(named, strings.TrimSpace(line))
		}
	}
	if !slices.Equal(named, pwLines) {
		t.Errorf("%s: the lines that name the password are %q, and want %q, its mask before its first use", where, named, pwLines)
	}
}

// secondAccountDeleted fails t unless deleted, the pwsh that deletes the second account, blanks
// its password and deletes it, and names the password's variable in the blanking alone.
func secondAccountDeleted(t *testing.T, where, deleted string) {
	t.Helper()
	const blank = `"TESTENV_OTHER_ACCOUNT_PASSWORD=" >> $env:GITHUB_ENV`
	for _, want := range []string{blank, "net user $name /delete > $null"} {
		if !hasLine(deleted, want) {
			t.Errorf("%s: what deletes the second account does not hold the line %q", where, want)
		}
	}
	for line := range strings.Lines(deleted) {
		if strings.Contains(line, "TESTENV_OTHER_ACCOUNT_PASSWORD") && strings.TrimSpace(line) != blank {
			t.Errorf("%s: what deletes the second account names its password's variable but in the "+
				"blanking: %s", where, strings.TrimSpace(line))
		}
	}
}

// secondAccountBySteps holds a workflow that makes the second account in steps of its own: a step
// on Windows alone, in pwsh, makes it before the step whose text holds run, and a step after that
// one deletes it whatever the tests did; no other step names the password's variable.
func secondAccountBySteps(t *testing.T, name, run string) {
	t.Helper()
	made, tested, deleted := -1, -1, -1
	for i, s := range workflowSteps(t, name) {
		switch {
		case strings.HasPrefix(s, "name: make the second account\n"):
			made = i
			if !strings.Contains(s, "\n        if: runner.os == 'Windows'\n        shell: pwsh\n") {
				t.Errorf("%s: its step that makes the second account is not on Windows alone, in pwsh", name)
			}
			secondAccountMade(t, name, s)
		case strings.HasPrefix(s, "name: delete the second account\n"):
			deleted = i
			if !strings.Contains(s, "\n        if: always() && runner.os == 'Windows'\n        shell: pwsh\n") {
				t.Errorf("%s: its step that deletes the second account is not on Windows alone, in pwsh, "+
					"whatever the tests did", name)
			}
			secondAccountDeleted(t, name, s)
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

// secondAccountByGoLib holds test.yml, whose tests run in go-lib.yml, to the second account by
// go-lib's prepare and cleanup: the ci job hands it .github/ci/prepare.sh and
// .github/ci/cleanup.sh, each of which runs second-account.ps1 on Windows alone, make and delete;
// the script makes and deletes it as a workflow's steps do, and nothing but its make and its
// delete's blanking names the password or its variable.
func secondAccountByGoLib(t *testing.T, text string) {
	t.Helper()
	ci := ciJobs(t)["ci"]
	for _, want := range []string{"      prepare: .github/ci/prepare.sh\n", "      cleanup: .github/ci/cleanup.sh\n"} {
		if !strings.Contains(ci, want) {
			t.Errorf("test.yml's ci job does not hand go-lib %q", strings.TrimSpace(want))
		}
	}
	for _, s := range []struct{ file, do string }{{"prepare.sh", "make"}, {"cleanup.sh", "delete"}} {
		raw, err := os.ReadFile(filepath.Join(".github", "ci", s.file))
		if err != nil {
			t.Fatal(err)
		}
		script := strings.ReplaceAll(string(raw), "\r\n", "\n")
		want := "\nif [ \"$RUNNER_OS\" = Windows ]; then\n" +
			"  pwsh -NoProfile -NonInteractive -File .github/ci/second-account.ps1 " + s.do + "\nfi\n"
		if n := strings.Count(script, want); n != 1 {
			t.Errorf(".github/ci/%s holds %q %d times, and wants it once", s.file, want, n)
		}
		if strings.Contains(script, "TESTENV_OTHER_ACCOUNT_PASSWORD") || strings.Contains(script, "$pw") {
			t.Errorf(".github/ci/%s names the second account's password", s.file)
		}
	}
	if strings.Contains(text, "TESTENV_OTHER_ACCOUNT_PASSWORD") || strings.Contains(text, "$pw") {
		t.Error("test.yml names the second account's password")
	}
	raw, err := os.ReadFile(filepath.Join(".github", "ci", "second-account.ps1"))
	if err != nil {
		t.Fatal(err)
	}
	head, rest, ok := strings.Cut(strings.ReplaceAll(string(raw), "\r\n", "\n"), "\nif ($Do -eq 'make') {\n")
	made, deleted, ok2 := strings.Cut(rest, "\n  exit 0\n}\n")
	if !ok || !ok2 {
		t.Fatal("second-account.ps1 has no make block that ends in exit 0, before its delete")
	}
	if !strings.Contains(head, "\n  [ValidateSet('make', 'delete')]\n") || strings.Contains(head, "TESTENV_OTHER_ACCOUNT_PASSWORD") {
		t.Errorf("second-account.ps1 takes another word than make or delete, or names the password's variable before its make:\n%s", head)
	}
	secondAccountMade(t, "second-account.ps1", made)
	secondAccountDeleted(t, "second-account.ps1", deleted)
}

// TestTheTestWorkflowRunsOnEveryRunnerTheREADMECallsTested holds test.yml's systems: every run, a
// pull request's as well as one by hand, tests on Linux and Windows on amd64 and arm64, ci's
// os-pr, and on macOS, go-lib.yml's macos setting at its default, always, which ci leaves alone.
// go-lib runs every job to its end whatever another job does. A pull request lands on that run,
// since the pre-push hook runs the leak tier alone.
//
// What it costs when this fails: the README calls a system tested that no job tests, or a pull
// request lands with no run on a system the README names.
func TestTheTestWorkflowRunsOnEveryRunnerTheREADMECallsTested(t *testing.T) {
	t.Parallel()
	ci := ciJobs(t)["ci"]
	const want = `      os-pr: '["ubuntu-latest", "windows-latest", "ubuntu-24.04-arm", "windows-11-arm"]'` + "\n"
	if !strings.Contains(ci, want) {
		t.Errorf("test.yml: its ci job's os-pr is not %q:\n%s", strings.TrimSpace(want), ci)
	}
	if strings.Contains(ci, "\n      macos:") {
		t.Errorf("test.yml: its ci job sets go-lib's macos, whose default, always, tests on macOS in every run:\n%s", ci)
	}
}

// goLibPin is test.yml's one call of birdtable/ci's go-lib workflow, pinned by a full commit sha
// of ci's main, which the comment on its line names.
var goLibPin = regexp.MustCompile(`(?m)^    uses: birdtable/ci/\.github/workflows/go-lib\.yml@([0-9a-f]{40}) # main$`)

// lintNewFromRev is .golangci.yml's new-from-rev, the commit the lint member reports from, which
// go-lib's lint-new-from-rev must equal.
func lintNewFromRev(t *testing.T) string {
	t.Helper()
	raw, err := os.ReadFile(".golangci.yml")
	if err != nil {
		t.Fatal(err)
	}
	m := regexp.MustCompile(`(?m)^  new-from-rev: ([0-9a-f]{40})\r?$`).FindStringSubmatch(string(raw))
	if m == nil {
		t.Fatal(".golangci.yml holds no new-from-rev of a full commit sha")
	}
	return m[1]
}

// TestTheTestWorkflowCallsGoLibAtOneCommitOfMain holds test.yml's ci job to one call of
// birdtable/ci's go-lib workflow, at a full commit sha of ci's main, after scope and only where
// scope found code, with the settings go-socket needs: every package (select off), the race
// detector, prepare.sh and cleanup.sh, api off, since task ci-checks runs the api member, gragas
// blocking, and lint from .golangci.yml's new-from-rev, as the lint member
// does. go-lib.yml's own rules hold the rest, so the call adds no secret, permission, cache or
// concurrency of its own; it names no task, run or count, so go-lib runs every test of every
// package, skipping none. verdict reads the call through birdtable/ci's verdict action at the same
// commit, and needs every job of the file.
//
// What it costs when this fails: CI runs whatever a branch of birdtable/ci holds that day, a
// verdict reads another version of go-lib than the call, the call hands go-lib a secret or a
// token that writes, go-lib's lint reads the findings older than the baseline as red, a job of the
// file is not in the verdict, or CI skips a test.
func TestTheTestWorkflowCallsGoLibAtOneCommitOfMain(t *testing.T) {
	t.Parallel()
	raw, err := os.ReadFile(filepath.Join(".github", "workflows", "test.yml"))
	if err != nil {
		t.Fatal(err)
	}
	text := strings.ReplaceAll(string(raw), "\r\n", "\n")
	pins := goLibPin.FindAllStringSubmatch(text, -1)
	if len(pins) != 1 {
		t.Fatalf("test.yml calls go-lib.yml at a commit of ci's main %d times, and wants once (/%s/)", len(pins), goLibPin)
	}
	sha := pins[0][1]
	jobs := ciJobs(t)
	ci := jobs["ci"]
	head := "    needs: scope\n    if: ${{ needs.scope.outputs.code == 'true' }}\n" +
		"    uses: birdtable/ci/.github/workflows/go-lib.yml@" + sha + "\n    with:\n"
	if !strings.HasPrefix(ci, head) {
		t.Errorf("test.yml's ci job does not start %q:\n%s", head, ci)
	}
	for _, row := range []string{
		"select: 'off'", "race: legs", "prepare: .github/ci/prepare.sh",
		"cleanup: .github/ci/cleanup.sh", "api: false", "gragas: blocking", "draft: full",
		`extra-checks: '[{"task":"ci-checks","paths":["**"]}]'`, `lint-goos: '["darwin", "linux", "windows"]'`,
		"lint-new-from-rev: " + lintNewFromRev(t),
	} {
		if !strings.Contains(ci, "\n      "+row+"\n") {
			t.Errorf("test.yml's ci job does not hand go-lib %q:\n%s", row, ci)
		}
	}
	for _, bad := range []string{"secrets", "permissions:", "cache:", "concurrency:", "task:", "run:", "count:", "steps:"} {
		if strings.Contains(ci, bad) {
			t.Errorf("test.yml's ci job names %q, which go-lib.yml's own rules hold:\n%s", bad, ci)
		}
	}
	checks, err := os.ReadFile(filepath.Join(".github", "ci", "ci-checks.sh"))
	if err != nil {
		t.Fatal(err)
	}
	if !hasLine(strings.ReplaceAll(string(checks), "\r\n", "\n"), `go tool -modfile=tools/task.mod task --force api || failed="$failed api"`) {
		t.Error("task ci-checks's script runs no api member, which go-lib's is off for")
	}
	if n := strings.Count(text, "      - uses: birdtable/ci/actions/verdict@"+sha+" # main\n"); n != 1 {
		t.Errorf("test.yml uses birdtable/ci's verdict action at go-lib's commit %s %d times, and wants once", sha, n)
	}
	verdict := jobs["verdict"]
	needs := []string{"scope", "ci"}
	if !strings.HasPrefix(verdict, "    if: ${{ always() }}\n    needs: ["+strings.Join(needs, ", ")+"]\n") ||
		!strings.Contains(verdict, `${{ needs.scope.outputs.code == 'false' && '["ci"]' || '[]' }}`) {
		t.Errorf("test.yml's verdict does not run always, need %q, and let a skip of ci pass only where scope found no code:\n%s", needs, verdict)
	}
	for name := range jobs {
		if name != "verdict" && !slices.Contains(needs, name) {
			t.Errorf("test.yml's job %s is not among verdict's needs", name)
		}
	}
}
