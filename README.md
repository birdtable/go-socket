<p align="center">
  <picture>
    <source media="(prefers-color-scheme: dark)" srcset="docs/mark/go-socket-banner-dark.svg">
    <source media="(prefers-color-scheme: light)" srcset="docs/mark/go-socket-banner-light.svg">
    <img src="docs/mark/go-socket-banner-light.svg" width="327" alt="go-socket">
  </picture>
</p>

# go-socket

Serve HTTP on a local socket, and know which user is calling before you read a byte.

[![Latest Release](https://img.shields.io/github/v/release/birdtable/go-socket)](https://github.com/birdtable/go-socket/releases)
[![Go Reference](https://pkg.go.dev/badge/github.com/birdtable/go-socket.svg)](https://pkg.go.dev/github.com/birdtable/go-socket)
[![License](https://img.shields.io/badge/license-Apache--2.0-blue)](LICENSE)

## Features

- `peer` asks the kernel which user is at the other end of a Unix socket, or which account is on a Windows named pipe, and closes connections you don't trust as they're accepted.
- `listen` takes the sockets systemd or launchd hand over, so your program starts on the first request and exits when it's idle. It costs nothing between visits.
- `listen` makes a socket of its own with its mode and group set before anyone can connect, and never removes a socket another running copy holds.
- `dial` tells "nothing is serving there" apart from every other failure, so your client knows when to start the service, and `Until` waits for it to come up.
- `caller` reads who `tailscale serve` or a login proxy says sent a request, and believes it only as far as you know who wrote the headers.
- Every timeout is yours to choose, with no default, but one: each dial behind `dial.Client` ends after a fixed 30 s.
- One API on Linux, macOS and Windows: a Unix socket or a named pipe.

## Install

```sh
go get github.com/birdtable/go-socket@latest
```

You need Go 1.27.4 or later.

## Quick start

Serve HTTP on a Unix socket that only your user can reach, and call it once. `peer.Listener`
closes a connection from any other user before a byte is read:

```go
func Example() {
	dir, err := os.MkdirTemp("", "hello")
	if err != nil {
		log.Fatal(err)
	}
	defer os.RemoveAll(dir)
	sock := filepath.Join(dir, "hello.sock")

	ctx, stop := context.WithTimeout(context.Background(), time.Minute)
	defer stop()
	l, err := listen.Listen(ctx, sock, listen.SocketMode(0o600))
	if err != nil {
		log.Fatal(err)
	}
	me := peer.Principals(peer.Unix(uint32(os.Getuid())))
	l.Listener = peer.Listener(l.Listener, me, nil)

	hello := http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		fmt.Fprintln(w, "hello")
	})
	o := listen.Options{Grace: 5 * time.Second, ReadHeaderTimeout: 10 * time.Second, KeepAlive: 2 * time.Minute}
	served := make(chan error, 1)
	go func() { served <- listen.Serve(ctx, []*listen.Listener{l}, listen.Same(hello), o) }()

	client := &http.Client{Transport: &http.Transport{
		DialContext: func(ctx context.Context, _, _ string) (net.Conn, error) {
			var d net.Dialer
			return d.DialContext(ctx, "unix", sock)
		},
	}}
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, "http://hello/", nil)
	if err != nil {
		log.Fatal(err)
	}
	res, err := client.Do(req)
	if err != nil {
		log.Fatal(err)
	}
	body, err := io.ReadAll(res.Body)
	res.Body.Close()
	if err != nil {
		log.Fatal(err)
	}
	fmt.Print(string(body))

	stop()
	if err := <-served; err != nil {
		log.Fatal(err)
	}
	// Output: hello
}
```

It prints `hello`. This is `Example` in [example_test.go](example_test.go), so `go test` runs it
and checks what it prints.

Want it as a service? `Example_systemd` in [example_systemd_test.go](example_systemd_test.go)
takes the socket systemd passes and exits after five idle minutes. Started by hand, it makes the
socket itself and serves until interrupted.

## Packages

| Package | What it does |
|---|---|
| [`listen`](https://pkg.go.dev/github.com/birdtable/go-socket/listen) | Serves HTTP on the sockets systemd or launchd pass, or on a socket or named pipe of its own, until the context ends or it's been idle long enough. Built on [`coreos/go-systemd`](https://github.com/coreos/go-systemd) and [`bored-engineer/go-launchd`](https://github.com/bored-engineer/go-launchd) for the passed sockets, [`docker/go-connections`](https://github.com/docker/go-connections) for a socket's mode and group, [`gofrs/flock`](https://github.com/gofrs/flock) for the lock beside it, and [`Microsoft/go-winio`](https://github.com/microsoft/go-winio) for named pipes. |
| [`peer`](https://pkg.go.dev/github.com/birdtable/go-socket/peer) | Says which user, and on Linux and macOS which process, is at the other end of a Unix socket, or which account is on a named pipe, and closes connections from anyone you don't trust. Built on [`golang.org/x/sys`](https://pkg.go.dev/golang.org/x/sys) for the kernel's answer, and [`Microsoft/go-winio`](https://github.com/microsoft/go-winio) for named pipes. |
| [`dial`](https://pkg.go.dev/github.com/birdtable/go-socket/dial) | Dials a socket or named pipe on this machine, and says when nothing is serving there. `Until` waits for a service to come up, and `Client` gives an HTTP client that reaches it. Local addresses only, not the network. Built on `net`, and on Windows on `peer`'s pipe dial. |
| [`caller`](https://pkg.go.dev/github.com/birdtable/go-socket/caller) | Reads who a front you trust, such as `tailscale serve` or a login proxy, says sent an HTTP request. It's about requests, not `runtime.Caller`'s stack frames. Built on the standard library alone. |
| [`pipename`](https://pkg.go.dev/github.com/birdtable/go-socket/pipename) | Says whether an address is a Windows named pipe's name, for a program that makes no listener itself. It links no network package. Built on the standard library's `strings` alone. |

Two packages import another: `dial` dials a named pipe through `peer`, and `listen` asks `pipename`
what a pipe's name is. Use any of them alone or together. Each package's folder has a README that says what its calls promise.

[`birdtable/go-testkit`](https://github.com/birdtable/go-testkit) is for go-socket's own tests: no public package imports it.

## Platforms

go-socket runs on Linux, macOS and Windows. Each change is tested on Linux and Windows, on amd64
and arm64, and on macOS on Apple silicon. Intel Macs and FreeBSD are built and vetted on amd64,
not tested.

- **Linux and macOS** have everything: activated sockets, Unix sockets of your own, and the
  peer's user and process ID from the kernel. The process ID means less on macOS:
  [peer](peer/README.md) says what.
- **Windows** listens on named pipes instead of Unix sockets, and names the peer by its account
  SID. `caller.TailscaledUID` isn't supported there.
- **FreeBSD** reads the peer's user. **NetBSD, OpenBSD and DragonFly BSD** can't say who the
  peer is, so `peer.Listener` closes every connection there.

## Compared with

- **`net.Listen("unix", ...)`** with `net/http`: enough when any local user may call you, and you
  start and stop the program yourself.
- [**`coreos/go-systemd`**](https://github.com/coreos/go-systemd)'s `activation`: systemd's
  sockets alone, on Linux. `listen` is built on it, and adds launchd, sockets of its own, the idle
  exit and named pipes.
- [**`Microsoft/go-winio`**](https://github.com/microsoft/go-winio): named pipes with an access
  list you write yourself. Pick it if you only need Windows.

## Status

go-socket is v0, so the API may still change between minor versions. Every change is listed in
the [CHANGELOG](CHANGELOG.md) and on the [releases page](https://github.com/birdtable/go-socket/releases).

## Docs

- [API reference](https://pkg.go.dev/github.com/birdtable/go-socket)
- [Contributing](CONTRIBUTING.md)
- [Reporting a security problem](SECURITY.md): please don't open a public issue.

## License

[Apache-2.0](LICENSE). See also [NOTICE](NOTICE).
