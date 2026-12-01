package peer

import (
	"os"
	"testing"

	"github.com/birdtable/go-testkit"
)

// otherPasswordVar names the password of the second local account that testkit.OtherAccountVar
// names, which the Windows tests of a second account log on as. It reaches no output: a test hands
// it to Windows alone, and CI masks it before its first use.
const otherPasswordVar = "TESTENV_OTHER_ACCOUNT_PASSWORD"

// TestMain starts the tests from an environment of their own (testkit.Main), keeping the second
// account's password beside its name, and panics when that environment cannot be made or put back,
// so the run fails naming why. A process a Windows test started as the second account is that
// child first (secondAccountChild), runs no test, and ends with the code that says what it saw.
func TestMain(m *testing.M) {
	code, err := testkit.Main(m, testkit.Keep(otherPasswordVar), testkit.Before(secondAccountChild))
	if err != nil {
		panic(err)
	}
	os.Exit(code)
}

// What it costs when this fails: a test reads or writes the person's own home, temp folder or
// settings, or runs with an agent's or git's variables, and passes or fails on what the machine holds.
func TestTheTestsRunInAnEnvironmentOfTheirOwn(t *testing.T) {
	t.Parallel()
	testkit.Isolated(t)
}
