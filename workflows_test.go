package gosocket_test

import (
	"os"
	"path/filepath"
	"regexp"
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
