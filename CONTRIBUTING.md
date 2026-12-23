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

The pre-push hook runs hatch's leak tier, then `gofmt -l`: it reads what the push adds for a changed
hook, a public-text hit, a name on the private list and a credential, and refuses a tree with a file
gofmt would change. It builds, vets and tests nothing of the library's. It needs `GRAGAS_NAMES_FILE` set to the private-names list's path, and refuses a push without it.
The build and vet, the race tests, lint, the API check, the vulnerability check and the rest run
in CI on the pull request: the tests on Linux, macOS and Windows, and every other check on Linux,
reading darwin, windows and linux by `GOOS`. A pull request lands on a green run of both.

`task hooks` is `hatch hook arm`. It copies origin/main's `hooks/` into the clone's git dir, builds
the hatch main pins beside them, and points `core.hooksPath` there, for the clone and its worktrees.
It never reads the work tree, so checking out, merging or rebasing a branch runs none of that
branch's hooks. Run it again after main's `hooks/` or hatch pin moves; `hatch hook armed` says
whether the clone is armed.

`hooks/pre-push` is hatch's own shim, byte for byte what `hatch hook shim` prints, and a test holds it
to that. It runs the hatch the checked-out tree's `tools/hatch.mod` pins, and refuses the push where
that file or `tools/hatch.sum` is not origin/main's, unless it is an upgrade to a newer hatch release
that the public checksum database vouches for. So a branch behind main's hatch pin takes main before
it pushes. A `vendor/` folder, a `replace` in the pin and a birdtable module at no release are refused
too. To change what a push checks, move the pin, never the hook.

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
