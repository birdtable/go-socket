package gosocket_test

import (
	"fmt"
	"go/ast"
	"go/parser"
	"go/token"
	"io/fs"
	"os"
	"path/filepath"
	"regexp"
	"slices"
	"strings"
	"testing"
)

// TestTheREADMEShowsTheExampleAsItIs fails when the Go block in README.md is not Example in
// example_test.go, from func to its closing brace: the README's example is the function go test
// runs and checks against its Output line.
func TestTheREADMEShowsTheExampleAsItIs(t *testing.T) {
	t.Parallel()
	readme, err := os.ReadFile("README.md")
	if err != nil {
		t.Fatal(err)
	}
	_, rest, ok := strings.Cut(string(readme), "\n```go\n")
	block, _, closed := strings.Cut(rest, "\n```\n")
	if !ok || !closed {
		t.Fatal("README.md has no Go block")
	}

	src, err := os.ReadFile("example_test.go")
	if err != nil {
		t.Fatal(err)
	}
	fset := token.NewFileSet()
	f, err := parser.ParseFile(fset, "example_test.go", src, parser.SkipObjectResolution)
	if err != nil {
		t.Fatal(err)
	}
	var fn string
	for _, d := range f.Decls {
		if d, ok := d.(*ast.FuncDecl); ok && d.Recv == nil && d.Name.Name == "Example" {
			fn = string(src[fset.Position(d.Pos()).Offset:fset.Position(d.End()).Offset])
		}
	}
	if fn == "" {
		t.Fatal("example_test.go has no func Example")
	}
	if block != fn {
		t.Errorf("README.md's Go block is not Example in example_test.go:\n--- README.md\n%s\n--- example_test.go\n%s", block, fn)
	}
}

// link is a Markdown link's target, or an HTML src or srcset; code is a fenced block or a code
// span, where a call such as New[S, T](noun) reads as a link and is not one.
var (
	link = regexp.MustCompile(`\]\(([^)\s]+)\)|\bsrc(?:set)?="([^"]+)"`)
	code = regexp.MustCompile("(?s)```.*?```|`[^`]*`")
)

// TestEveryREADMELinkIntoTheTreeResolves fails for a link in a README.md, in the root or a
// package folder, in CONTRIBUTING.md or SECURITY.md, or in a note in docs/ if there is one, to a
// file or folder of the tree that is not there. A link that names a scheme or only an anchor is
// not the tree's and is not read.
func TestEveryREADMELinkIntoTheTreeResolves(t *testing.T) {
	t.Parallel()
	readmes, err := fs.Glob(os.DirFS("."), "*/README.md")
	if err != nil {
		t.Fatal(err)
	}
	notes, err := fs.Glob(os.DirFS("."), "docs/*.md")
	if err != nil {
		t.Fatal(err)
	}
	for _, r := range append(append([]string{"README.md", "CONTRIBUTING.md", "SECURITY.md"}, readmes...), notes...) {
		b, err := os.ReadFile(r)
		if err != nil {
			t.Fatal(err)
		}
		n := 0
		for _, m := range link.FindAllStringSubmatch(code.ReplaceAllString(string(b), ""), -1) {
			target, _, _ := strings.Cut(m[1]+m[2], "#")
			if target == "" || strings.Contains(target, "://") || strings.HasPrefix(target, "mailto:") {
				continue
			}
			n++
			if _, err := os.Stat(filepath.Join(filepath.Dir(r), filepath.FromSlash(target))); err != nil {
				t.Errorf("%s links to %s, which is not in the tree: %v", r, m[1]+m[2], err)
			}
		}
		t.Logf("%s: %d links into the tree", r, n)
	}
}

// TestTheREADMEsPackagesNameEveryPackageAndWhatItIsBuiltOn holds README.md's Packages section to
// the module: its table has one row for each public package, those outside internal/ with Go
// files that are not tests or a command, and no other; each row names every direct require of
// go.mod that its package imports on any system, and the package's doc names it too, beside the
// words "built on"; a direct require no public package imports is named under the table; and
// every module the section links to is a direct require, or go-socket's own.
//
// What it costs when this fails: a reader picks go-socket from a table that leaves out a package,
// or a module it pulls in; or a page claims a module go-socket no longer uses.
func TestTheREADMEsPackagesNameEveryPackageAndWhatItIsBuiltOn(t *testing.T) {
	t.Parallel()
	readme, err := os.ReadFile("README.md")
	if err != nil {
		t.Fatal(err)
	}
	section, ok := readmeSection(string(readme), "Packages")
	if !ok {
		t.Fatal("README.md has no ## Packages section")
	}
	rows := map[string]string{}
	var under strings.Builder
	for line := range strings.Lines(section) {
		if m := packageRow.FindStringSubmatch(line); m != nil {
			rows[m[1]] = line
		} else {
			under.WriteString(line)
		}
	}
	requires := directRequires(t)
	pkgs := publicPackages(t)

	imported := map[string]bool{}
	for _, p := range pkgs {
		row, ok := rows[p.path]
		if !ok {
			t.Errorf("README.md's Packages table has no row for %s", p.path)
		}
		delete(rows, p.path)
		if !strings.Contains(strings.ToLower(p.doc), "built on") {
			t.Errorf("%s's package doc does not say what it is built on", p.path)
		}
		for _, mod := range requires {
			if !p.imports(mod) {
				continue
			}
			imported[mod] = true
			if !strings.Contains(strings.ToLower(row), moduleKey(mod)) {
				t.Errorf("README.md's Packages row for %s does not name %s, which it imports", p.path, mod)
			}
			if !strings.Contains(strings.ToLower(p.doc), moduleKey(mod)) {
				t.Errorf("%s's package doc does not name %s, which it imports", p.path, mod)
			}
		}
	}
	for path := range rows {
		t.Errorf("README.md's Packages table has a row for %s, which is not a public package", path)
	}
	for _, mod := range requires {
		if !imported[mod] && !strings.Contains(strings.ToLower(under.String()), moduleKey(mod)) {
			t.Errorf("README.md's Packages section does not name %s, a direct require no public package imports, under the table", mod)
		}
	}
	for _, m := range moduleLink.FindAllStringSubmatch(section, -1) {
		target := strings.ToLower(m[1])
		if strings.HasPrefix(target, "github.com/birdtable/go-socket") {
			continue
		}
		if !slices.ContainsFunc(requires, func(mod string) bool { return strings.HasSuffix(target, moduleKey(mod)) }) {
			t.Errorf("README.md's Packages section links to %s, which is not a direct require", m[1])
		}
	}
	t.Logf("README.md: %d packages, %d direct requires", len(pkgs), len(requires))
}

var (
	// packageRow is a row of the Packages table, and the package it names.
	packageRow = regexp.MustCompile("^\\| \\[`[^`]+`\\]\\(https://pkg\\.go\\.dev/(github\\.com/birdtable/go-socket/[^)]+)\\) \\|")
	// moduleLink is a link to a module's page, on GitHub or pkg.go.dev, as host and path.
	moduleLink = regexp.MustCompile(`\]\(https://(?:pkg\.go\.dev/)?((?:github\.com|golang\.org)/[^)#\s]+)\)`)
	// majorSuffix is a module path's /vN, from v2 on.
	majorSuffix = regexp.MustCompile(`/v[2-9][0-9]*$`)
)

// readmeSection is the text of the ## section named name in a README, to the next ## heading.
func readmeSection(readme, name string) (string, bool) {
	_, rest, ok := strings.Cut(readme, "\n## "+name+"\n")
	if !ok {
		return "", false
	}
	section, _, _ := strings.Cut(rest, "\n## ")
	return section, true
}

// moduleKey is how a page names the module at path, lowercased: its last two elements, without a
// major version's suffix, as coreos/go-systemd for github.com/coreos/go-systemd/v22, or x/sys for
// golang.org/x/sys.
func moduleKey(path string) string {
	parts := strings.Split(majorSuffix.ReplaceAllString(strings.ToLower(path), ""), "/")
	return strings.Join(parts[max(len(parts)-2, 0):], "/")
}

// directRequires is every module go.mod requires and does not mark indirect.
func directRequires(t *testing.T) []string {
	t.Helper()
	b, err := os.ReadFile("go.mod")
	if err != nil {
		t.Fatal(err)
	}
	var mods []string
	block := false
	for line := range strings.Lines(string(b)) {
		line = strings.TrimSpace(line)
		switch {
		case line == "require (":
			block = true
			continue
		case block && line == ")":
			block = false
			continue
		case strings.HasPrefix(line, "require "):
			line = strings.TrimPrefix(line, "require ")
		case !block:
			continue
		}
		if f := strings.Fields(line); len(f) >= 2 && !strings.HasSuffix(line, "// indirect") {
			mods = append(mods, f[0])
		}
	}
	if len(mods) == 0 {
		t.Fatal("go.mod requires no module directly")
	}
	return mods
}

// pkg is a public package: its import path, its doc as every file's package comment says it, and
// every import of its Go files that are not tests, on every system.
type pkg struct {
	path    string
	doc     string
	imports func(module string) bool
}

// publicPackages is every package of the module outside internal/ and testdata, with Go files
// that are not tests, and not a command, read from the tree whatever its build tags say.
func publicPackages(t *testing.T) []pkg {
	t.Helper()
	var pkgs []pkg
	err := filepath.WalkDir(".", func(path string, d fs.DirEntry, err error) error {
		if err != nil || !d.IsDir() {
			return err
		}
		name := d.Name()
		if path != "." && (name == "internal" || name == "testdata" || strings.HasPrefix(name, ".") || strings.HasPrefix(name, "_")) {
			return filepath.SkipDir
		}
		if _, err := os.Stat(filepath.Join(path, "go.mod")); path != "." && err == nil {
			return filepath.SkipDir
		}
		files, err := filepath.Glob(filepath.Join(path, "*.go"))
		if err != nil {
			return fmt.Errorf("the Go files of %s: %w", path, err)
		}
		var doc strings.Builder
		var imports []string
		command, found := false, false
		for _, file := range files {
			if strings.HasSuffix(file, "_test.go") {
				continue
			}
			f, err := parser.ParseFile(token.NewFileSet(), file, nil, parser.ParseComments|parser.ImportsOnly)
			if err != nil {
				return fmt.Errorf("parse %s: %w", file, err)
			}
			found = true
			command = command || f.Name.Name == "main"
			if f.Doc != nil {
				doc.WriteString(f.Doc.Text())
			}
			for _, s := range f.Imports {
				imports = append(imports, strings.Trim(s.Path.Value, `"`))
			}
		}
		if found && !command {
			pkgs = append(pkgs, pkg{
				path: strings.TrimSuffix("github.com/birdtable/go-socket/"+filepath.ToSlash(path), "/."),
				doc:  doc.String(),
				imports: func(module string) bool {
					return slices.ContainsFunc(imports, func(i string) bool { return i == module || strings.HasPrefix(i, module+"/") })
				},
			})
		}
		return nil
	})
	if err != nil {
		t.Fatal(err)
	}
	if len(pkgs) == 0 {
		t.Fatal("the module has no public package")
	}
	return pkgs
}
