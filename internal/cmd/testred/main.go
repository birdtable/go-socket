// Command testred names what made a red run of go test red, from the go test -json stream the
// test member of Taskfile.yml keeps in build/. The member runs it on a red run alone:
//
//	testred <the kept json>
//
// It prints a line for each test that failed, each test that started and never ended (a run cut
// short at its timeout ends so), each package that failed or never ended where no test of its
// own is named, and each build that failed, each with the first 10 and last 20 lines of its output; and the
// lines of the stream that are not JSON, hatch's verdict aside. A parent test that stands for a
// subtest named is left out. When the stream names none of these, it says so in a line, so a red
// run never ends with nothing named and nothing said. Exit 0 when it read the stream, 2 when it
// could not.
//
// It imports the standard library alone and opens no socket.
package main

import "os"

func main() {
	os.Exit(run(os.Args[1:], os.Stdout, os.Stderr))
}
