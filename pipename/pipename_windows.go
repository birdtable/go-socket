package pipename

import (
	"strings"

	"github.com/birdtable/go-socket/internal/pipe"
)

// isPipe is IsPipe on Windows: a pipe's name on this machine, as pipe.IsName has
// it, with no NUL in it, which no name handed to Windows may hold.
func isPipe(addr string) bool { return pipe.IsName(addr) && !strings.Contains(addr, "\x00") }
