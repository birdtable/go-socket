# Contributing

Thanks for helping. Issues and pull requests are both welcome.

## Running the checks

The checks need Go and nothing else: every tool is pinned in its own modfile under `tools/`.

```sh
go tool -modfile=tools/task.mod task hooks      # once per clone, and after main's hook or hatch pin moves: arm it
go tool -modfile=tools/task.mod task pre-commit # quick: format, build, vet, the second consumer's tests
go tool -modfile=tools/task.mod task pre-push   # the leak tier the hook runs, on demand; CI runs the rest
```

`go test ./...` runs the tests alone.

The pre-push hook runs hatch's leak tier alone: it reads what the push adds for a changed hook, a
public-text hit, a name on the private list and a credential. It builds, vets and tests nothing.
It needs `GRAGAS_NAMES_FILE` set to the private-names list's path, and refuses a push without it.
The build and vet, lint, the API check and the rest run in CI on the pull request: the tests on
Linux, macOS and Windows, with the race detector on Linux, and every other check on Linux,
reading darwin, windows and linux by `GOOS`. A pull request lands on a green run of both, which
the run's `verdict` job sums up. Every day, `.github/workflows/daily.yml` runs the tests the
pull request's run leaves out, on every runner the README calls tested, arm64 and Intel macOS
among them, with three shuffled runs on Linux, the fuzz test and the vulnerability check; a red
daily run is fixed at once, and holds no pull request. A tag's `release-tier.yml` run checks that
a pull request's run passed at its tree, builds and vets every system the README names, and
reads the notes, the API, the licences and the size; it runs no test.

`task hooks` is `hatch hook arm`. It copies origin/main's `hooks/` into the clone's git dir, builds
the hatch origin/main's `tools/hatch.mod` and `tools/hatch.sum` pin beside it, and points
`core.hooksPath` there, for the clone and its worktrees. It never reads the work tree, so checking
out, merging or rebasing a branch runs none of that branch's hooks, and the push of a branch is
checked by main's hook and main's hatch, never the branch's own. The hook runs `hatch hook armed`
first and refuses a push from a clone not armed with origin/main's hooks and pin, naming the
command that arms it: run `task hooks` again after main's `hooks/` or hatch pin moves.

## Pull requests

- Keep a pull request to one change, and say in its description what it changes and why.
- Add tests with the change. A bug fix comes with a test that fails without it.
- Add a change file for anything a user of the library would notice:
  `go tool -modfile=tools/changie.mod changie new`. The release turns these into
  [CHANGELOG.md](CHANGELOG.md).
- Start a commit's first line with the area it touches (`listen:`, `peer:`, `docs:`), and keep it
  short.
- Don't skip the hooks. If a check is wrong, fix the check in the same pull request.

## Defaults

Every exported constant or default a pull request adds is asked one question: would another
program, for another business, ever want a different value? If not, it is a fact of the system
or the protocol and it stays. If so, the caller passes it, with no default. The one default
allowed is a safe one: it fails closed, it is documented, and the caller can override it.

`internal/second` is a second consumer, a print shop's kiosk built on values unlike any other
program's. It uses every exported package, so a value it cannot set shows up as a failing test.

## Security problems

Please don't open an issue for a vulnerability. [SECURITY.md](SECURITY.md) says how to report
one privately.
