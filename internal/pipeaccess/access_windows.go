package pipeaccess

import (
	"errors"
	"fmt"
	"slices"
	"strings"

	"golang.org/x/sys/windows"
)

// ClientAccess is what an account a pipe's access list names may do: read and
// write the pipe, and read its owner. On a pipe the bit of FILE_APPEND_DATA,
// 0x4, is FILE_CREATE_PIPE_INSTANCE: whoever holds it may make a server end of
// the pipe and take its clients. ClientAccess holds no 0x4.
const ClientAccess = windows.FILE_GENERIC_READ | windows.FILE_WRITE_DATA

var (
	// ErrSIDForm is a SID not written as Windows writes it back: an SDDL
	// alias such as WD, a part with a sign or a leading zero, or anything
	// after it, an access entry of its own among them.
	ErrSIDForm = errors.New("not a SID as Windows writes it, S-1- and then decimal parts with no sign or leading zero")
	// ErrSIDNobody is a SID that names every caller or none, so a pipe
	// listing it would be opened by anybody. The seven are the common
	// mistakes, not every wide group: This Organization (S-1-5-15), Local
	// account (S-1-5-113), Console Logon (S-1-2-1), Remote Interactive Logon
	// (S-1-5-14), Batch (S-1-5-3), Service (S-1-5-6), NTLM Authentication
	// (S-1-5-64-10) and a domain's Domain Users are taken, and how wide a
	// group is stays the caller's to judge.
	ErrSIDNobody = errors.New(`the null SID, Everyone, ANONYMOUS LOGON, Authenticated Users, BUILTIN\Users, INTERACTIVE and LOCAL name every caller or none, and no pipe lists them`)
)

// Entries is one access entry per SID of sids, in order, as SDDL writes them,
// each allowing ClientAccess and no other right, and marked for no
// inheritance. Each SID is parsed, and kept only if Windows writes the parsed
// SID back as it was given, so no SDDL alias and nothing after the SID reaches
// the list (ErrSIDForm); a SID that names every caller or none is refused by
// SID (ErrSIDNobody). It is the one screen of the SIDs a program gives a pipe.
func Entries(sids []string) (string, error) {
	// nobody is the seven SIDs that name every caller or none (ErrSIDNobody).
	nobody := [...]windows.WELL_KNOWN_SID_TYPE{
		windows.WinNullSid,
		windows.WinWorldSid,
		windows.WinAnonymousSid,
		windows.WinAuthenticatedUserSid,
		windows.WinBuiltinUsersSid,
		windows.WinInteractiveSid,
		windows.WinLocalSid,
	}
	var b strings.Builder
	for _, s := range sids {
		sid, err := windows.StringToSid(s)
		if err != nil || sid.String() != s {
			return "", fmt.Errorf("%q: %w", s, ErrSIDForm)
		}
		if slices.ContainsFunc(nobody[:], sid.IsWellKnown) {
			return "", fmt.Errorf("%q: %w", s, ErrSIDNobody)
		}
		fmt.Fprintf(&b, "(A;;%#x;;;%s)", ClientAccess, s)
	}
	return b.String(), nil
}
