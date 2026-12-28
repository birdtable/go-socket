package peer

import (
	"github.com/birdtable/go-socket/internal/pipe"
	"github.com/birdtable/go-socket/internal/pipeaccess"
)

// The names peer's tests know the shared rules of a pipe by.
const pipePrefix = pipe.Prefix

var (
	errSIDForm   = pipeaccess.ErrSIDForm
	errSIDNobody = pipeaccess.ErrSIDNobody
)
