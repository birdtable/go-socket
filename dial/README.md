# dial

`dial` dials a listener on this machine, a Unix socket's path or a Windows named pipe's name, and
says when nothing is serving there (`ErrNotRunning`), apart from every other failure. A client
that starts its service when it is not running, and waits for it to come up, dials with `Until`.
`Client` is an HTTP client whose every connection is such a dial.

When to start the service, and how long to wait for it, stay the program's.

A program imports `github.com/birdtable/go-socket/dial`.

- **What it imports**: the standard library, and package `peer` for the dial of a named pipe on
  Windows. It imports nothing of `listen`, and needs no cgo, so a client that only dials links
  none of the listening side. The root [layers.yaml](../layers.yaml) says so.

`go doc github.com/birdtable/go-socket/dial` has the rest; every exported name is documented.

## How it works

Built on `net.Dialer` for a Unix socket, and on `peer.DialPipe`, go-winio's dial at the
identification level, for a named pipe.

It sorts a failure after the dial, never by looking at the path first: it dials, and only when
the connect is refused does it look at what the path holds, following a link as connect does.

## What the calls promise

- **`Local(ctx, addr)`** dials the listener at `addr`. Its error wraps what the system said,
  quotes `addr`, and is one of these, for `errors.Is`:
  - `ErrNotRunning`: nothing serves at `addr`. On Unix, no file at the path, or a socket there
    whose listener has closed; on Windows, no pipe of that name.
  - `fs.ErrPermission`: this account may not connect, as to another account's 0600 socket. It is
    never `ErrNotRunning`.
  - `ErrNotSocket`: the path holds a plain file or a folder, not a socket. It is never
    `ErrNotRunning`: starting a service would not bind there.
  - `ErrAddress`: an address this system does not dial, refused before the dial: on Unix a path
    that is not absolute, one with a NUL in it, or a pipe's name; on Windows anything but `\\.\pipe\` and a name with
    no `\` or `/` in it that does not end in a dot or a space.
  - `ErrPathTooLong`: a socket's path longer than a Unix socket's address holds here, refused
    before the dial.
  - anything else as the system gave it, the context's own end among them. On Linux and
    Windows a service that runs and is busy is not `ErrNotRunning`: on Linux a socket whose
    queue is full gives `EAGAIN`, and on Windows a busy pipe is waited for until the context
    ends. On macOS a socket whose queue is full refuses with `ECONNREFUSED`, as a closed
    listener's does, so there a busy service reads as `ErrNotRunning`.
- **`Until(ctx, addr, every)`** dials with `Local` every `every` until it connects, and dials again
  only after `ErrNotRunning`; any other failure it returns at once. When `ctx` ends first, its
  error is both the last dial's `ErrNotRunning` and the context's end
  (`context.DeadlineExceeded` or `context.Canceled`), whether the wait or the dial met it. On
  Windows a pipe that was absent and then comes up busy is waited for until `ctx` ends, and that
  end reads as not running too. An interval not above zero is refused before any dial.
- **`Client(addr, checks...)`** is an `*http.Client` that sends every request to the server at
  `addr`, whatever host its URL names, so a program writes one fixed base URL, such as
  `http://local/`. It uses no proxy. An address `Local` refuses before a dial, or a nil check, is
  refused here, by name, and no client is made. A request to a server that is down fails with
  `ErrNotRunning` inside the `*url.Error` the client returns. A request ends with its context, and
  the dial behind it ends within 30 s: net/http dials with a context the request's end does not
  reach, and on Windows a dial at a busy pipe would otherwise go on. Each check is called with each
  new connection before a request is sent on it; one that fails closes the connection and fails
  the request with its error.

A dial reaches whoever holds the address. On Unix the folder's mode guards the path; on Windows
any account may make a pipe of a name first. `peer.PeerOf` on a connection from `Local` or
`Until`, or in a check given to `Client`, names the account that holds it. The process it names
is sure to be the server's only where the server alone has made and used its listening socket
(see `peer.Peer`). A check given to `Client` runs before any reply, so it can't wait for one.

Another account's socket is proved on Linux and macOS with a socket whose mode is 0, which
`connect` refuses as it refuses another account's 0600 socket. On Windows, another account's
pipe gives `ERROR_ACCESS_DENIED`, returned as it is, which matches `fs.ErrPermission`: proved
against a pipe that a second local account made, listing itself alone, by peer's tests, which
start a process as that account.

## Libraries looked at

| looked at | why it falls short, or what it gives | verdict |
|---|---|---|
| the standard library's `net.Dialer` | dials a Unix socket and wraps the system's errno, which `errors.Is` reads | **used** |
| `peer.DialPipe` | dials a named pipe at the identification level through go-winio, so the listener may read who dialled and cannot act as them | **used**, on Windows |

The verdict: written here, on the standard library and `peer`.
