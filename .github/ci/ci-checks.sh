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
# sum the commit lacks, so no check above is red for one: each tool's modules are downloaded and its
# packages resolved, which writes every line still missing, and any line written is a red diff.
for modfile in tools/*.mod; do
  { go mod download -modfile="$modfile" && go list -modfile="$modfile" -deps tool > /dev/null; } || failed="$failed $modfile"
done
git diff --exit-code -- tools || failed="$failed tools-sums"
if [ -n "$failed" ]; then echo "failed:$failed" | tee -a "$GITHUB_STEP_SUMMARY"; exit 1; fi
