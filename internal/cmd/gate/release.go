package main

import (
	"errors"
	"fmt"
	"io"
	"io/fs"
	"net/url"
	"os"
	"path/filepath"
	"strings"
)

// history is red, saying why, where the tree has no history of its own for gitleaks git to scan:
// gitleaks passes, having scanned 0 commits, where git reads no history, as in a tree taken from
// a tarball or a .git it may not read. git's own exit decides each question.
func (g gate) history(_ []string) int {
	why := ""
	top := g.command(nil, "git", "rev-parse", "--show-cdup")
	var out strings.Builder
	top.Stdout, top.Stderr = &out, io.Discard
	switch {
	case top.Run() != nil:
		why = "git reads no repository here (no .git, or one it may not read)"
	case strings.TrimSpace(out.String()) != "":
		why = "the repository git reads is a folder above this tree, not the tree's own"
	case g.quiet("git", "rev-parse", "--verify", "--quiet", "HEAD^{commit}") != nil:
		why = "the repository has no commit"
	}
	if why != "" {
		fmt.Fprintf(g.stderr, "secrets: no history to scan: %s, and gitleaks would pass having scanned 0 commits. secrets-tree scans the tree alone.\n", why)
		return 1
	}
	return 0
}

// tags is red where the repository holds no v tag: apigate passes with no breaks to hold where
// it finds none, so api fails closed here, on a clone that fetched no tag.
func (g gate) tags(_ []string) int {
	out, err := g.output("git", "tag", "--list", "v*")
	if err != nil {
		return g.code("api", err)
	}
	return g.tagsFrom(out)
}

// tagsFrom is tags' verdict on list, what git tag --list 'v*' printed.
func (g gate) tagsFrom(list string) int {
	if strings.TrimSpace(list) == "" {
		fmt.Fprintln(g.stderr, "api: the repository holds no v tag, so no last tag to hold the breaks to, and apigate would pass with none: fetch the tags (git fetch --tags)")
		return 1
	}
	return 0
}

// version is red where VERSION is not one tag such as v0.1.0, the whole value.
func (g gate) version(_ []string) int {
	if v := g.getenv("VERSION"); !isVersion(v) {
		fmt.Fprintf(g.stdout, "the version is \"%s\", and wants one tag such as v0.1.0\n", v)
		return 1
	}
	return 0
}

// isVersion is whether v is v and three numbers, dot-separated, each with no leading zero: the
// whole value, so a second line or a byte after the third number is not one.
func isVersion(v string) bool {
	rest, ok := strings.CutPrefix(v, "v")
	if !ok {
		return false
	}
	parts := strings.Split(rest, ".")
	if len(parts) != 3 {
		return false
	}
	for _, p := range parts {
		if p == "" || (len(p) > 1 && p[0] == '0') || strings.Trim(p, "0123456789") != "" {
			return false
		}
	}
	return true
}

// gorelease runs the program after --, gorelease, against the last tag below VERSION: a shallow
// clone may hold no tag at all, so it is red, not "no tag yet"; where the repository holds no v
// tag but VERSION, gorelease takes -base=none, which checks VERSION's form and compares nothing;
// otherwise git describe must find a v tag below VERSION in HEAD's history, or it is red, and
// gorelease finds its base itself.
func (g gate) gorelease(args []string) int {
	set := g.flags("gorelease")
	if set.Parse(args) != nil {
		return 2
	}
	prog, ok := g.program("gorelease", set)
	if !ok {
		return 2
	}
	v := g.getenv("VERSION")
	if g.version(nil) != 0 {
		return 1
	}
	if shallow, err := g.output("git", "rev-parse", "--is-shallow-repository"); err != nil || strings.TrimSpace(shallow) != "false" {
		fmt.Fprintln(g.stderr, "gorelease: the repository is a shallow clone, so the last tag cannot be told from no tag; fetch it whole (git fetch --unshallow --tags)")
		return 1
	}
	tags, err := g.output("git", "tag", "--list", "v*")
	if err != nil {
		return g.code("gorelease", err)
	}
	if !hasOther(strings.Fields(tags), v) {
		fmt.Fprintf(g.stdout, "gorelease: no tag yet, %s's own aside, so no base to compare with; %s's form is checked alone\n", v, v)
		return g.code("gorelease", g.command(nil, append(prog, "-base=none", "-version="+v)...).Run())
	}
	describe := g.command(nil, "git", "describe", "--tags", "--abbrev=0", "--match", "v*", "--exclude", v, "HEAD")
	describe.Stdout = io.Discard
	if describe.Run() != nil {
		fmt.Fprintf(g.stderr, "gorelease: git describe finds no v tag below %s from HEAD, though the repository has tags: a shallow clone, or a branch the tags are not on\n", v)
		return 1
	}
	env, done, err := g.ownTagAside(strings.Fields(tags), v)
	if err != nil {
		fmt.Fprintf(g.stderr, "gorelease: %v\n", err)
		return 1
	}
	code := g.code("gorelease", g.command(env, append(prog, "-version="+v)...).Run())
	if err := done(); err != nil {
		fmt.Fprintf(g.stderr, "gorelease: %v\n", err)
		return 1
	}
	return code
}

// ownTagAside is gorelease's GOPROXY with VERSION's own tag set aside. gorelease refuses a version
// the module already has, and asks the proxy which it has (go list -m -versions): at the tag's own
// release tier, the proxy may already list VERSION, and gorelease is red on the release it is
// there to check. So the module's version list comes first from a file proxy that lists every v
// tag but VERSION, and every other request falls through to the GOPROXY go already uses, so the
// base release still comes from there. done removes the file proxy, and the step is red if it
// cannot.
func (g gate) ownTagAside(tags []string, v string) (env []string, done func() error, err error) {
	mod, err := g.output("go", "list", "-m")
	if err != nil {
		return nil, nil, fmt.Errorf("go list -m: %w", err)
	}
	proxy, err := g.output("go", "env", "GOPROXY")
	if err != nil {
		return nil, nil, fmt.Errorf("go env GOPROXY: %w", err)
	}
	return versionsAside(os.TempDir(), strings.TrimSpace(mod), tags, v, strings.TrimSpace(proxy))
}

// versionsAside writes, in a new folder under dir, a file proxy whose version list for mod is
// tags without v, and is the GOPROXY that reads it first and falls through to proxy.
func versionsAside(dir, mod string, tags []string, v, proxy string) (env []string, done func() error, err error) {
	if mod == "" || strings.ContainsAny(mod, " \n") {
		return nil, nil, fmt.Errorf("go list -m names %q, not one module", mod)
	}
	if proxy == "" {
		return nil, nil, errors.New("go env GOPROXY is empty, so no proxy to fall through to")
	}
	root, err := os.MkdirTemp(dir, "gorelease-proxy-")
	if err != nil {
		return nil, nil, fmt.Errorf("the file proxy's folder: %w", err)
	}
	done = func() error {
		if err := os.RemoveAll(root); err != nil {
			return fmt.Errorf("removing the file proxy: %w", err)
		}
		return nil
	}
	var versions strings.Builder
	for _, t := range tags {
		if t != v && strings.HasPrefix(t, "v") {
			versions.WriteString(t + "\n")
		}
	}
	if err := writeList(filepath.Join(root, filepath.FromSlash(escapePath(mod)), "@v"), versions.String()); err != nil {
		return nil, nil, errors.Join(err, done())
	}
	path := filepath.ToSlash(root)
	if !strings.HasPrefix(path, "/") {
		path = "/" + path // a Windows path, C:/...
	}
	first := (&url.URL{Scheme: "file", Path: path}).String()
	return []string{"GOPROXY=" + first + "," + proxy}, done, nil
}

// writeList writes versions as the list file in the proxy folder at.
func writeList(at, versions string) error {
	if err := os.MkdirAll(at, 0o700); err != nil {
		return fmt.Errorf("the file proxy's folder: %w", err)
	}
	if err := os.WriteFile(filepath.Join(at, "list"), []byte(versions), 0o600); err != nil {
		return fmt.Errorf("the file proxy's version list: %w", err)
	}
	return nil
}

// escapePath is a module path as a proxy names it: each capital letter as ! and its small letter.
func escapePath(mod string) string {
	var b strings.Builder
	for _, r := range mod {
		if 'A' <= r && r <= 'Z' {
			b.WriteByte('!')
			r += 'a' - 'A'
		}
		b.WriteRune(r)
	}
	return b.String()
}

// hasOther is whether tags holds a tag but v.
func hasOther(tags []string, v string) bool {
	for _, t := range tags {
		if t != v {
			return true
		}
	}
	return false
}

// changelog runs the program after --, changie: CHANGELOG.md must be what changie merge writes,
// and VERSION must have its notes, .changes/<version>.md, or else what changie batch would make
// of the unreleased entries is printed, changie failing where there are none.
func (g gate) changelog(args []string) int {
	set := g.flags("changelog")
	if set.Parse(args) != nil {
		return 2
	}
	prog, ok := g.program("changelog", set)
	if !ok {
		return 2
	}
	v := g.getenv("VERSION")
	if g.version(nil) != 0 {
		return 1
	}
	merged, err := g.output(append(prog, "merge", "--dry-run")...)
	if err != nil {
		return g.code("changelog", err)
	}
	have, err := os.ReadFile("CHANGELOG.md")
	if err != nil {
		fmt.Fprintf(g.stderr, "changelog: %v\n", err)
		return 1
	}
	if merged != string(have) {
		fmt.Fprint(g.stdout, firstDifference(merged, string(have)))
		fmt.Fprintln(g.stdout, "CHANGELOG.md is not what changie merge writes")
		return 1
	}
	notes := ".changes/" + v + ".md"
	if _, err := os.Stat(notes); err == nil {
		fmt.Fprintf(g.stdout, "the notes of %s: %s\n", v, notes)
		return 0
	} else if !errors.Is(err, fs.ErrNotExist) {
		fmt.Fprintf(g.stderr, "changelog: %v\n", err)
		return 1
	}
	return g.code("changelog", g.command(nil, append(prog, "batch", v, "--dry-run")...).Run())
}

// firstDifference says where want, what changie merge writes, and have, CHANGELOG.md, first
// differ: the line's number and each side's line, or that one side ends first.
func firstDifference(want, have string) string {
	w, h := strings.Split(want, "\n"), strings.Split(have, "\n")
	for i := range min(len(w), len(h)) {
		if w[i] != h[i] {
			return fmt.Sprintf("line %d:\n- changie merge: %s\n+ CHANGELOG.md:  %s\n", i+1, w[i], h[i])
		}
	}
	return fmt.Sprintf("changie merge writes %d lines, and CHANGELOG.md holds %d\n", len(w), len(h))
}
