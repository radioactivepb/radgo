package elevate

import (
	"encoding/binary"
	"slices"
	"testing"
)

var (
	macUser     = [16]byte{0xff, 0xff, 0xee, 0xee, 0xdd, 0xdd, 0xcc, 0xcc, 0xbb, 0xbb, 0xaa, 0xaa, 0, 0, 0x01, 0xf5} // uid 501
	macEveryone = [16]byte{0xab, 0xcd, 0xef, 0xab, 0xcd, 0xef, 0xab, 0xcd, 0xef, 0xab, 0xcd, 0xef, 0, 0, 0, 0x0c}
)

// aclBuffer is what getattrlist fills for a kauth_filesec that states
// count entries and holds aces, gap bytes after the reference.
func aclBuffer(gap int, count uint32, aces []macACE) []byte {
	le := binary.LittleEndian
	sec := le.AppendUint32(nil, filesecMagic)
	sec = append(sec, make([]byte, 32)...) // owner, group
	sec = le.AppendUint32(sec, count)
	sec = le.AppendUint32(sec, 0) // list flags
	for _, a := range aces {
		sec = append(sec, a.Who[:]...)
		sec = le.AppendUint32(sec, a.Flags)
		sec = le.AppendUint32(sec, a.Rights)
	}
	b := le.AppendUint32(nil, uint32(12+gap+len(sec)))
	b = le.AppendUint32(b, uint32(8+gap))
	b = le.AppendUint32(b, uint32(len(sec)))
	b = append(b, make([]byte, gap)...)
	return append(b, sec...)
}

func goodACL(aces ...macACE) []byte { return aclBuffer(0, uint32(len(aces)), aces) }

// noACL is the buffer for a file without a list: an empty reference.
func noACL() []byte {
	le := binary.LittleEndian
	return le.AppendUint32(le.AppendUint32(le.AppendUint32(nil, 12), 8), 0)
}

func TestParseAttrACL(t *testing.T) {
	one := []macACE{{Who: macUser, Flags: 1, Rights: 1 << 2}}
	several := []macACE{
		{Who: macEveryone, Flags: aceDeny, Rights: 1 << 4},
		{Who: macUser, Flags: 1 | 1<<8, Rights: 0x01020304},
		{Who: macRootGroup, Flags: 0xfffffff1, Rights: 0xffffffff},
	}
	full := make([]macACE, maxACEs)
	for i := range full {
		full[i] = macACE{Who: macUser, Flags: 1, Rights: uint32(i)}
	}
	tests := []struct {
		name string
		buf  []byte
		want []macACE
	}{
		{"no list", noACL(), nil},
		{"count says no list", aclBuffer(0, filesecNoACL, nil), nil},
		{"zero entries", goodACL(), nil},
		{"one entry", goodACL(one...), one},
		{"several entries", goodACL(several...), several},
		{"the most entries", goodACL(full...), full},
		{"buffer longer than stated", append(goodACL(one...), make([]byte, 4096)...), one},
		{"offset not 8", aclBuffer(16, 1, one), one},
	}
	for _, tt := range tests {
		got, err := parseAttrACL(tt.buf)
		if err != nil || !slices.Equal(got, tt.want) {
			t.Errorf("%s: %v, %v; want %v", tt.name, got, err, tt.want)
		}
	}
}

func TestParseAttrACLMalformed(t *testing.T) {
	ace := macACE{Who: macUser, Flags: 1, Rights: 1 << 2}
	good := goodACL(ace, ace)
	bad := func(name string, b []byte) {
		t.Helper()
		if got, err := parseAttrACL(b); err == nil || got != nil {
			t.Errorf("%s: %v, %v; want an error", name, got, err)
		}
	}
	// set returns good with the word at off replaced.
	set := func(off int, v uint32) []byte {
		b := slices.Clone(good)
		binary.LittleEndian.PutUint32(b[off:], v)
		return b
	}
	for i := range len(good) {
		bad("slice truncated", good[:i:i])
		bad("stated length truncated", set(0, uint32(i)))
	}
	// Offsets in good: length 0, reference 4 and 8, magic 12, count 48.
	bad("stated length past the buffer", set(0, uint32(len(good)+1)))
	bad("stated length huge", set(0, 0xffffffff))
	bad("wrong magic", set(12, filesecMagic+1))
	bad("byte-swapped magic", set(12, 0x6dc12c01))
	bad("count over 128", aclBuffer(0, maxACEs+1, make([]macACE, maxACEs+1)))
	bad("count larger than the data", set(48, 3))
	bad("count huge", set(48, 0xfffffffe))
	bad("negative offset", set(4, 0xfffffff8))
	bad("most negative offset", set(4, 0x80000000))
	for off := range uint32(8) {
		bad("offset below 8", set(4, off))
	}
	bad("offset past the end", set(4, uint32(len(good))))
	bad("offset plus length overflowing", func() []byte {
		b := set(4, 0x7fffffff)
		binary.LittleEndian.PutUint32(b[8:], 0xffffffff)
		return b
	}())
	bad("length huge", set(8, 0xffffffff))
	bad("length below the header", set(8, filesecHead-1))
	bad("length cuts an entry", set(8, uint32(len(good)-12-1)))
}

func TestCheckMacACL(t *testing.T) {
	const permit = 1
	allow := func(who [16]byte, rights uint32) []macACE { return []macACE{{who, permit, rights}} }
	type test struct {
		name   string
		aces   []macACE
		refuse bool
	}
	tests := []test{
		{"no entries", nil, false},
		{"read, execute, attributes, security", allow(macUser, 1<<1|1<<3|1<<7|1<<9|1<<11), false},
		{"synchronize, generic execute and read", allow(macUser, 1<<20|1<<22|1<<24), false},
		{"deny write", []macACE{{macUser, aceDeny, macWriteRights}}, false},
		{"inherited deny", []macACE{{macEveryone, aceDeny | 1<<4 | 1<<8, 1 << 2}}, false},
		{"root", allow(macRootUser, macWriteRights), false},
		{"wheel", allow(macRootGroup, macWriteRights), false},
		{"everyone adds files", allow(macEveryone, 1<<2), true},
		{"inherit-only allow", []macACE{{macUser, permit | 1<<5 | 1<<8, 1 << 2}}, true},
		{"unknown kind", []macACE{{macUser, 0, 1 << 2}}, true},
		{"audit kind", []macACE{{macUser, 3, 1 << 2}}, true},
		{"deny, then allow", []macACE{{macUser, aceDeny, 1 << 2}, {macUser, permit, 1 << 2}}, true},
		{"root, then user", []macACE{{macRootUser, permit, 1 << 2}, {macUser, permit, 1 << 2}}, true},
	}
	for name, bit := range map[string]int{
		"write data": 2, "delete": 4, "append": 5, "delete child": 6,
		"write attributes": 8, "write extended attributes": 10,
		"write security": 12, "take ownership": 13,
		"generic all": 21, "generic write": 23,
	} {
		tests = append(tests, test{name, allow(macUser, 1<<bit), true})
	}
	for _, bit := range []int{1, 3, 7, 9, 11} {
		tests = append(tests, test{"read-like right alone", allow(macUser, 1<<bit), false})
	}
	for _, tt := range tests {
		if got := checkMacACL(tt.aces); (got != "") != tt.refuse {
			t.Errorf("%s (%v): %q", tt.name, tt.aces, got)
		}
	}
}

func FuzzParseAttrACL(f *testing.F) {
	ace := macACE{Who: macUser, Flags: 1, Rights: 1 << 2}
	good := goodACL(ace, ace)
	f.Add(good)
	f.Add(noACL())
	f.Add(goodACL())
	f.Add(aclBuffer(0, filesecNoACL, nil))
	f.Add(aclBuffer(8, 1, []macACE{ace}))
	f.Add(aclBuffer(0, maxACEs+1, make([]macACE, maxACEs+1)))
	f.Add(good[:len(good)-1])
	f.Add([]byte{})
	f.Fuzz(func(t *testing.T, b []byte) {
		aces, err := parseAttrACL(b)
		if len(aces) > maxACEs || err != nil && aces != nil {
			t.Errorf("%d entries, %v", len(aces), err)
		}
		checkMacACL(aces)
	})
}
