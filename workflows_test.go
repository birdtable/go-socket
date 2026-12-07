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

// workflowJobs is the jobs of a workflow by name, each its text after its name's line, comments
// left out, and the names in order.
func workflowJobs(t *testing.T, name string) (map[string]string, []string) {
	t.Helper()
	_, jobs, ok := strings.Cut(workflowText(t, name), "\njobs:\n")
	if !ok {
		t.Fatalf("%s has no jobs", name)
	}
	starts := regexp.MustCompile(`(?m)^  ([a-z][a-z0-9-]*):\n`).FindAllStringSubmatchIndex(jobs, -1)
	if len(starts) == 0 {
		t.Fatalf("%s: no job found under jobs:", name)
	}
	bodies, names := map[string]string{}, []string{}
	for i, s := range starts {
		end := len(jobs)
		if i+1 < len(starts) {
			end = starts[i+1][0]
		}
		names = append(names, jobs[s[2]:s[3]])
		bodies[jobs[s[2]:s[3]]] = jobs[s[1]:end]
	}
	return bodies, names
}

// jobSteps is the steps of a job's text, each from its "- " on, in order.
func jobSteps(t *testing.T, where, job string) []string {
	t.Helper()
	_, steps, ok := strings.Cut(job, "\n    steps:\n")
	if !ok {
		if steps, ok = strings.CutPrefix(job, "    steps:\n"); !ok {
			t.Fatalf("%s has no steps", where)
		}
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

// yamlList is the list a key holds at the given indent in text, as [a, b] on its line or as one
// "- a" a line below it, and whether the key was found.
func yamlList(text, indent, key string) ([]string, bool) {
	at := strings.Index(text, "\n"+indent+key+":")
	if at < 0 {
		return nil, false
	}
	rest := text[at+len(indent)+len(key)+2:]
	line, after, _ := strings.Cut(rest, "\n")
	if flow, ok := strings.CutPrefix(strings.TrimSpace(line), "["); ok {
		var out []string
		for v := range strings.SplitSeq(strings.TrimSuffix(flow, "]"), ",") {
			out = append(out, strings.TrimSpace(v))
		}
		return out, true
	}
	var out []string
	for l := range strings.Lines(after) {
		v, ok := strings.CutPrefix(l, indent+"  - ")
		if !ok {
			break
		}
		out = append(out, strings.TrimSpace(v))
	}
	return out, true
}

// TestEveryWorkflowIsPinnedReadOnlyAndHoldsNoSecret holds each workflow in .github/workflows to the
// shape a public library's CI keeps: every action it uses is pinned by a full commit sha, its token
// reads the repository's contents alone, it takes no secret, and it never runs under
// pull_request_target, which would hand a pull request's code a token. A job may add actions: read
// to its own permissions, for a step that reads the repository's Actions runs; nothing else.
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
		lines := strings.Split(text, "\n")
		for i, line := range lines {
			key := strings.TrimLeft(line, " ")
			if !strings.HasPrefix(key, "permissions:") {
				continue
			}
			indent := len(line) - len(key)
			if key != "permissions:" || (indent != 0 && indent != 4) {
				t.Errorf("%s: %q is not a permissions block of the workflow's or of a job's", name, line)
				continue
			}
			for _, grant := range lines[i+1:] {
				g := strings.TrimLeft(grant, " ")
				if len(grant)-len(g) <= indent || g == "" {
					break
				}
				if g != "contents: read" && (g != "actions: read" || indent != 4) {
					t.Errorf("%s: its permissions grant %q, and want contents: read, and actions: read in a job alone", name, g)
				}
			}
		}
	}
}

// TestTheReleaseTierChecksTheVerdictAndRunsNoTest holds release-tier.yml to its job: started by
// hand alone, with the full sha and the tag as required inputs; one Linux job, whose checkout is
// that sha; the verdict first, a green pull request run of test.yml at that sha's tree, read from
// the Actions API and never written; then every system and architecture the README's table calls
// tested or built and vetted, built and vetted with cgo off, the list held to the table; then the
// API through api and gorelease, the notes, the licences, the module graph and the size, each run
// whatever came before. It runs no test and no tier: the pull request's run at the tree proved
// the tests, and daily.yml runs the rest. One run of a sha at a time; nothing is published.
//
// What it costs when this fails: a tag is cut at a tree no pull request's run passed; the release
// tier runs at a commit other than the one a run says it proved, builds fewer systems than the
// README claims, starts on a push or a pull request, or publishes a tag; or it runs the suite
// again, and a release takes the half hour it no longer takes.
func TestTheReleaseTierChecksTheVerdictAndRunsNoTest(t *testing.T) {
	t.Parallel()
	text := workflowText(t, "release-tier.yml")
	jobs, names := workflowJobs(t, "release-tier.yml")
	if len(names) != 1 || !strings.HasPrefix(jobs[names[0]], "    runs-on: ubuntu-latest\n") {
		t.Fatalf("release-tier.yml's jobs are %q, and want one, on ubuntu-latest", names)
	}
	for _, want := range []struct{ what, re string }{
		{"starts by hand alone", `(?m)^on:\n  workflow_dispatch:\n    inputs:\n`},
		{"takes the sha as a required input", `(?m)^      sha:\n(?:        .*\n)*?        required: true\n`},
		{"takes the tag as a required input", `(?m)^      version:\n(?:        .*\n)*?        required: true\n`},
		{"is one run of a sha at a time", `(?m)^concurrency:\n  group: release-tier-\$\{\{ inputs\.sha \}\}\n  cancel-in-progress: false\n`},
		{"checks out the sha asked for", `ref: \$\{\{ inputs\.sha \}\}`},
		{"checks the checkout is that sha", `"\$head" != "\$SHA"`},
		{"names its run by the tag and the sha", `(?m)^run-name: release-tier \$\{\{ inputs\.version \}\} at \$\{\{ inputs\.sha \}\}$`},
		{"prints the sha it runs at", `echo "the release tier runs at \$head"`},
		{"reads the tree of the sha", `tree=\$\(git rev-parse "\$SHA\^\{tree\}"\)`},
		{"reads test.yml's green pull request runs", `/actions/workflows/test\.yml/runs"\n +runs=\$\(gh api "\$runs\?event=pull_request&status=success&per_page=100"`},
		{"takes a run whose head has that tree", `select\(\.head_commit\.tree_id == \\"\$tree\\"\)`},
		{"is red with no such run", `if \[ -z "\$runs" \]; then\n(?: +.*\n)*? +exit 1\n`},
		{"builds every system with cgo off", `CGO_ENABLED=0 GOOS="\$\{p%/\*\}" GOARCH="\$\{p#\*/\}" go build \./\.\.\.`},
		{"vets every system with cgo off", `CGO_ENABLED=0 GOOS="\$\{p%/\*\}" GOARCH="\$\{p#\*/\}" go vet \./\.\.\.`},
		{"runs api", `task --force api\n`},
		{"runs gorelease for the tag", `task gorelease VERSION="\$VERSION"\n`},
		{"checks the notes for the tag", `task changelog VERSION="\$VERSION"\n`},
		{"checks the licences", `task --force licenses\n`},
		{"checks the module graph", `task verify\n`},
		{"checks the size", `task size\n`},
	} {
		if !regexp.MustCompile(want.re).MatchString(text) {
			t.Errorf("release-tier.yml: it does not hold that it %s (/%s/)", want.what, want.re)
		}
	}
	steps := jobSteps(t, "release-tier.yml", jobs[names[0]])
	verdict, first := -1, len(steps)
	for i, s := range steps {
		if strings.HasPrefix(s, "name: the verdict at this tree\n") {
			verdict = i
		} else if strings.Contains(s, "go tool") || strings.Contains(s, "go build") {
			first = min(first, i)
			if !strings.Contains(s, "\n        if: ${{ !cancelled() }}\n") {
				t.Errorf("release-tier.yml: a check does not run whatever came before it:\n%s", s)
			}
		}
	}
	if verdict < 0 || verdict > first {
		t.Errorf("release-tier.yml: the verdict is step %d, and the first check %d: want the verdict first", verdict, first)
	}
	if got, want := releasePlatforms(t, text), readmePlatforms(t); !slices.Equal(got, want) {
		t.Errorf("release-tier.yml builds and vets %q, and the README's table calls %q built or tested", got, want)
	}
	for _, bad := range []string{
		"push:", "pull_request:", "schedule:", "gh release", "git push", "git tag", "upload-artifact",
		"continue-on-error", "cancel-in-progress: true", "go test", "task release", "task suite",
		"task test", " -X ", "--method", " -f ", " -F ", "--field", "--raw-field", "--input",
	} {
		if strings.Contains(text, bad) {
			t.Errorf("release-tier.yml names %q: it starts on more than a hand, publishes, writes, or runs a test", bad)
		}
	}
}

// releasePlatforms is the GOOS/GOARCH list release-tier.yml's PLATFORMS holds, sorted.
func releasePlatforms(t *testing.T, text string) []string {
	t.Helper()
	m := regexp.MustCompile(`(?m)^          PLATFORMS: >-\n((?:            .*\n)+)`).FindStringSubmatch(text)
	if m == nil {
		t.Fatal("release-tier.yml has no PLATFORMS: >- list")
	}
	got := strings.Fields(m[1])
	slices.Sort(got)
	return got
}

// readmeRows is the rows of the README's Platforms table, each its system, its architectures and
// what CI proves.
func readmeRows(t *testing.T) [][3]string {
	t.Helper()
	raw, err := os.ReadFile("README.md")
	if err != nil {
		t.Fatal(err)
	}
	_, table, ok := strings.Cut(string(raw), "\n| System | Architecture | What CI proves |\n|---|---|---|\n")
	if !ok {
		t.Fatal("README.md has no Platforms table")
	}
	var rows [][3]string
	for line := range strings.Lines(table) {
		cells := strings.Split(strings.Trim(strings.TrimSpace(line), "|"), "|")
		if !strings.HasPrefix(line, "|") || len(cells) != 3 {
			break
		}
		rows = append(rows, [3]string{strings.TrimSpace(cells[0]), strings.TrimSpace(cells[1]), strings.TrimSpace(cells[2])})
	}
	if len(rows) == 0 {
		t.Fatal("README.md's Platforms table has no rows")
	}
	return rows
}

// readmePlatforms is each GOOS/GOARCH the README's table calls tested or built and vetted,
// sorted: every row but those that are linted alone.
func readmePlatforms(t *testing.T) []string {
	t.Helper()
	goos := map[string]string{"Linux": "linux", "Windows": "windows", "macOS": "darwin", "FreeBSD": "freebsd"}
	var out []string
	for _, r := range readmeRows(t) {
		if strings.HasPrefix(r[2], "linted") {
			continue
		}
		system, ok := goos[r[0]]
		if !ok {
			t.Fatalf("the README's row %q names a system this test has no GOOS for", r)
		}
		for arch := range strings.SplitSeq(r[1], ",") {
			out = append(out, system+"/"+strings.TrimSpace(arch))
		}
	}
	slices.Sort(out)
	return out
}

// readmeRunners is the runners the README's table names, each in backquotes after "on", of the
// rows whose proof is exactly the given one: "tested" or "tested daily".
func readmeRunners(t *testing.T, proof string) []string {
	t.Helper()
	var out []string
	for _, r := range readmeRows(t) {
		if p, runner, ok := strings.Cut(r[2], ", on `"); ok && p == proof {
			out = append(out, strings.TrimSuffix(runner, "`"))
		}
	}
	return out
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

// windowsJob is whether a job's text runs it on Windows: on a runner it names, on a matrix whose
// os holds one, or on the runner a person picks, whose choices hold one.
func windowsJob(text, job string) bool {
	switch {
	case strings.Contains(job, "    runs-on: ${{ inputs.os }}\n"):
		// The os input's own options, the first after its name.
		_, input, _ := strings.Cut(text, "\n      os:\n")
		choices, _ := yamlList("\n"+input, "        ", "options")
		return slices.ContainsFunc(choices, func(o string) bool { return strings.HasPrefix(o, "windows-") })
	case strings.Contains(job, "    runs-on: ${{ matrix.os }}\n"):
		runners, _ := yamlList(job, "        ", "os")
		return slices.ContainsFunc(runners, func(o string) bool { return strings.HasPrefix(o, "windows-") })
	}
	return strings.Contains(job, "    runs-on: windows-")
}

// TestEveryWindowsJobMakesTheSecondAccountAndDeletesIt holds each job that runs on Windows to the
// second account peer's tests of one run as (peer/secondaccount_windows_test.go): a step on
// Windows alone makes it before the step that runs the tests, and a step after that one deletes
// it on every path and blanks its password. The password is masked before its first use, and
// named on five lines alone: its making from a random source in two, under 100 characters each,
// its mask, net user's add, and the line that hands it to the steps after through GITHUB_ENV;
// no other step of any job names it, or the variable that holds it, but the delete step's
// blanking. A job on Windows that this test does not know the test step of is red, so a new one
// is held too.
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
	// testStep is the command, by workflow and job, of the step that runs peer's tests on Windows.
	testStep := map[string]string{
		"test.yml/test":   "go test -json $race -shuffle=on -count=1 ./...",
		"daily.yml/suite": "go tool -modfile=tools/task.mod task suite\n",
		"daily.yml/hunt":  `go test $race -count="$COUNT" -run "$RUN"`,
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
		file := filepath.Base(f)
		text := workflowText(t, file)
		jobs, names := workflowJobs(t, file)
	job:
		for _, j := range names {
			name := file + "/" + j
			made, tested, deleted := -1, -1, -1
			run, known := testStep[name]
			if windowsJob(text, jobs[j]) {
				windows++
				if !known {
					t.Errorf("%s runs on Windows, and this test does not know its step that runs the tests", name)
					continue job
				}
			} else {
				if strings.Contains(jobs[j], "TESTENV_OTHER_ACCOUNT_PASSWORD") || strings.Contains(jobs[j], "$pw") {
					t.Errorf("%s runs on no Windows runner, and names the second account's password", name)
				}
				continue
			}
			for i, s := range jobSteps(t, name, jobs[j]) {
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
	}
	if windows != len(testStep) {
		t.Errorf("%d jobs run on Windows, and want the %d this test knows", windows, len(testStep))
	}
}

// TestTheTestWorkflowRunsOnEveryRunnerTheREADMECallsTested holds the runners to the README's
// table: test.yml's matrix, every pull request's run, is the runners the table calls tested;
// daily.yml's suite matrix, and the runners a hunt may pick, are those and the runners it calls
// tested daily, arm64 and Intel macOS. Each matrix runs every job to its end whatever another
// does. A pull request lands on test.yml's run, since the pre-push hook runs the leak tier alone.
//
// What it costs when this fails: the README calls a system tested that no job tests, a pull
// request lands with no run on a system the README names, or one red job cancels the others and
// hides what they would have shown.
func TestTheTestWorkflowRunsOnEveryRunnerTheREADMECallsTested(t *testing.T) {
	t.Parallel()
	tested, daily := readmeRunners(t, "tested"), readmeRunners(t, "tested daily")
	if len(tested) == 0 || len(daily) == 0 {
		t.Fatalf("the README's table calls %q tested and %q tested daily, and wants some of each", tested, daily)
	}
	sorted := func(s []string) []string { s = slices.Clone(s); slices.Sort(s); return s }
	pr, _ := workflowJobs(t, "test.yml")
	if got, _ := yamlList(pr["test"], "        ", "os"); !slices.Equal(sorted(got), sorted(tested)) {
		t.Errorf("test.yml's os matrix is %q, and the README calls %q tested", got, tested)
	}
	if !strings.Contains(pr["test"], "\n      fail-fast: false\n") {
		t.Error("test.yml: its matrix is not fail-fast: false")
	}
	all := sorted(slices.Concat(tested, daily))
	jobs, _ := workflowJobs(t, "daily.yml")
	if got, _ := yamlList(jobs["suite"], "        ", "os"); !slices.Equal(sorted(got), all) {
		t.Errorf("daily.yml's suite matrix is %q, and the README calls %q tested", got, all)
	}
	if !strings.Contains(jobs["suite"], "\n      fail-fast: false\n") {
		t.Error("daily.yml: its suite matrix is not fail-fast: false")
	}
	_, input, _ := strings.Cut(workflowText(t, "daily.yml"), "\n      os:\n")
	if got, _ := yamlList("\n"+input, "        ", "options"); !slices.Equal(sorted(got), all) {
		t.Errorf("daily.yml's hunt may pick %q, and the README calls %q tested", got, all)
	}
}

// TestTheDailyRunRunsWhatThePullRequestsRunLeavesOut holds daily.yml to its shape: it starts on a
// schedule and by hand alone; a scheduled day on which main has not moved since the last green
// scheduled run runs govulncheck alone, which runs every day, moved or not; the suite job runs
// task suite, the tests release runs; shuffle runs it three times; every fuzz test of the module
// is fuzzed; the hunt runs on a person's word alone. What a person types reaches a shell through
// env alone, never pasted into a script, and the hunt takes a count of digits and a package of
// ./ alone. One daily run of a ref at a time, never cancelled.
//
// What it costs when this fails: the tests a pull request leaves out run nowhere; a new fuzz test
// is never fuzzed; an advisory turns main red and no run says so, since main did not move; or a
// person's input runs as shell in a job with a token.
func TestTheDailyRunRunsWhatThePullRequestsRunLeavesOut(t *testing.T) {
	t.Parallel()
	text := workflowText(t, "daily.yml")
	jobs, _ := workflowJobs(t, "daily.yml")
	for _, want := range []struct{ what, re string }{
		{"starts on a schedule and by hand alone", `(?m)^on:\n  schedule:\n    - cron: '[0-9 *]+'\n  workflow_dispatch:\n    inputs:\n`},
		{"is one run of a ref at a time, never cancelled", `(?m)^concurrency:\n  group: daily-\$\{\{ github\.ref \}\}\n  cancel-in-progress: false\n`},
		{"asks whether main moved on a schedule alone", `if \[ "\$EVENT" != schedule \]; then\n(?: +.*\n)*? +echo "moved=true" >> "\$GITHUB_OUTPUT"\n`},
		{"compares main with the last green scheduled run", `gh api "\$runs\?event=schedule&status=success&per_page=1"`},
	} {
		if !regexp.MustCompile(want.re).MatchString(text) {
			t.Errorf("daily.yml: it does not hold that it %s (/%s/)", want.what, want.re)
		}
	}
	for job, want := range map[string]string{
		"suite":   "run: go tool -modfile=tools/task.mod task suite\n",
		"shuffle": "for round in 1 2 3; do\n",
		"fuzz":    "-fuzztime 10m",
		"vuln":    "run: go tool -modfile=tools/task.mod task --force vuln\n",
		"hunt":    `go test $race -count="$COUNT" -run "$RUN"`,
	} {
		if !strings.Contains(jobs[job], want) {
			t.Errorf("daily.yml's job %s does not hold %q", job, want)
		}
		moved := strings.HasPrefix(jobs[job], "    needs: moved\n    if: >-\n      needs.moved.outputs.moved == 'true' &&\n")
		if moved != (job == "suite" || job == "shuffle" || job == "fuzz") {
			t.Errorf("daily.yml's job %s waits on main's move: %v, and want the suite, shuffle and fuzz alone to", job, moved)
		}
	}
	if !strings.Contains(jobs["shuffle"], "go tool -modfile=tools/task.mod task suite || red=1\n") {
		t.Error("daily.yml's shuffle does not run task suite each round")
	}
	if !strings.HasPrefix(jobs["hunt"], "    if: ${{ inputs.only == 'hunt' }}\n") {
		t.Error("daily.yml's hunt does not run on a person's word alone")
	}
	for _, want := range []string{
		"case \"$COUNT\" in ''|*[!0-9]*) echo",
		"case \"$PACKAGE\" in\n            ./*) ;;\n            *) echo",
		"if [ -z \"$RUN\" ]; then",
	} {
		if !strings.Contains(jobs["hunt"], want) {
			t.Errorf("daily.yml's hunt does not check its input with %q", want)
		}
	}
	// An expression that reads an input is the value of an if, a runner, a ref or an env
	// variable, and nothing else.
	reads := regexp.MustCompile(`^(?:if|runs-on|ref|[A-Z][A-Z_]*): \$\{\{ `)
	for line := range strings.Lines(text) {
		code := strings.TrimSpace(line)
		if strings.Contains(code, "${{") && strings.Contains(code, "inputs.") && !reads.MatchString(code) {
			t.Errorf("daily.yml reads an input outside an if, a runner, a ref or env: %s", code)
		}
	}
	fuzzes := regexp.MustCompile(`(?m)^ +run: go test -run '\^\$' -fuzz '\^(Fuzz[A-Za-z0-9_]+)\$' -fuzztime 10m \./([a-z/]*)$`).FindAllStringSubmatch(jobs["fuzz"], -1)
	var fuzzed []string
	for _, m := range fuzzes {
		fuzzed = append(fuzzed, m[2]+m[1])
	}
	var all []string
	err := filepath.WalkDir(".", func(path string, d os.DirEntry, err error) error {
		if err != nil {
			return err
		}
		if d.IsDir() && path != "." && (strings.HasPrefix(d.Name(), ".") || d.Name() == "testdata") {
			return filepath.SkipDir
		}
		if d.IsDir() || !strings.HasSuffix(path, "_test.go") {
			return nil
		}
		raw, err := os.ReadFile(path)
		if err != nil {
			return err
		}
		for _, m := range regexp.MustCompile(`(?m)^func (Fuzz[A-Za-z0-9_]+)\(f \*testing\.F\)`).FindAllStringSubmatch(string(raw), -1) {
			all = append(all, filepath.ToSlash(filepath.Dir(path))+"/"+m[1])
		}
		return nil
	})
	if err != nil {
		t.Fatal(err)
	}
	slices.Sort(fuzzed)
	slices.Sort(all)
	if len(all) == 0 || !slices.Equal(fuzzed, all) {
		t.Errorf("daily.yml fuzzes %q, and the module's fuzz tests are %q", fuzzed, all)
	}
}

// TestTheVerdictNeedsEveryJobOfTheRun holds test.yml's verdict job, the one check the main
// branch's ruleset requires beside public-text: it runs whatever the jobs before it did, needs
// every other job of the run, and is red unless each ended green.
//
// What it costs when this fails: a job added to the run is left out of the verdict, and a pull
// request lands with it red; or the verdict is skipped when a job fails, and a skipped required
// check reads as no check.
func TestTheVerdictNeedsEveryJobOfTheRun(t *testing.T) {
	t.Parallel()
	jobs, names := workflowJobs(t, "test.yml")
	others := slices.DeleteFunc(slices.Clone(names), func(n string) bool { return n == "verdict" })
	want := "    if: always()\n    needs: [" + strings.Join(others, ", ") + "]\n"
	if !strings.HasPrefix(jobs["verdict"], want) {
		t.Errorf("test.yml's verdict job does not start %q", want)
	}
	for _, s := range []string{
		"RESULTS: ${{ toJSON(needs) }}\n",
		`select(.value.result != "success")`,
		`if [ -n "$red" ]; then`,
	} {
		if !strings.Contains(jobs["verdict"], s) {
			t.Errorf("test.yml's verdict job does not hold %q", s)
		}
	}
}

// TestCISkipsWhatTheTestTierLeavesToRelease holds test.yml's go test to the test tier's own
// -skip, testTierSkip: one skip= line in the workflow, then any skip+= lines, as
// TestCILinesAreUnder100Characters wants once the names outgrow one line, their pieces in order
// the tier's names and no other; and the one go test run that takes it. Those tests run in
// release's tests, which daily.yml runs through task suite on every runner the README calls
// tested, so CI's run of a pull request is the test tier's, held to its line.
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
// or of listen. Release's skip names none of them, and daily.yml's suite job runs release's
// tests on macos-latest, so every one runs on darwin every day main moves.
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
	daily, _ := workflowJobs(t, "daily.yml")
	if runners, _ := yamlList(daily["suite"], "        ", "os"); !slices.Contains(runners, "macos-latest") ||
		!strings.Contains(daily["suite"], "run: go tool -modfile=tools/task.mod task suite\n") {
		t.Error("daily.yml's suite job does not run task suite on macos-latest")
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
