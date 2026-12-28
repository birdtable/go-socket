# Task ci-checks's shell, kept out of Taskfile.yml, whose lint refuses it.
set -eo pipefail
failed=
go mod download || failed="$failed download"
go mod tidy -diff || failed="$failed tidy"
go tool -modfile=tools/task.mod task --force fmt || failed="$failed fmt"
go tool -modfile=tools/task.mod task --force taskfile || failed="$failed taskfile"
go tool -modfile=tools/task.mod task --force systems || failed="$failed systems"
go tool -modfile=tools/task.mod task --force lint || failed="$failed lint"
go tool -modfile=tools/task.mod task --force api || failed="$failed api"
go tool -modfile=tools/task.mod task --force vuln || failed="$failed vuln"
go tool -modfile=tools/task.mod task --force licenses || failed="$failed licenses"
go tool -modfile=tools/task.mod task --force size || failed="$failed size"
go tool -modfile=tools/task.mod task --force secrets || failed="$failed secrets"
# The modfiles and sums of tools/ are judged as the commit holds them. GOFLAGS=-mod=mod lets go write a
# sum the commit lacks, so no check above is red for one. Each tool's modules are downloaded, and its
# packages resolved for Linux, macOS and Windows, as a tool may need a module on one system alone:
# together they write every line a build of the tool there still lacks. Whatever differs in tools/ from
# the commit is then red, a sum file the commit has not at all too, which git status names and git
# diff does not.
for modfile in tools/*.mod; do
  go mod download -modfile="$modfile" || failed="$failed $modfile"
  for goos in linux darwin windows; do
    GOOS=$goos go list -modfile="$modfile" -deps tool > /dev/null || failed="$failed $modfile:$goos"
  done
done
written=$(git status --porcelain --untracked-files=all -- tools) || written="git status did not run"
if [ -n "$written" ]; then
  echo "$written"
  git --no-pager diff HEAD -- tools || true
  failed="$failed tools-sums"
fi
if [ -n "$failed" ]; then echo "failed:$failed" | tee -a "$GITHUB_STEP_SUMMARY"; exit 1; fi
