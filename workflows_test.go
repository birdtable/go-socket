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
	var b strings.Builder
	for line := range strings.Lines(string(raw)) {
		if code, _, _ := strings.Cut(line, " #"); !strings.HasPrefix(strings.TrimSpace(line), "#") {
			b.WriteString(strings.TrimRight(code, "\r\n") + "\n")
		}
	}
	return b.String()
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
// tool task release, capped at 40 minutes, three times the slowest job of the first green run
// (6m42s, 12m40s, 4m33s), each to its end whatever another does; one run of a sha at a time;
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
		{"caps each job at 40 minutes, three times the first green run's slowest", `(?m)^    timeout-minutes: 40\n`},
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
// and named on four lines alone: its making from a random source, its mask, net user's add, and
// the line that hands it to the steps after through GITHUB_ENV; nothing else in the workflow names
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
		`$pw = ([System.Convert]::ToBase64String($p) -replace '[+/]', 'x').Substring(0, 11) + 'aZ7'`,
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
				if !strings.Contains(s, "[System.Security.Cryptography.RandomNumberGenerator]::Create()") {
					t.Errorf("%s: its step that makes the second account takes no cryptographic random source", name)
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
				for _, want := range []string{"\n        if: always() && runner.os == 'Windows'\n        shell: pwsh\n", "\"TESTENV_OTHER_ACCOUNT_PASSWORD=\" >> $env:GITHUB_ENV\n", "net user $name /delete > $null\n"} {
					if !strings.Contains(s, want) {
						t.Errorf("%s: its step that deletes the second account does not hold %q", name, want)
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

// TestTheTestWorkflowRunsOnEveryRunnerTheREADMECallsTested holds test.yml's matrix: a pull request
// runs on Linux and Windows on amd64 and arm64, and a push to main, a v tag and a run by hand on
// those and on macOS, every job to its end whatever another job does.
//
// What it costs when this fails: the README calls a system tested that no job tests, or one red job
// cancels the others and hides what they would have shown.
func TestTheTestWorkflowRunsOnEveryRunnerTheREADMECallsTested(t *testing.T) {
	t.Parallel()
	text := workflowText(t, "test.yml")
	matrix := regexp.MustCompile(`(?m)^        os: \$\{\{ github\.event_name == 'pull_request' && fromJSON\('(\[[^\]]*\])'\) \|\| fromJSON\('(\[[^\]]*\])'\) \}\}\n`).FindStringSubmatch(text)
	if matrix == nil {
		t.Fatal("test.yml: no os matrix of a pull request's runners and every other run's")
	}
	for _, m := range []struct{ when, got, want string }{
		{"a pull request", matrix[1], `["ubuntu-latest", "windows-latest", "ubuntu-24.04-arm", "windows-11-arm"]`},
		{"a push, a tag or a run by hand", matrix[2], `["ubuntu-latest", "windows-latest", "ubuntu-24.04-arm", "windows-11-arm", "macos-latest"]`},
	} {
		if m.got != m.want {
			t.Errorf("test.yml: %s runs on %s, and wants %s", m.when, m.got, m.want)
		}
	}
	if !regexp.MustCompile(`(?m)^      fail-fast: false\n`).MatchString(text) {
		t.Error("test.yml: its matrix is not fail-fast: false")
	}
}
