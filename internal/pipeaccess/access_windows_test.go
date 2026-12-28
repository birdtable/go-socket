package pipeaccess

import (
	"errors"
	"testing"
)

// Each SID gets one entry, in order, that allows 0x12008b: read, write and
// read the owner, and never 0x4, the right to make a server end.
//
// What it costs when this fails: an account a pipe lists can serve the pipe's
// name and take the next client.
func TestEntriesGiveEachAccountReadAndWriteAndNoServerEnd(t *testing.T) {
	t.Parallel()
	const createInstance = 0x4 // FILE_CREATE_PIPE_INSTANCE
	if ClientAccess&createInstance != 0 {
		t.Errorf("ClientAccess is %#x, which holds the right to make a server end", ClientAccess)
	}
	got, err := Entries([]string{"S-1-5-21-1-2-3-1001", "S-1-5-21-1-2-3-1002"})
	if want := "(A;;0x12008b;;;S-1-5-21-1-2-3-1001)(A;;0x12008b;;;S-1-5-21-1-2-3-1002)"; err != nil || got != want {
		t.Errorf("Entries = %q (%v), and want %q", got, err, want)
	}
}

// A SID not written as Windows writes it back, and each of the seven that name
// every caller or none, is refused wherever it stands, and no entry is given.
//
// What it costs when this fails: an access entry rides in on a SID, or a pipe
// is opened by everybody.
func TestEntriesRefuseASIDInAnotherFormAndOneThatNamesEverybody(t *testing.T) {
	t.Parallel()
	const ok = "S-1-5-21-1-2-3-1001"
	cases := []struct {
		sid  string
		want error
	}{
		{"", ErrSIDForm},
		{"WD", ErrSIDForm},
		{"SY", ErrSIDForm},
		{"s-1-5-18", ErrSIDForm},
		{"S-1-5-018", ErrSIDForm},
		{" " + ok, ErrSIDForm},
		{ok + " ", ErrSIDForm},
		{ok + ")(A;;GA;;;WD)", ErrSIDForm},
		{"S-1-0-0", ErrSIDNobody},
		{"S-1-1-0", ErrSIDNobody},
		{"S-1-2-0", ErrSIDNobody},
		{"S-1-5-4", ErrSIDNobody},
		{"S-1-5-7", ErrSIDNobody},
		{"S-1-5-11", ErrSIDNobody},
		{"S-1-5-32-545", ErrSIDNobody},
	}
	ran := 0
	for _, tc := range cases {
		ran++
		for _, sids := range [][]string{{tc.sid}, {ok, tc.sid}} {
			if got, err := Entries(sids); !errors.Is(err, tc.want) || got != "" {
				t.Errorf("Entries(%q) = %q, %v, and want no entry and %v", sids, got, err, tc.want)
			}
		}
	}
	if ran != len(cases) {
		t.Fatalf("ran %d of %d cases", ran, len(cases))
	}
}
