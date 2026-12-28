// Package pipeaccess is, on Windows, what listen and peer share of a named
// pipe's access list: the screen of the accounts it may name and the rights a
// named account gets. Each is written here once, so no two of them can differ
// on who may open a pipe. On every other system it holds nothing.
package pipeaccess
