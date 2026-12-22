package listen

import (
	"errors"
	"io/fs"
	"slices"
	"strings"
	"testing"
)

// The accounts the tests name, which no machine has.
const kiosk, till = "S-1-5-21-1-2-3-4242", "S-1-5-21-1-2-3-4243"

// The access list Windows gives back from a live pipe made with PipeAccounts holds, beside SYSTEM and
// the account as without it, one entry for each SID named, 0x12008b: to read and write the pipe and
// read its owner, with no 0x4, which on a pipe is the making of a server end. The account owns the
// pipe still, and the list is protected. Read back through .NET's pipe client, as
// TestAPipesAccessListIsTheAccountAndSystemAlone reads it.
//
// What it costs when this fails: an account the program let in can serve the program's name and take
// its clients, or rewrite the list; or naming one account opens the pipe to another.
func TestPipeAccountsAddsOneEntryPerAccountWithNoServerEnd(t *testing.T) {
	t.Parallel()
	name := local(t)
	l, err := Listen(soon(t), name, PipeAccounts(kiosk, till))
	if err != nil {
		t.Fatal(err)
	}
	defer l.Close()
	holding(t, l)
	me, owner, dacl := readBack(t, name)
	if who, ok := strings.CutPrefix(owner, "O:"); !ok || fullSID(t, who) != me {
		t.Errorf("the pipe's owner is %s, and want the account, O:%s", owner, me)
	}
	flags, es, err := entries(dacl)
	if err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(flags, "P") || strings.Contains(flags, "AI") {
		t.Errorf("the pipe's list %s is not protected, and want P", dacl)
	}
	for i := range es {
		es[i].who = fullSID(t, es[i].who)
	}
	want := []entry{
		{kind: "A", rights: 0x1f01ff, who: fullSID(t, "SY")},
		{kind: "A", rights: 0x12019f, who: me},
		{kind: "A", rights: 0x12008b, who: kiosk},
		{kind: "A", rights: 0x12008b, who: till},
	}
	byAccount := func(a, b entry) int { return strings.Compare(a.who, b.who) }
	slices.SortFunc(es, byAccount)
	slices.SortFunc(want, byAccount)
	if !slices.Equal(es, want) {
		t.Errorf("the pipe's list is %s, %+v, and want %+v alone", dacl, es, want)
	}
}

// Without PipeAccounts what Listen makes a pipe with is byte for byte what it was before the option
// was there, and with it that same text comes first and the named entries alone after it.
//
// What it costs when this fails: an upgrade changes who may open the pipe of a program that asked for
// nothing.
func TestWithoutPipeAccountsThePipesDescriptorIsAsItWas(t *testing.T) {
	t.Parallel()
	const me = "S-1-5-21-1-2-3-1001"
	const was = "O:" + me + "D:P(A;;GA;;;SY)(A;;FRFW;;;" + me + ")"
	if got, err := descriptor(me, nil); err != nil || got != was {
		t.Errorf("without PipeAccounts the descriptor is %q (%v), and want %q", got, err, was)
	}
	want := was + "(A;;0x12008b;;;" + kiosk + ")"
	if got, err := descriptor(me, &[]string{kiosk}); err != nil || got != want {
		t.Errorf("with PipeAccounts the descriptor is %q (%v), and want %q", got, err, want)
	}
}

// PipeAccounts with no SID, an SDDL alias, a SID with an entry after it, or a SID that names every
// caller, alone or after a good one, is refused with an error that names the option and wraps
// fs.ErrInvalid, and no pipe is made: the name is free after.
//
// What it costs when this fails: a program whose list of accounts came out empty listens and believes
// it let them in, or a SID from a configuration file opens the pipe to everyone.
func TestPipeAccountsRefusesNoSIDAndOneThatIsNotAnAccounts(t *testing.T) {
	t.Parallel()
	cases := [][]string{
		{},
		{""},
		{"WD"},
		{"S-1-1-0"},
		{"S-1-5-11"},
		{kiosk + ")(A;;GA;;;WD"},
		{kiosk, "S-1-1-0"},
	}
	ran := 0
	for _, sids := range cases {
		ran++
		name := local(t)
		l, err := Listen(soon(t), name, PipeAccounts(sids...))
		if err == nil {
			_ = l.Close()
			t.Errorf("PipeAccounts(%q) listened, and want it refused", sids)
			continue
		}
		if !errors.Is(err, fs.ErrInvalid) || !strings.Contains(err.Error(), "PipeAccounts") {
			t.Errorf("PipeAccounts(%q): %v, and want an error that names it and wraps fs.ErrInvalid", sids, err)
		}
		free(t, "PipeAccounts' refusal", name)
	}
	if ran != len(cases) {
		t.Fatalf("ran %d of %d cases", ran, len(cases))
	}
}
