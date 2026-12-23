package elevate

import (
	"encoding/binary"
	"errors"
	"fmt"
)

// The macOS access list half of the secure-location check (SR0 I5): mode
// bits do not show it, so a root-owned 0755 folder can still let anyone
// add files. The kernel's form of a list (struct kauth_filesec,
// <sys/kauth.h>) is parsed here, on every system, so the rules can be
// tested anywhere; secure_darwin.go reads it.

// macACE is one entry of an access list.
type macACE struct {
	Who    [16]byte // the user's or group's UUID
	Flags  uint32   // the kind in the low 4 bits, inheritance above
	Rights uint32   // KAUTH_VNODE_* and generic rights
}

const (
	filesecMagic = 0x012cc16d
	filesecNoACL = 0xffffffff // entry count: no list at all
	filesecHead  = 4 + 16 + 16 + 4 + 4
	aceSize      = 24
	maxACEs      = 128 // KAUTH_ACL_MAX_ENTRIES

	aceKindMask = 0xf
	aceDeny     = 2

	// Rights to change the file or folder, what is in it, or who may.
	macWriteRights = 1<<2 | // write data, add file
		1<<4 | // delete
		1<<5 | // append data, add subdirectory
		1<<6 | // delete child
		1<<8 | // write attributes
		1<<10 | // write extended attributes
		1<<12 | // write security
		1<<13 | // take ownership
		1<<21 | // generic all
		1<<23 // generic write
)

// The UUIDs macOS computes for uid 0 and gid 0 (wheel).
var (
	macRootUser  = [16]byte{0xff, 0xff, 0xee, 0xee, 0xdd, 0xdd, 0xcc, 0xcc, 0xbb, 0xbb, 0xaa, 0xaa, 0, 0, 0, 0}
	macRootGroup = [16]byte{0xab, 0xcd, 0xef, 0xab, 0xcd, 0xef, 0xab, 0xcd, 0xef, 0xab, 0xcd, 0xef, 0, 0, 0, 0}
)

// checkMacACL returns why an access list makes a location unsafe, or "".
// Any entry but a deny counts as an allow, also one that is only for
// files made later; denies are not credited.
func checkMacACL(aces []macACE) string {
	for _, a := range aces {
		if a.Flags&aceKindMask == aceDeny || a.Rights&macWriteRights == 0 ||
			a.Who == macRootUser || a.Who == macRootGroup {
			continue
		}
		return fmt.Sprintf("its access list lets %x change it", a.Who)
	}
	return ""
}

// parseAttrACL reads the entries from the buffer getattrlist fills for
// ATTR_CMN_EXTENDED_SECURITY: its length, then a reference (offset from
// the reference, length) to a kauth_filesec, empty without a list. All
// numbers are in the machine's order, little-endian on every Mac.
func parseAttrACL(b []byte) ([]macACE, error) {
	bad := errors.New("not understood")
	le := binary.LittleEndian
	if len(b) < 12 {
		return nil, bad
	}
	total := le.Uint32(b)
	if total < 12 || uint64(total) > uint64(len(b)) {
		return nil, bad // also a list too large for the buffer
	}
	b = b[4:total]
	off, n := int64(int32(le.Uint32(b))), int64(le.Uint32(b[4:]))
	if n == 0 {
		return nil, nil
	}
	if off < 8 || off+n > int64(len(b)) || n < filesecHead {
		return nil, bad
	}
	b = b[off : off+n]
	if le.Uint32(b) != filesecMagic {
		return nil, bad
	}
	count := le.Uint32(b[36:])
	if count == filesecNoACL {
		return nil, nil
	}
	b = b[filesecHead:]
	if count > maxACEs || int(count)*aceSize > len(b) {
		return nil, bad
	}
	aces := make([]macACE, count)
	for i := range aces {
		e := b[i*aceSize:]
		copy(aces[i].Who[:], e)
		aces[i].Flags, aces[i].Rights = le.Uint32(e[16:]), le.Uint32(e[20:])
	}
	return aces, nil
}
