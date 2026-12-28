// Package pipename says whether an address names a Windows named pipe, for a
// program that must know before it reads a socket's path as a file's and that
// makes no listener itself. IsPipe is the whole of it. listen.IsPipe is the
// same answer.
//
// It is built on the standard library's strings alone: it opens nothing, looks
// at nothing on the disk, and links no network package, on any system.
package pipename

// IsPipe says whether addr is a name listen.Listen takes as a named pipe's on
// this system: on Windows, \\.\pipe\, in any case, and then a name with no \, /
// or NUL in it that does not end in a dot or a space; on every other system, no
// name at all. It reads the name alone: a pipe may be there already, or none.
//
// False does not mean a path. \\.\pipe\a\b, another machine's
// \\server\pipe\app, a TCP address and an empty name are none of them a pipe's
// name here, and not a socket's path either: a program that treats what is left
// as a file's path hands it to a check that refuses a device path first.
func IsPipe(addr string) bool { return isPipe(addr) }
