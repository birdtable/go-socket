#!/usr/bin/env bash
# Undoes .github/ci/prepare.sh, run by go-lib.yml after each of its test jobs on every path, a
# failed or cancelled run's too: on Windows, deletes the second account.
set -euo pipefail

if [ "$RUNNER_OS" = Windows ]; then
  pwsh -NoProfile -NonInteractive -File .github/ci/second-account.ps1 delete
fi
