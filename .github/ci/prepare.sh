#!/usr/bin/env bash
# What go-socket's tests and tasks need on a runner, run by go-lib.yml, go-nightly.yml and
# go-release-proof.yml before each job's own steps. What it writes to GITHUB_ENV holds for the steps
# after it; .github/ci/cleanup.sh undoes it on every path.
set -euo pipefail

# Every module is read as the pull request's own go.mod and go.sum may need it, and fetched through
# the public Go module proxy alone, as a program that imports go-socket fetches them.
echo "GOFLAGS=-mod=mod" >> "$GITHUB_ENV"
echo "GOPROXY=https://proxy.golang.org" >> "$GITHUB_ENV"
export GOFLAGS=-mod=mod GOPROXY=https://proxy.golang.org
# go-lib's checkout of the tree is one commit: internal/contract's test finds the last tag with git
# describe, and a one-commit clone holds none, so it would compare against nothing.
if [ "$(git rev-parse --is-shallow-repository)" = true ]; then
  git fetch --quiet --unshallow --tags origin
fi

# download runs go with the arguments after the first, and ends the job red by the first, the modfile
# whose modules it asks for, where they do not download. It asks once: a rerun of the job asks again.
download() {
  local name=$1 start=$SECONDS
  shift
  if ! go "$@"; then
    echo "prepare.sh: the modules of $name did not download" >&2
    exit 1
  fi
  echo "prepare.sh: the modules of $name: $((SECONDS - start)) s"
}
# Every module go.mod names, for every system: one test builds for each with no proxy.
download go.mod mod download
# An extra-check job runs a task of Taskfile.yml, and a tier's members start side by side, each with a
# pinned tool of its own. The modules of every tool, and of the Taskfile's lint, are downloaded here
# first, so a module proxy that fails is red in this step, by the tool's name, and not inside a member.
# The other jobs start few of them, a test hatch and go-task and go-lib's static job golangci-lint,
# and each downloads what it starts.
case "${GITHUB_JOB:-}" in
  extra-check*)
    download tools/taskfile/go.mod -C tools/taskfile mod download
    for modfile in tools/*.mod; do
      download "$modfile" mod download -modfile="$modfile"
    done
    ;;
esac

# On Windows, the second local account that peer's tests of one run as
# (peer/secondaccount_windows_test.go), made for this job alone; cleanup.sh deletes it.
if [ "$RUNNER_OS" = Windows ]; then
  pwsh -NoProfile -NonInteractive -File .github/ci/second-account.ps1 make
fi
