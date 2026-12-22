package peer

import "github.com/birdtable/go-socket/internal/pipe"

// The names peer's tests know the shared rules of a pipe by.
const pipePrefix = pipe.Prefix

var (
	errSIDForm   = pipe.ErrSIDForm
	errSIDNobody = pipe.ErrSIDNobody
)
