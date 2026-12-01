// Command gate is the Go each task of Taskfile.yml calls where it once had shell: a step for each
// piece of logic a task holds, so go-task's shell runs one program with its arguments and nothing
// else, on every system alike, and testkit's Taskfile lint (tools/taskfile) finds no pipe, loop,
// redirection, utility or /tmp path to refuse. A task runs it as
//
//	go run ./internal/cmd/gate <step> [flags] [-- <program and its arguments>]
//
// The steps, each named for the task or the part of one it holds:
//
//   - fmt: gofmt -l . lists nothing, and gofmt itself does not fail.
//   - ports <GOOS/GOARCH...>: go list -e -export -deps for each port go tool dist list names whose
//     GOOS none of the systems given has (warm).
//   - tools: go tool -n for each tool tools/*.mod pins (warm).
//   - budget: the tier's row of gate/budgets.yaml for this kind of host, and hatch budget's call
//     with it, or the line that says no budget applies.
//   - test: the race tests through hatch tests, their flags, skip and GORACE the tier's; testexec
//     where the tier or the system wants it; what a red run leaves, kept in build/ and named.
//   - hatch: a run of hatch tests alone (release-tests), saying where it runs without -race.
//   - lint <GOOS/GOARCH...>: the linter -built prints, run for each system at once.
//   - goos: the tool -built prints, run for each GOOS of -goos in turn (vuln, licenses).
//   - history: the tree has a history of its own for gitleaks to scan (secrets).
//   - tags: the repository holds a v tag, so api holds its breaks to one (api).
//   - version: VERSION is one tag such as v0.1.0, the whole value.
//   - gorelease: gorelease against the last tag below VERSION, or VERSION's form alone.
//   - changelog: CHANGELOG.md is what changie merge writes, and VERSION has its notes.
//
// Each line it says keeps the text the task's shell said before it, so a reader of a red run, and a
// test that holds a task to its line, reads the same words. It starts each program with the
// gate's own environment and the variables the step names added, CGO_ENABLED set where the
// task's shell set it, and passes the program's output through. The exit code is the failed
// program's own, or 1 where a check fails, and 2 for a step or a flag it does not take; go run
// itself then exits 1 and says the code.
//
// It imports the standard library alone and opens no socket.
package main

import (
	"context"
	"os"
)

func main() {
	os.Exit(run(context.Background(), os.Args[1:], os.Getenv, os.Stdout, os.Stderr))
}
