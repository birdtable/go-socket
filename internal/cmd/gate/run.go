package main

import (
	"bytes"
	"context"
	"errors"
	"flag"
	"fmt"
	"io"
	"maps"
	"os"
	"os/exec"
	"slices"
	"strings"
)

// gate is one run of a step: the context and environment it runs under, and where it writes.
type gate struct {
	ctx    context.Context
	getenv func(string) string
	stdout io.Writer
	stderr io.Writer
}

// run runs the step args names with the rest of args, and is its exit code.
func run(ctx context.Context, args []string, getenv func(string) string, stdout, stderr io.Writer) int {
	g := gate{ctx: ctx, getenv: getenv, stdout: stdout, stderr: stderr}
	steps := g.steps()
	names := strings.Join(slices.Sorted(maps.Keys(steps)), ", ")
	if len(args) == 0 {
		fmt.Fprintf(stderr, "gate: wants a step, one of %s\n", names)
		return 2
	}
	step, ok := steps[args[0]]
	if !ok {
		fmt.Fprintf(stderr, "gate: no step %q, and wants one of %s\n", args[0], names)
		return 2
	}
	return step(args[1:])
}

// steps is each step by its name.
func (g gate) steps() map[string]func([]string) int {
	return map[string]func([]string) int{
		"fmt":       g.gofmt,
		"ports":     g.ports,
		"tools":     g.tools,
		"budget":    g.budget,
		"test":      g.test,
		"hatch":     g.hatch,
		"lint":      g.lint,
		"goos":      g.goos,
		"history":   g.history,
		"tags":      g.tags,
		"version":   g.version,
		"gorelease": g.gorelease,
		"changelog": g.changelog,
	}
}

// flags is a flag set for step that writes its usage to the gate's stderr.
func (g gate) flags(step string) *flag.FlagSet {
	set := flag.NewFlagSet(step, flag.ContinueOnError)
	set.SetOutput(g.stderr)
	return set
}

// command is the program argv names, under the gate's context, its output the gate's own, and its
// environment the gate's with env added after, so a variable env names is env's.
func (g gate) command(env []string, argv ...string) *exec.Cmd {
	cmd := exec.CommandContext(g.ctx, argv[0], argv[1:]...)
	cmd.Stdout, cmd.Stderr = g.stdout, g.stderr
	if len(env) > 0 {
		cmd.Env = append(cmd.Environ(), env...)
	}
	return cmd
}

// output is what the program argv names writes to its stdout, its stderr the gate's own.
func (g gate) output(argv ...string) (string, error) {
	var out bytes.Buffer
	cmd := g.command(nil, argv...)
	cmd.Stdout = &out
	err := cmd.Run()
	return out.String(), err
}

// quiet runs the program argv names with its stdout and stderr discarded, and is its error.
func (g gate) quiet(argv ...string) error {
	cmd := g.command(nil, argv...)
	cmd.Stdout, cmd.Stderr = io.Discard, io.Discard
	return cmd.Run()
}

// code is the exit code err stands for: 0 for none, the program's own where it ran and exited
// non-zero, and 1, saying why under step's name, where it could not start or was ended by a
// signal.
func (g gate) code(step string, err error) int {
	if err == nil {
		return 0
	}
	var exit *exec.ExitError
	if errors.As(err, &exit) && exit.ExitCode() > 0 {
		return exit.ExitCode()
	}
	fmt.Fprintf(g.stderr, "%s: %v\n", step, err)
	return 1
}

// program is the program and its arguments given after the flags, or a line to stderr and false
// where none is.
func (g gate) program(step string, set *flag.FlagSet) ([]string, bool) {
	if set.NArg() == 0 {
		fmt.Fprintf(g.stderr, "gate %s: wants the program to run after --\n", step)
		return nil, false
	}
	return set.Args(), true
}

// cat writes the file at path to w.
func cat(w io.Writer, path string) error {
	f, err := os.Open(path)
	if err != nil {
		return err
	}
	_, err = io.Copy(w, f)
	return errors.Join(err, f.Close())
}
