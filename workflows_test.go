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
// shape a public library's CI keeps: every action it uses is pinned by a full commit sha, but
// birdtable/ci's own, which may be at main (see pinnedOrOurMain), its token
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
	for _, f := range files {
		name := filepath.Base(f)
		text := workflowText(t, name)
		for line := range strings.Lines(text) {
			if _, uses, ok := strings.Cut(line, "uses:"); ok && !pinnedOrOurMain(uses) {
				t.Errorf("%s: %q is not pinned by a full commit sha", name, strings.TrimSpace(line))
			}
		}
		if !regexp.MustCompile(`(?m)^permissions:\n  contents: read\n`).MatchString(text) {
			t.Errorf("%s: its top-level permissions are not contents: read alone", name)
		}
		if strings.Contains(text, "write") || strings.Contains(text, "pull_request_target") || namesASecret(name, text) {
			t.Errorf("%s: it names write, pull_request_target or a secret", name)
		}
	}
}

// pinnedOrOurMain reports whether uses, the rest of a line after "uses:", is pinned by a full commit
// sha right after its own @, or is exactly birdtable/ci/<path>@main to the end of the line. No other
// owner, repository or branch may float.
func pinnedOrOurMain(uses string) bool {
	return regexp.MustCompile(`^ [^ #@]+@[0-9a-f]{40}( |$)`).MatchString(strings.TrimRight(uses, "\r\n")) ||
		regexp.MustCompile(`^ birdtable/ci/[A-Za-z0-9._/-]+@main$`).MatchString(strings.TrimRight(uses, "\r\n"))
}

// TestOnlyBirdtableCIMayFloatAtMain holds the pin guard above red on every floating ref but the one it
// allows.
//
// What it costs when this fails: a moved branch or tag of another's action runs in CI.
func TestOnlyBirdtableCIMayFloatAtMain(t *testing.T) {
	t.Parallel()
	sha := strings.Repeat("ab12", 10)
	for uses, want := range map[string]bool{
		" birdtable/ci/actions/verdict@main\n":                true,
		" birdtable/ci/.github/workflows/go-lib.yml@main\r\n": true,
		" actions/checkout@" + sha + " # v7\n":                true,
		" other/ci/actions/verdict@main\n":                    false,
		" birdtable/other/actions/verdict@main\n":             false,
		" birdtable/ci/actions/verdict@dev\n":                 false,
		" birdtable/ci/x@main-2\n":                            false,
		" evil/birdtable/ci/x@main\n":                         false,
		" actions/checkout@v7 # birdtable/ci/x@main\n":        false,
		" birdtable/ci/actions/verdict@main # later\n":        false,
		" actions/checkout@v7\n":                              false,
		" actions/checkout@v7 # was x@" + sha + "\n":          false,
	} {
		if got := pinnedOrOurMain(uses); got != want {
			t.Errorf("%q: pinnedOrOurMain = %v, and wants %v", uses, got, want)
		}
	}
}

// namesSecretBlock is the one secret a workflow here may pass: public-text.yml hands the called
// workflow the private names list, as own-ci.sh's names_secret accepts it, and nothing else.
var namesSecretBlock = regexp.MustCompile(`(?m)^    secrets:\n      names: \$\{\{ secrets\.PUBLIC_TEXT_NAMES \}\}\n`)

// namesASecret reports whether the workflow name, of that text, passes or reads a secret but the one
// namesSecretBlock gives public-text.yml: any other secret, secrets: inherit, a second key under
// secrets:, and the same secret in another file are all a secret named.
func namesASecret(name, text string) bool {
	if name == "public-text.yml" {
		if loc := namesSecretBlock.FindStringIndex(text); loc != nil {
			text = text[:loc[0]] + text[loc[1]:]
		}
	}
	return strings.Contains(text, "secrets.") || regexp.MustCompile(`(?m)^\s*secrets:`).MatchString(text)
}

// TestTheSecretGuardLetsThroughPublicTextsNamesAlone holds the guard above red on every secret but
// the one it allows.
//
// What it costs when this fails: a workflow takes a secret in a public library's CI and nothing says so.
func TestTheSecretGuardLetsThroughPublicTextsNamesAlone(t *testing.T) {
	t.Parallel()
	const names = "    secrets:\n      names: ${{ secrets.PUBLIC_TEXT_NAMES }}\n"
	for _, c := range []struct {
		what, file, text string
		want             bool
	}{
		{"the names secret in public-text.yml", "public-text.yml", "jobs:\n  public-text:\n" + names, false},
		{"no secret", "test.yml", "jobs:\n  ci:\n    uses: x\n", false},
		{"the names secret in another file", "test.yml", "jobs:\n  ci:\n" + names, true},
		{"another secret under names", "public-text.yml", "jobs:\n  public-text:\n    secrets:\n      names: ${{ secrets.OTHER }}\n", true},
		{"secrets: inherit", "public-text.yml", "jobs:\n  public-text:\n    secrets: inherit\n", true},
		{"a second key", "public-text.yml", "jobs:\n  public-text:\n" + names + "      token: ${{ secrets.TOKEN }}\n", true},
		{"the names secret twice", "public-text.yml", "jobs:\n  a:\n" + names + "  b:\n" + names, true},
	} {
		if got := namesASecret(c.file, c.text); got != c.want {
			t.Errorf("%s: namesASecret = %v, and wants %v", c.what, got, c.want)
		}
	}
}

// TestEveryWindowsJobMakesTheSecondAccountAndDeletesIt holds each workflow that runs a job on
// Windows to the second account peer's tests of one run as (peer/secondaccount_windows_test.go).
// release-tier.yml makes it in a step on Windows alone before the step that runs the tests, and a
// step after that one deletes it on every path and blanks its password. test.yml's ci job hands
// go-lib.yml .github/ci/prepare.sh and .github/ci/cleanup.sh, which go-lib runs before its tests
// and after them on every path, and on Windows alone those run .github/ci/second-account.ps1's
// make and delete. daily.yml's nightly job hands go-nightly.yml the same two files, which it runs
// as go-lib does. The password is masked before its first use, and named on five lines alone:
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
			secondAccountByCall(t, name, "go-release-proof", text)
		case "daily.yml":
			if !strings.Contains(text, "\n    uses: birdtable/ci/.github/workflows/go-nightly.yml@") {
				t.Error("daily.yml's nightly job does not call go-nightly.yml")
			}
			secondAccountByCall(t, name, "go-nightly", text)
		default:
			t.Errorf("%s runs a job on Windows, and this test does not know where it makes the second account", name)
		}
	}
	if windows != 3 {
		t.Errorf("%d workflows run a job on Windows, and want the 3 this test knows", windows)
	}
}

// secondAccountByCall fails t unless text, the workflow name, hands the workflow it calls
// .github/ci/prepare.sh and .github/ci/cleanup.sh, and names neither the second account's password
// nor its variable. secondAccountByGoLib holds the two scripts themselves, through test.yml.
func secondAccountByCall(t *testing.T, name, called, text string) {
	t.Helper()
	for _, want := range []string{"      prepare: .github/ci/prepare.sh\n", "      cleanup: .github/ci/cleanup.sh\n"} {
		if !strings.Contains(text, want) {
			t.Errorf("%s does not hand %s %q", name, called, strings.TrimSpace(want))
		}
	}
	if strings.Contains(text, "TESTENV_OTHER_ACCOUNT_PASSWORD") || strings.Contains(text, "$pw") {
		t.Errorf("%s names the second account's password", name)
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
