package listen

import "testing"

// A TCP address given PipeAccounts, with a SID or none, binds with no error: the option is a named
// pipe's alone, ignored there as a socket's options are.
//
// What it costs when this fails: a program that gives one set of options to whatever address it is
// configured with cannot listen on TCP.
func TestPipeAccountsWithATCPAddressIsIgnored(t *testing.T) {
	t.Parallel()
	for _, opt := range []ListenOption{PipeAccounts("S-1-5-21-1-2-3-4242"), PipeAccounts()} {
		l, err := Listen(soon(t), "127.0.0.1:0", opt)
		if err != nil {
			t.Fatalf("Listen with PipeAccounts and a TCP address: %v", err)
		}
		_ = l.Close()
	}
}

// PipeAccounts keeps the SIDs it was given, whatever the caller does with its slice after, and given
// twice the last one counts.
//
// What it costs when this fails: a slice the program uses again lets another account in, or an
// account the program replaced stays on the list.
func TestPipeAccountsKeepsTheSIDsItWasGivenLast(t *testing.T) {
	t.Parallel()
	const kiosk, till = "S-1-5-21-1-2-3-4242", "S-1-5-21-1-2-3-4243"
	sids := []string{kiosk}
	var o listen
	first, last := PipeAccounts(till), PipeAccounts(sids...)
	sids[0] = "S-1-1-0"
	first(&o)
	last(&o)
	if o.accounts == nil || len(*o.accounts) != 1 || (*o.accounts)[0] != kiosk {
		t.Errorf("PipeAccounts kept %v, and want %s alone", o.accounts, kiosk)
	}
}
