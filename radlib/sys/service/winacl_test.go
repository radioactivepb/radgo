package service

import (
	"encoding/binary"
	"strconv"
	"strings"
	"testing"
)

// sidBytes encodes "S-1-a-s1-s2..." for tests.
func sidBytes(t *testing.T, s string) []byte {
	parts := strings.Split(s, "-")
	auth, _ := strconv.ParseUint(parts[2], 10, 48)
	b := []byte{1, byte(len(parts) - 3), 0, 0, 0, 0, 0, 0}
	for i := 7; i >= 2; i-- {
		b[i] = byte(auth)
		auth >>= 8
	}
	for _, p := range parts[3:] {
		v, err := strconv.ParseUint(p, 10, 32)
		if err != nil {
			t.Fatal(err)
		}
		b = binary.LittleEndian.AppendUint32(b, uint32(v))
	}
	return b
}

func ace(t *testing.T, typ, flags byte, mask uint32, sid string) []byte {
	sb := sidBytes(t, sid)
	b := []byte{typ, flags, 0, 0}
	b = binary.LittleEndian.AppendUint32(b, mask)
	b = append(b, sb...)
	binary.LittleEndian.PutUint16(b[2:], uint16(len(b)))
	return b
}

func aclOf(aces ...[]byte) []byte {
	b := []byte{2, 0, 0, 0, byte(len(aces)), 0, 0, 0}
	for _, a := range aces {
		b = append(b, a...)
	}
	binary.LittleEndian.PutUint16(b[2:], uint16(len(b)))
	return b
}

func TestACLWriters(t *testing.T) {
	const users = "S-1-5-32-545"
	const read = 0x120089 // FILE_GENERIC_READ
	const modify = 0x1301bf
	acl := aclOf(
		ace(t, aceAccessAllowed, 0, 0x1f01ff, "S-1-5-18"),
		ace(t, aceAccessAllowed, 0, 0x1f01ff, "S-1-5-32-544"),
		ace(t, aceAccessAllowed, 0, read, users),
		ace(t, aceAccessAllowed, aceInheritOnly, 0x10000000, "S-1-3-0"),
		ace(t, aceAccessAllowed, aceInheritOnly, modify, users), // children only
		ace(t, 1 /* deny */, 0, modify, "S-1-1-0"),
	)
	got, err := aclWriters(acl)
	if err != nil || len(got) != 0 {
		t.Fatalf("Program Files style ACL: %v, %v", got, err)
	}
	acl = aclOf(ace(t, aceAccessAllowed, 0x3, modify, users), ace(t, aceAccessAllowed, 0, 0x4, "S-1-5-11"))
	got, err = aclWriters(acl)
	if err != nil || strings.Join(got, ",") != users+",S-1-5-11" {
		t.Fatalf("Users Modify: %v, %v", got, err)
	}
	// An allow type the check does not know is refused.
	if _, err := aclWriters(aclOf(ace(t, aceAccessAllowedCompound, 0, read, users))); err == nil {
		t.Error("compound ACE accepted")
	}
	// Write attributes is a write right.
	if got, _ := aclWriters(aclOf(ace(t, aceAccessAllowed, 0, 0x100, users))); len(got) != 1 {
		t.Error("FILE_WRITE_ATTRIBUTES not counted")
	}
	for _, bad := range [][]byte{nil, {2, 0, 200, 0, 1, 0, 0, 0}, aclOf(ace(t, 0, 0, modify, users)[:6])} {
		if _, err := aclWriters(bad); err == nil {
			t.Errorf("aclWriters(%v) = nil error", bad)
		}
	}
}

func TestSIDString(t *testing.T) {
	for _, s := range []string{"S-1-5-18", "S-1-5-32-544", "S-1-5-80-956008885-3418522649-1831038044-1853292631-2271478464", "S-1-1-0"} {
		got, err := sidString(sidBytes(t, s))
		if err != nil || got != s {
			t.Errorf("sidString(%s) = %q, %v", s, got, err)
		}
	}
	if _, err := sidString([]byte{1, 3, 0, 0, 0, 0, 0, 5}); err == nil {
		t.Error("short SID accepted")
	}
}

func FuzzACLWriters(f *testing.F) {
	f.Add([]byte{2, 0, 8, 0, 0, 0, 0, 0})
	f.Fuzz(func(t *testing.T, b []byte) {
		aclWriters(b) // must not panic
	})
}
