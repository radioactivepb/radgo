package service

import (
	"encoding/binary"
	"errors"
	"strconv"
	"strings"
)

// Windows ACL reading, built on every platform so it is tested
// everywhere. The System scope check refuses a program when an access
// control entry lets anyone but SYSTEM, Administrators or TrustedInstaller
// change the file or a folder above it.

// winWriteMask holds the rights that let a holder change a file or put
// another file in a folder: write and append data (add file and add
// subfolder on folders), write extended attributes and attributes (which
// can clear read-only or set a reparse point), delete child, delete,
// write DAC and owner, and the generic write and all rights.
const winWriteMask = 0x2 | 0x4 | 0x10 | 0x40 | 0x100 | 0x10000 | 0x40000 | 0x80000 | 0x40000000 | 0x10000000

// winTrustedSIDs may change system files.
var winTrustedSIDs = map[string]bool{
	"S-1-5-18":     true, // SYSTEM
	"S-1-5-32-544": true, // BUILTIN\Administrators
	"S-1-5-80-956008885-3418522649-1831038044-1853292631-2271478464": true, // NT SERVICE\TrustedInstaller
	"S-1-3-0": true, // CREATOR OWNER: a template for new children only
}

const (
	aceAccessAllowed         = 0x0
	aceAccessAllowedCompound = 0x4
	aceAccessAllowedObject   = 0x5
	aceAccessAllowedCB       = 0x9
	aceAccessAllowedCBObject = 0xB
	aceInheritOnly           = 0x8
)

// aceIgnored are entry types that grant nothing: deny, audit, alarm,
// mandatory label, resource attribute, scoped policy, trust label and
// access filter entries.
var aceIgnored = map[byte]bool{
	0x1: true, 0x2: true, 0x3: true, 0x6: true, 0x7: true, 0x8: true, 0xA: true,
	0xC: true, 0xD: true, 0xE: true, 0xF: true, 0x10: true, 0x11: true,
	0x12: true, 0x13: true, 0x14: true, 0x15: true,
}

var errUnknownACE = errors.New("service: ACL holds an entry type this check does not know")

var errBadACL = errors.New("service: malformed ACL")

// aclWriters returns the SIDs that an access-allowed entry of the ACL
// acl (an ACL structure as Windows lays it out) lets change the object,
// other than the trusted ones. Inherit-only entries do not apply to the
// object itself and are skipped. Deny entries are ignored and unknown
// allow types are an error, so the answer errs on the side of refusing.
func aclWriters(acl []byte) ([]string, error) {
	if len(acl) < 8 {
		return nil, errBadACL
	}
	size := int(binary.LittleEndian.Uint16(acl[2:]))
	count := int(binary.LittleEndian.Uint16(acl[4:]))
	if size > len(acl) || size < 8 {
		return nil, errBadACL
	}
	acl = acl[:size]
	var out []string
	off := 8
	for i := 0; i < count; i++ {
		if off+4 > len(acl) {
			return nil, errBadACL
		}
		typ, flags := acl[off], acl[off+1]
		n := int(binary.LittleEndian.Uint16(acl[off+2:]))
		if n < 4 || off+n > len(acl) {
			return nil, errBadACL
		}
		ace := acl[off : off+n]
		off += n
		if flags&aceInheritOnly != 0 {
			continue
		}
		var sid []byte
		switch typ {
		case aceAccessAllowed, aceAccessAllowedCB:
			if len(ace) < 8 {
				return nil, errBadACL
			}
			sid = ace[8:]
		case aceAccessAllowedObject, aceAccessAllowedCBObject:
			// Object ACEs carry flags and up to two GUIDs before the SID.
			if len(ace) < 12 {
				return nil, errBadACL
			}
			objFlags := binary.LittleEndian.Uint32(ace[8:])
			p := 12
			if objFlags&1 != 0 {
				p += 16
			}
			if objFlags&2 != 0 {
				p += 16
			}
			if p > len(ace) {
				return nil, errBadACL
			}
			sid = ace[p:]
		default:
			if aceIgnored[typ] {
				continue
			}
			return nil, errUnknownACE // compound or unknown: refuse
		}
		mask := binary.LittleEndian.Uint32(ace[4:])
		if mask&winWriteMask == 0 {
			continue
		}
		s, err := sidString(sid)
		if err != nil {
			return nil, err
		}
		if !winTrustedSIDs[s] {
			out = append(out, s)
		}
	}
	return out, nil
}

// sidString formats a binary SID as "S-1-5-32-544".
func sidString(b []byte) (string, error) {
	if len(b) < 8 || b[0] != 1 {
		return "", errBadACL
	}
	n := int(b[1])
	if len(b) < 8+4*n {
		return "", errBadACL
	}
	var auth uint64
	for _, c := range b[2:8] {
		auth = auth<<8 | uint64(c)
	}
	var sb strings.Builder
	sb.WriteString("S-1-" + strconv.FormatUint(auth, 10))
	for i := 0; i < n; i++ {
		sb.WriteString("-" + strconv.FormatUint(uint64(binary.LittleEndian.Uint32(b[8+4*i:])), 10))
	}
	return sb.String(), nil
}
