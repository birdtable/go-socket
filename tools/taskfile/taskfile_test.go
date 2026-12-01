// Package taskfile holds go-socket's Taskfile.yml to testkit's Taskfile lint: each command of each
// task calls Go, or one program with its arguments, and keeps no logic, path or temporary folder in
// shell. It is a module of its own, so the lint's YAML and shell parsers never reach the library's
// go.mod. The taskfile task runs it, in the commit tier and in CI's checks job.
package taskfile

import (
	"testing"

	"github.com/birdtable/go-testkit/taskfile"
)

// TestTheTaskfileCallsGo fails for each command of Taskfile.yml, two folders up, that is shell
// testkit's lint refuses: a shell utility, a pipe, a redirection to a file, a for loop in shell, a
// /tmp path or a path joined in shell. go-socket keeps no taskfile-exceptions.txt, so none passes.
//
// What it costs when this fails: a task keeps logic in shell that go-task's interpreter runs
// differently on Windows, and that no vet, build or lint reads.
func TestTheTaskfileCallsGo(t *testing.T) {
	t.Parallel()
	taskfile.Check(t, "../..")
}
