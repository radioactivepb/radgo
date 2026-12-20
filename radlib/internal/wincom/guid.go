package wincom

import (
	"crypto/sha1"
	"encoding/binary"
	"encoding/hex"
	"fmt"
	"strings"

	"git.radon.win/radon/radgo/radlib/sys/win32"
)

// GUID is a Windows GUID (CLSIDs, IIDs).
type GUID = win32.GUID

// ParseGUID reads a GUID written as "xxxxxxxx-xxxx-xxxx-xxxx-xxxxxxxxxxxx",
// with or without braces, in either case.
func ParseGUID(s string) (GUID, error) {
	t := strings.TrimSuffix(strings.TrimPrefix(s, "{"), "}")
	if len(t) != 36 || t[8] != '-' || t[13] != '-' || t[18] != '-' || t[23] != '-' || len(s)-len(t) == 1 {
		return GUID{}, fmt.Errorf("wincom: bad GUID %q", s)
	}
	b, err := hex.DecodeString(t[0:8] + t[9:13] + t[14:18] + t[19:23] + t[24:36])
	if err != nil {
		return GUID{}, fmt.Errorf("wincom: bad GUID %q", s)
	}
	var g GUID
	g.Data1 = binary.BigEndian.Uint32(b[0:4])
	g.Data2 = binary.BigEndian.Uint16(b[4:6])
	g.Data3 = binary.BigEndian.Uint16(b[6:8])
	copy(g.Data4[:], b[8:16])
	return g, nil
}

// MustGUID is ParseGUID for literals; it panics on a bad one.
func MustGUID(s string) GUID {
	g, err := ParseGUID(s)
	if err != nil {
		panic(err)
	}
	return g
}

// FormatGUID writes g as WinRT type signatures do: braces, lower case.
func FormatGUID(g GUID) string {
	return fmt.Sprintf("{%08x-%04x-%04x-%02x%02x-%02x%02x%02x%02x%02x%02x}", g.Data1, g.Data2, g.Data3,
		g.Data4[0], g.Data4[1], g.Data4[2], g.Data4[3], g.Data4[4], g.Data4[5], g.Data4[6], g.Data4[7])
}

// pinterfaceNamespace is the namespace WinRT hashes parameterized type
// signatures in: 11f47ad5-7b73-42c0-abae-878b1e16adee.
var pinterfaceNamespace = [16]byte{0x11, 0xf4, 0x7a, 0xd5, 0x7b, 0x73, 0x42, 0xc0, 0xab, 0xae, 0x87, 0x8b, 0x1e, 0x16, 0xad, 0xee}

// ParameterizedIID returns the interface ID of an instance of a WinRT
// generic interface or delegate, from its type signature, as the WinRT
// type system defines it (a version 5 UUID of the signature), such as
// "pinterface({9de1c534-6ae1-11e0-84e1-18a905bcc53f};rc(Ns.Class;{iid});cinterface(IInspectable))"
// for TypedEventHandler<Ns.Class, Object>.
func ParameterizedIID(signature string) GUID {
	h := sha1.New()
	h.Write(pinterfaceNamespace[:])
	h.Write([]byte(signature))
	sum := h.Sum(nil)
	var g GUID
	g.Data1 = binary.BigEndian.Uint32(sum[0:4])
	g.Data2 = binary.BigEndian.Uint16(sum[4:6])
	g.Data3 = binary.BigEndian.Uint16(sum[6:8])&0x0fff | 0x5000
	copy(g.Data4[:], sum[8:16])
	g.Data4[0] = g.Data4[0]&0x3f | 0x80
	return g
}
