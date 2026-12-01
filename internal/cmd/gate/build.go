package main

import (
	"fmt"
	"io"
	"path/filepath"
	"strings"
	"sync"
)

// gofmt is red where gofmt -l . lists a file, naming each, or where gofmt fails.
func (g gate) gofmt(_ []string) int {
	out, err := g.output("gofmt", "-l", ".")
	if err != nil {
		return g.code("fmt", err)
	}
	if out = strings.TrimRight(out, "\n"); out != "" {
		fmt.Fprintln(g.stdout, "gofmt would change these files:")
		fmt.Fprintln(g.stdout, out)
		return 1
	}
	return 0
}

// ports compiles the module's packages, with the std packages under them, for each port go tool
// dist list names whose GOOS none of the systems args names (GOOS/GOARCH) has, cgo off: what
// TestLintReadsEverySystemTheModuleBuildsFor builds and wants to fail. -e records the module's
// own errors and builds the rest, so each exits 0; the first that does not stops the step red.
func (g gate) ports(args []string) int {
	list, err := g.output("go", "tool", "dist", "list")
	if err != nil {
		return g.code("ports", err)
	}
	for _, port := range unlisted(strings.Fields(list), args) {
		goos, goarch, _ := strings.Cut(port, "/")
		cmd := g.command([]string{"CGO_ENABLED=0", "GOOS=" + goos, "GOARCH=" + goarch}, "go", "list", "-e", "-export", "-deps", "./...")
		cmd.Stdout = io.Discard
		if err := cmd.Run(); err != nil {
			return g.code("ports", err)
		}
	}
	return 0
}

// unlisted is each port of ports, as GOOS/GOARCH, whose GOOS no system of systems has.
func unlisted(ports, systems []string) []string {
	have := map[string]bool{}
	for _, sys := range systems {
		goos, _, _ := strings.Cut(sys, "/")
		have[goos] = true
	}
	var left []string
	for _, port := range ports {
		if goos, _, _ := strings.Cut(port, "/"); !have[goos] {
			left = append(left, port)
		}
	}
	return left
}

// tools builds each tool a modfile of tools/ pins, named for the file, with go tool -n, which
// prints where; the first that fails stops the step red.
func (g gate) tools(_ []string) int {
	mods, err := filepath.Glob(filepath.Join("tools", "*.mod"))
	if err != nil {
		return g.code("tools", err)
	}
	for _, mod := range mods {
		tool := strings.TrimSuffix(filepath.Base(mod), ".mod")
		cmd := g.command(nil, "go", "tool", "-modfile="+filepath.ToSlash(mod), "-n", tool)
		cmd.Stdout = io.Discard
		if err := cmd.Run(); err != nil {
			return g.code("tools", err)
		}
	}
	return 0
}

// built is the path the command -built names prints, a go tool -n line that builds a tool for
// this system: GOOS and GOARCH then reach only the runs of it, as a tool built for another
// system would not start here.
func (g gate) built(step, line string) (string, bool) {
	argv := strings.Fields(line)
	if len(argv) == 0 {
		fmt.Fprintf(g.stderr, "gate %s: wants -built, the command that builds the tool and prints where\n", step)
		return "", false
	}
	out, err := g.output(argv...)
	if err != nil {
		g.code(step, err)
		return "", false
	}
	return strings.TrimSpace(out), true
}

// lint runs the linter -built prints for each system args names (GOOS/GOARCH), cgo off, all at
// once, each linting the files of its system: --allow-parallel-runners lets the runs, and
// another clone's, share the linter's cache. It is red where any run fails.
func (g gate) lint(args []string) int {
	set := g.flags("lint")
	line := set.String("built", "", "the command that builds the linter and prints where")
	if set.Parse(args) != nil {
		return 2
	}
	bin, ok := g.built("lint", *line)
	if !ok {
		return 1
	}
	out, errs := &locked{w: g.stdout}, &locked{w: g.stderr}
	var wait sync.WaitGroup
	failed := make([]bool, set.NArg())
	for i, sys := range set.Args() {
		goos, goarch, _ := strings.Cut(sys, "/")
		cmd := g.command([]string{"CGO_ENABLED=0", "GOOS=" + goos, "GOARCH=" + goarch}, bin, "run", "--allow-parallel-runners", "./...")
		cmd.Stdout, cmd.Stderr = out, errs
		wait.Go(func() { failed[i] = cmd.Run() != nil })
	}
	wait.Wait()
	for _, f := range failed {
		if f {
			return 1
		}
	}
	return 0
}

// locked is w, written by one writer at a time.
type locked struct {
	mu sync.Mutex
	w  io.Writer
}

func (l *locked) Write(p []byte) (int, error) {
	l.mu.Lock()
	defer l.mu.Unlock()
	return l.w.Write(p)
}

// goos runs the tool -built prints with the arguments after --, for each GOOS -goos names in
// turn, saying which under -name's name; the first that fails stops the step red. Each reads the
// packages built for one GOOS, and a module may be linked on one system alone.
func (g gate) goos(args []string) int {
	set := g.flags("goos")
	name := set.String("name", "goos", "the task's name, for the line it says")
	line := set.String("built", "", "the command that builds the tool and prints where")
	list := set.String("goos", "", "the systems, space-separated")
	if set.Parse(args) != nil {
		return 2
	}
	bin, ok := g.built(*name, *line)
	if !ok {
		return 1
	}
	for _, goos := range strings.Fields(*list) {
		fmt.Fprintf(g.stdout, "%s: GOOS=%s\n", *name, goos)
		if err := g.command([]string{"GOOS=" + goos}, append([]string{bin}, set.Args()...)...).Run(); err != nil {
			return g.code(*name, err)
		}
	}
	return 0
}
