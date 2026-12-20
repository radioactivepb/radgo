//go:build windows

package keyring

import (
	"errors"
	"fmt"
	"runtime"
	"strings"
	"syscall"
	"unsafe"

	"git.radon.win/radon/radgo/radlib/sys/win32"
)

var (
	advapi32          = win32.NewDLL("advapi32.dll")
	procCredWriteW    = advapi32.Proc("CredWriteW")
	procCredReadW     = advapi32.Proc("CredReadW")
	procCredDeleteW   = advapi32.Proc("CredDeleteW")
	procCredEnumerate = advapi32.Proc("CredEnumerateW")
	procCredFree      = advapi32.Proc("CredFree")
)

const (
	credTypeGeneric         = 1                   // CRED_TYPE_GENERIC
	credPersistLocalMachine = 2                   // CRED_PERSIST_LOCAL_MACHINE
	errorNotFound           = syscall.Errno(1168) // ERROR_NOT_FOUND
	errorNoSuchLogonSession = syscall.Errno(1312) // ERROR_NO_SUCH_LOGON_SESSION
)

// openNative returns the Credential Manager. advapi32 is part of every
// Windows; a missing function shows up as an error from the first call.
func openNative() (native, error) { return wincred{}, nil }

type wincred struct{}

// credError maps a Credential Manager error code.
func credError(op string, err error) error {
	var e syscall.Errno
	if !errors.As(err, &e) {
		return fmt.Errorf("keyring: %s: %w", op, err)
	}
	switch e {
	case 0:
		return fmt.Errorf("keyring: %s failed", op)
	case errorNotFound:
		return ErrNotFound
	case errorNoSuchLogonSession:
		return fmt.Errorf("%w: Credential Manager: %v", ErrUnavailable, e)
	}
	return fmt.Errorf("keyring: %s: %w", op, e)
}

func (wincred) set(label, service, account string, secret []byte) error {
	if len(secret) > maxCredBlob {
		return fmt.Errorf("%w (%d bytes; the Windows Credential Manager stores at most %d)", ErrTooLarge, len(secret), maxCredBlob)
	}
	target, err := syscall.UTF16PtrFromString(credTarget(service, account))
	if err != nil {
		return fmt.Errorf("keyring: %w", err)
	}
	user, err := syscall.UTF16PtrFromString(account)
	if err != nil {
		return fmt.Errorf("keyring: %w", err)
	}
	// The target alone is ambiguous: service "a" with user "b:c" and
	// service "a:b" with user "c" share it. Never replace a credential
	// that is another service's in this layout. One in another layout
	// (written by cmdkey, say) is not visible to Search or Get and is
	// replaced, as go-keyring does.
	var old *credentialW
	r, _, e := procCredReadW.Call(uintptr(unsafe.Pointer(target)), credTypeGeneric, 0, uintptr(unsafe.Pointer(&old)))
	if r != 0 {
		other := utf16Ptr(old.UserName)
		freeCred(old)
		if svc, ours := splitTarget(credTarget(service, account), other); ours && !strings.EqualFold(other, account) {
			return fmt.Errorf("keyring: the credential %q belongs to service %q and user name %q", credTarget(service, account), svc, other)
		}
	} else if e != errorNotFound {
		return credError("CredReadW", e)
	}
	c := credentialW{
		Type:               credTypeGeneric,
		TargetName:         target,
		CredentialBlobSize: uint32(len(secret)),
		Persist:            credPersistLocalMachine,
		UserName:           user,
	}
	if label = cutUTF16(label, maxCredComment); label != "" {
		if c.Comment, err = syscall.UTF16PtrFromString(label); err != nil {
			return fmt.Errorf("keyring: %w", err)
		}
	}
	var blob []byte
	if len(secret) > 0 {
		blob = append([]byte(nil), secret...)
		c.CredentialBlob = &blob[0]
	}
	r, _, e = procCredWriteW.Call(uintptr(unsafe.Pointer(&c)), 0)
	runtime.KeepAlive(&c)
	clear(blob)
	if r == 0 {
		return credError("CredWriteW", e)
	}
	return nil
}

func (wincred) search(service, account string, hasService, hasAccount bool) ([]Item, error) {
	var filter *uint16
	if f := enumFilter(service, hasService); f != "" {
		p, err := syscall.UTF16PtrFromString(f)
		if err != nil {
			return nil, fmt.Errorf("keyring: %w", err)
		}
		filter = p
	}
	var count uint32
	var list **credentialW // PCREDENTIALW*, an array Windows owns
	r, _, e := procCredEnumerate.Call(uintptr(unsafe.Pointer(filter)), 0,
		uintptr(unsafe.Pointer(&count)), uintptr(unsafe.Pointer(&list)))
	runtime.KeepAlive(filter)
	if r == 0 {
		if err := credError("CredEnumerateW", e); err != ErrNotFound {
			return nil, err
		}
		return nil, nil
	}
	defer procCredFree.Call(uintptr(unsafe.Pointer(list)))
	var items []Item
	for _, c := range unsafe.Slice(list, count) {
		if c == nil || c.Type != credTypeGeneric {
			continue
		}
		user := utf16Ptr(c.UserName)
		svc, ok := matchCred(utf16Ptr(c.TargetName), user, service, account, hasService, hasAccount)
		if !ok {
			continue
		}
		items = append(items, Item{
			Label:      utf16Ptr(c.Comment),
			Attributes: map[string]string{"service": svc, "username": user},
			Modified:   filetime(c.LastWritten[0], c.LastWritten[1]),
		})
	}
	return items, nil
}

func (wincred) secret(service, account string) ([]byte, error) {
	target, err := syscall.UTF16PtrFromString(credTarget(service, account))
	if err != nil {
		return nil, fmt.Errorf("keyring: %w", err)
	}
	var p *credentialW
	r, _, e := procCredReadW.Call(uintptr(unsafe.Pointer(target)), credTypeGeneric, 0,
		uintptr(unsafe.Pointer(&p)))
	runtime.KeepAlive(target)
	if r == 0 {
		return nil, credError("CredReadW", e)
	}
	defer freeCred(p)
	// The target alone is ambiguous ("a:b:c" is service "a:b", user "c"
	// or service "a", user "b:c"); the user name settles it, as Search
	// does, and without regard to case, as the target is matched.
	if !strings.EqualFold(utf16Ptr(p.UserName), account) {
		return nil, ErrNotFound
	}
	if p.CredentialBlobSize == 0 || p.CredentialBlob == nil {
		return []byte{}, nil
	}
	if p.CredentialBlobSize > maxCredBlob {
		return nil, badReply("CredReadW")
	}
	return append([]byte(nil), unsafe.Slice(p.CredentialBlob, p.CredentialBlobSize)...), nil
}

// freeCred clears a credential's secret, so it does not stay in freed
// memory, and frees the credential (CredFree).
func freeCred(p *credentialW) {
	if p.CredentialBlob != nil && p.CredentialBlobSize <= maxCredBlob {
		clear(unsafe.Slice(p.CredentialBlob, p.CredentialBlobSize))
	}
	procCredFree.Call(uintptr(unsafe.Pointer(p)))
}

func (wincred) delete(service, account string) error {
	target, err := syscall.UTF16PtrFromString(credTarget(service, account))
	if err != nil {
		return fmt.Errorf("keyring: %w", err)
	}
	r, _, e := procCredDeleteW.Call(uintptr(unsafe.Pointer(target)), credTypeGeneric, 0)
	runtime.KeepAlive(target)
	if r == 0 {
		return credError("CredDeleteW", e)
	}
	return nil
}

// utf16Ptr reads a NUL-terminated UTF-16 string that Windows owns. nil
// reads as "".
func utf16Ptr(p *uint16) string {
	if p == nil {
		return ""
	}
	n := 0
	for *(*uint16)(unsafe.Add(unsafe.Pointer(p), 2*n)) != 0 {
		n++
	}
	return syscall.UTF16ToString(unsafe.Slice(p, n))
}
