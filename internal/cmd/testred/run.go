package main

import (
	"bufio"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"slices"
	"strings"
)

// head and tail are how many of its first and last output lines each thing named prints: the
// first hold a panic's line, as at go test's timeout, and the last how it ended.
const (
	head = 10
	tail = 20
)

// event is one line of go test -json: a test's, a package's, or, with ImportPath, a build's.
type event struct {
	Action      string
	Package     string
	Test        string
	Output      string
	ImportPath  string
	FailedBuild string
}

// key names a test in its package; a package's own events have no Test.
type key struct{ pkg, test string }

// record is what the stream said of one test, package or build: the order it was first seen,
// its last end ("" while it runs), and its output.
type record struct {
	key    key
	order  int
	end    string
	output []string
}

// stream is a whole json stream, read: each test's, package's and build's record, and the lines
// that are not JSON.
type stream struct {
	records map[key]*record
	builds  map[string]*record
	notJSON []string
	seen    int
}

// run reads the file args names, writes what made the run red to stdout, or why it could not
// read it to stderr, and gives the exit code: 0 read, 2 not.
func run(args []string, stdout, stderr io.Writer) int {
	out, code := stdout, 0
	said, err := do(args)
	if err != nil {
		out, said, code = stderr, "testred: "+err.Error()+"\n", 2
	}
	if _, err := io.WriteString(out, said); err != nil {
		return 2
	}
	return code
}

// do reads the file args names and gives what testred says of it.
func do(args []string) (string, error) {
	if len(args) != 1 {
		return "", errors.New("usage: testred <go test -json file>")
	}
	root, err := os.OpenRoot(filepath.Dir(args[0]))
	if err != nil {
		return "", err
	}
	s, err := readIn(root, filepath.Base(args[0]))
	if cerr := root.Close(); err == nil {
		err = cerr
	}
	if err != nil {
		return "", err
	}
	return s.report(), nil
}

// readIn reads the stream in the file name in root.
func readIn(root *os.Root, name string) (*stream, error) {
	f, err := root.Open(name)
	if err != nil {
		return nil, err
	}
	s, err := read(f)
	if cerr := f.Close(); err == nil {
		err = cerr
	}
	return s, err
}

// read reads a go test -json stream, a line at a time.
func read(r io.Reader) (*stream, error) {
	s := &stream{records: map[key]*record{}, builds: map[string]*record{}}
	sc := bufio.NewScanner(r)
	sc.Buffer(make([]byte, 0, 64*1024), 64*1024*1024)
	for sc.Scan() {
		line := strings.TrimRight(sc.Text(), "\r")
		var e event
		if !strings.HasPrefix(line, "{") || json.Unmarshal([]byte(line), &e) != nil || e.Action == "" {
			if line != "" && !strings.HasPrefix(line, "hatch tests: ") {
				s.notJSON = append(s.notJSON, line)
			}
			continue
		}
		s.take(e)
	}
	if err := sc.Err(); err != nil {
		return nil, fmt.Errorf("reading the stream: %w", err)
	}
	return s, nil
}

// take adds one event to the stream's records.
func (s *stream) take(e event) {
	if e.ImportPath != "" {
		b := s.builds[e.ImportPath]
		if b == nil {
			b = &record{key: key{pkg: e.ImportPath}, order: s.next()}
			s.builds[e.ImportPath] = b
		}
		switch e.Action {
		case "build-output":
			b.output = append(b.output, strings.TrimRight(e.Output, "\r\n"))
		case "build-fail":
			b.end = "fail"
		}
		return
	}
	k := key{e.Package, e.Test}
	r := s.records[k]
	if r == nil {
		r = &record{key: k, order: s.next()}
		s.records[k] = r
	}
	switch e.Action {
	case "run", "start":
		// A test run again (-count) starts over.
		r.end = ""
	case "pass", "fail", "skip":
		r.end = e.Action
	case "output":
		r.output = append(r.output, strings.TrimRight(e.Output, "\r\n"))
	}
}

func (s *stream) next() int {
	s.seen++
	return s.seen
}

// report is what testred prints for the stream.
func (s *stream) report() string {
	var b strings.Builder
	named := 0
	for _, r := range s.sorted() {
		var title string
		switch {
		case r.key.test != "" && r.end == "fail" && !s.under(r.key, "fail"):
			title = fmt.Sprintf("testred: FAIL %s %s", r.key.pkg, r.key.test)
		case r.key.test != "" && r.end == "" && !s.under(r.key, ""):
			title = fmt.Sprintf("testred: NO END %s %s: it started and never ended", r.key.pkg, r.key.test)
		case r.key.test == "" && r.end == "fail" && !s.anyTest(r.key.pkg):
			title = fmt.Sprintf("testred: FAIL %s, the package, with no test of its failed", r.key.pkg)
		case r.key.test == "" && r.end == "" && !s.anyTest(r.key.pkg):
			title = fmt.Sprintf("testred: NO END %s, the package: it started and never ended", r.key.pkg)
		default:
			continue
		}
		named++
		write(&b, title, r.output)
	}
	for _, r := range s.sortedBuilds() {
		if r.end == "fail" {
			named++
			write(&b, "testred: BUILD FAIL "+r.key.pkg, r.output)
		}
	}
	if len(s.notJSON) > 0 {
		write(&b, fmt.Sprintf("testred: %d lines of the stream are not go test's JSON", len(s.notJSON)), s.notJSON)
	}
	if named == 0 {
		b.WriteString("testred: the stream names no failed test, no test that never ended, no failed package and no failed build\n")
	}
	return b.String()
}

// under says whether another test of k's package, named under k, has the end given: a parent
// that stands for a subtest named is left out.
func (s *stream) under(k key, end string) bool {
	for o, r := range s.records {
		if o.pkg == k.pkg && strings.HasPrefix(o.test, k.test+"/") && r.end == end {
			return true
		}
	}
	return false
}

// anyTest says whether a test of the package is named on its own: a failed or unended one.
func (s *stream) anyTest(pkg string) bool {
	for o, r := range s.records {
		if o.pkg == pkg && o.test != "" && (r.end == "fail" || r.end == "") {
			return true
		}
	}
	return false
}

// sorted is the records in the order the stream first named them.
func (s *stream) sorted() []*record {
	return inOrder(s.records)
}

func (s *stream) sortedBuilds() []*record {
	return inOrder(s.builds)
}

func inOrder[K comparable](m map[K]*record) []*record {
	out := make([]*record, 0, len(m))
	for _, r := range m {
		out = append(out, r)
	}
	slices.SortFunc(out, func(a, b *record) int { return a.order - b.order })
	return out
}

// write writes title, then the first head and the last tail lines of lines, indented, saying
// how many were left out between them.
func write(b *strings.Builder, title string, lines []string) {
	b.WriteString(title + "\n")
	shown := lines
	if n := len(lines) - head - tail; n > 0 {
		shown = slices.Concat(lines[:head], []string{fmt.Sprintf("(%d lines left out)", n)}, lines[len(lines)-tail:])
	}
	for _, l := range shown {
		b.WriteString("    " + l + "\n")
	}
}
