# pipename

`pipename` says whether an address names a Windows named pipe (`IsPipe`), for a program that must
know before it reads a socket's path as a file's and that makes no listener itself.

A program imports `github.com/birdtable/go-socket/pipename`.

- **What it imports**: on Windows the standard library's `strings` and this module's own rule for a
  pipe's name, and elsewhere nothing. It links no `net`, no `crypto/tls`, no `os` and no library, on any system. The
  root [layers.yaml](../layers.yaml) says so.

`go doc github.com/birdtable/go-socket/pipename` has the rest.

## How it works

Built on the standard library alone. It compares text: it opens nothing and looks at nothing on
the disk, so it can't say whether a pipe is there.

It adds the rule for a pipe's name that `listen.Listen`, `peer.ListenPipe` and `dial.Local` hold
their names to.

There is nothing to configure.

## What the call promises

- **`IsPipe(addr)`** is true on Windows for `\\.\pipe\`, in any case, and then a name with no `\`,
  `/` or NUL in it that doesn't end in a dot or a space. It's false for every other address, and
  for every address off Windows. `listen.IsPipe` is the same answer, for a program that imports
  `listen` already.
- **False doesn't mean a path.** `\\.\pipe\a\b`, another machine's `\\server\pipe\app`, a TCP
  address and an empty name are none of them a pipe's name, and not a socket's path either.
