package gosocket_test

import (
	"io/fs"
	"os"
	"path/filepath"
	"regexp"
	"strings"
	"testing"
)

// exclusionRules is each rule of .golangci.yml's linters exclusions, as its fields' raw lines: a
// rule is a list item under the exclusions' rules:, and its fields are the item's lines.
func exclusionRules(t *testing.T) []map[string]string {
	t.Helper()
	raw, err := os.ReadFile(".golangci.yml")
	if err != nil {
		t.Fatal(err)
	}
	_, after, ok := strings.Cut(string(raw), "\n  exclusions:\n")
	if !ok {
		t.Fatal(".golangci.yml has no exclusions")
	}
	_, list, ok := strings.Cut(after, "\n    rules:\n")
	if !ok {
		t.Fatal(".golangci.yml's exclusions have no rules")
	}
	field := regexp.MustCompile(`^      (?:- |  )([a-z-]+): (.*)$`)
	var rules []map[string]string
	for line := range strings.Lines(list) {
		line = strings.TrimRight(line, "\r\n")
		m := field.FindStringSubmatch(line)
		if m == nil {
			continue
		}
		if strings.HasPrefix(line, "      - ") {
			rules = append(rules, map[string]string{})
		}
		if len(rules) > 0 {
			rules[len(rules)-1][m[1]] = m[2]
		}
	}
	return rules
}

// The peer-identity register's third excepted proc, CreateProcessWithLogonW, starts a process as
// another account, so it is a test file's alone: each of .golangci.yml's exclusions that excepts it
// names a _test.go path, and there are two, its Call line and its acquisition; the register's row
// of the excepted procs' names holds it, so its variable is used on its Call line alone; and no Go
// file of the module but a test's names it. Every peer-identity exclusion names a path and one of
// the three procs on its source line, so a fourth proc is not excepted without this test changing.
//
// What it costs when this fails: a file the package builds, which every program that imports
// go-socket runs, gains a call that starts a process as another account from a password, with its
// lint exception in place, and no review of the register sees it.
func TestTheThirdProcIsATestFilesAlone(t *testing.T) {
	t.Parallel()
	procs := regexp.MustCompile(`(impersonateNamedPipeClient|createRestrictedToken|createProcessWithLogon)`)
	third := 0
	for _, r := range exclusionRules(t) {
		if !strings.HasPrefix(r["text"], `"security \\(peer-identity\\)`) {
			continue
		}
		m := procs.FindStringSubmatch(r["source"])
		if r["path"] == "" || r["path-except"] != "" || m == nil {
			t.Errorf("a peer-identity exclusion names no one path, or none of the three procs on its source line: %q", r)
			continue
		}
		if m[1] != "createProcessWithLogon" {
			continue
		}
		third++
		if !strings.HasSuffix(r["path"], `_test\.go$`) {
			t.Errorf("an exclusion of createProcessWithLogon names the path %s, and want a _test.go file's alone", r["path"])
		}
	}
	if third != 2 {
		t.Errorf("%d peer-identity exclusions name createProcessWithLogon, and want two: its Call line and its acquisition", third)
	}
	raw, err := os.ReadFile(".golangci.yml")
	if err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(string(raw), "\n        - pattern: ^(peer\\.)?(impersonateNamedPipeClient|createRestrictedToken|createProcessWithLogon)$\n") {
		t.Error("the register's row of the excepted procs' names does not name the three, createProcessWithLogon among them")
	}
	read := 0
	err = filepath.WalkDir(".", func(path string, d fs.DirEntry, err error) error {
		if err != nil {
			return err
		}
		if d.IsDir() {
			if d.Name() == ".git" {
				return filepath.SkipDir
			}
			return nil
		}
		if filepath.Ext(path) != ".go" || strings.HasSuffix(path, "_test.go") {
			return nil
		}
		b, err := os.ReadFile(path)
		if err != nil {
			return err
		}
		read++
		if strings.Contains(strings.ToLower(string(b)), "createprocesswithlogon") {
			t.Errorf("%s names CreateProcessWithLogonW, and is no test's file", path)
		}
		return nil
	})
	if err != nil {
		t.Fatal(err)
	}
	if read < 30 {
		t.Fatalf("read %d Go files that are no test's, and the module has more: the walk missed its folders", read)
	}
}
