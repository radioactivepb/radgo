package keyring

import (
	"strings"
	"time"
	"unicode/utf16"
)

// The Windows Credential Manager backend (wincred_windows.go) keeps the
// helpers that do not call Windows here, so they build and are tested
// everywhere.

// maxCredBlob is CRED_MAX_CREDENTIAL_BLOB_SIZE: the largest secret the
// Credential Manager stores (5 * 512 bytes).
const maxCredBlob = 2560

// maxCredComment is the longest Comment (the item's label) in UTF-16
// units, CRED_MAX_STRING_LENGTH without its NUL.
const maxCredComment = 255

// credentialW is CREDENTIALW from wincred.h. Pointer fields are Go
// pointers so that the strings and secret Set passes stay alive and in
// place during the call; on the read side they point into memory that
// CredFree releases.
type credentialW struct {
	Flags              uint32
	Type               uint32
	TargetName         *uint16
	Comment            *uint16
	LastWritten        [2]uint32 // FILETIME: low, high
	CredentialBlobSize uint32
	CredentialBlob     *byte
	Persist            uint32
	AttributeCount     uint32
	Attributes         uintptr // PCREDENTIAL_ATTRIBUTEW, unused
	TargetAlias        *uint16
	UserName           *uint16
}

// credTarget is the target name of the generic credential holding the
// secret of (service, account). It is go-keyring's layout, so secrets
// either library stored are found by the other.
func credTarget(service, account string) string {
	return service + ":" + account
}

// splitTarget returns the service of a credential whose target is
// credTarget(service, user). ok is false for a credential in some other
// layout (one whose target does not end in ":" + user). The user name is
// matched without regard to case: a CredWriteW that replaces a credential
// may keep the old target's case while storing the new user name.
func splitTarget(target, user string) (service string, ok bool) {
	n := len(target) - len(user) - 1
	if n < 0 || target[n] != ':' || !strings.EqualFold(target[n+1:], user) {
		return "", false
	}
	return target[:n], true
}

// enumFilter is the CredEnumerateW filter for a search: the credentials
// whose target starts with service + ":", or every credential ("") when no
// service is given or when the service holds a "*", which the filter
// syntax cannot match literally. Results are always checked with
// splitTarget, so the filter only narrows the list.
func enumFilter(service string, hasService bool) string {
	if !hasService || strings.Contains(service, "*") {
		return ""
	}
	return service + ":*"
}

// matchCred reports whether a generic credential with this target and
// user name is the item for a search, and returns its service.
func matchCred(target, user, service, account string, hasService, hasAccount bool) (string, bool) {
	svc, ok := splitTarget(target, user)
	if !ok {
		return "", false
	}
	// The Credential Manager compares target names without regard to
	// case, so a search does too: "MyApp:Ada" and "myapp:ada" are one
	// credential, and the one Set wrote last is the one found.
	if (hasService && !strings.EqualFold(svc, service)) || (hasAccount && !strings.EqualFold(user, account)) {
		return "", false
	}
	return svc, true
}

// cutUTF16 cuts s to at most n UTF-16 units without splitting a
// surrogate pair.
func cutUTF16(s string, n int) string {
	units := 0
	for i, r := range s {
		w := utf16.RuneLen(r)
		if w < 0 {
			w = 1 // invalid UTF-8 becomes U+FFFD, one unit
		}
		if units+w > n {
			return s[:i]
		}
		units += w
	}
	return s
}

// filetime converts a FILETIME (100 ns ticks since 1601-01-01 UTC) to a
// time. Zero stays the zero time.
func filetime(low, high uint32) time.Time {
	ticks := int64(high)<<32 | int64(low)
	if ticks == 0 {
		return time.Time{}
	}
	// 1601-01-01 to 1970-01-01 is 11644473600 seconds.
	const epoch = 116444736000000000
	return time.Unix(0, (ticks-epoch)*100)
}
