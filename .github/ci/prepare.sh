#!/usr/bin/env bash
# What go-socket's tests need on a runner, run by go-lib.yml before each of its test jobs. What it
# writes to GITHUB_ENV holds for the steps after it; .github/ci/cleanup.sh undoes it on every path.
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
# Every module go.mod names, for every system: one test builds for each with no proxy.
go mod download

# On Windows, the second local account that peer's tests of one run as
# (peer/secondaccount_windows_test.go), made for this job alone; cleanup.sh deletes it.
if [ "$RUNNER_OS" = Windows ]; then
  pwsh -NoProfile -NonInteractive -File .github/ci/second-account.ps1 make
fi
