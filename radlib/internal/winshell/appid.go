package winshell

// What the packages that handle an AppUserModelID share: the rules for
// the ID, and the property that carries it on a window (sys/nowplaying)
// or a Start Menu shortcut (app/install). This part builds everywhere so
// it is tested off Windows.

import "git.radon.win/radon/radgo/radlib/internal/wincom"

// ValidAppID reports whether id can be an AppUserModelID and a registry
// key name: 1 to 128 ASCII letters, digits, '.', '-' and '_' (the
// characters of a desktop file ID), not "." or "..".
func ValidAppID(id string) bool {
	if id == "" || len(id) > 128 || id == "." || id == ".." {
		return false
	}
	for _, c := range []byte(id) {
		switch {
		case 'a' <= c && c <= 'z', 'A' <= c && c <= 'Z', '0' <= c && c <= '9', c == '.', c == '-', c == '_':
		default:
			return false
		}
	}
	return true
}

// IIDPropertyStore is IID_IPropertyStore.
var IIDPropertyStore = wincom.MustGUID("{886d8eeb-8cf2-4446-8d02-cdba1dbdcf99}")

// PKEYAppUserModelID is PKEY_AppUserModel_ID.
var PKEYAppUserModelID = PropertyKey{FmtID: wincom.MustGUID("{9F4C2855-9F79-4B39-A8D0-E1D42DE1D5F3}"), PID: 5}

// IPropertyStore vtable slots, and the PROPVARIANT types used with it.
const (
	SlotPropertyGetValue = 5
	SlotPropertySetValue = 6
	SlotPropertyCommit   = 7

	VTEmpty  = 0
	VTLPWSTR = 31
)

// PropertyKey is PROPERTYKEY.
type PropertyKey struct {
	FmtID wincom.GUID
	PID   uint32
}

// PropVariant is a PROPVARIANT that is empty or holds a string: 16 bytes
// on 32-bit Windows, 24 on 64-bit. The zero value is VT_EMPTY.
type PropVariant struct {
	VT  uint16
	_   [3]uint16
	Str *uint16
	_   uintptr
}
