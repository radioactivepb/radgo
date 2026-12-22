package install

import (
	"bytes"
	"encoding/binary"
	"os"
	"path/filepath"
	"testing"
	"unicode/utf16"
)

// makeLnk builds a .lnk: header, an IDList of idList bytes and a
// LinkInfo with base and suffix, in Unicode as well when wide.
func makeLnk(base, suffix string, idList int, wide bool) []byte {
	le := binary.LittleEndian
	b := make([]byte, 0x4C)
	le.PutUint32(b, 0x4C)
	le.PutUint32(b[0x14:], 1|2)
	b = le.AppendUint16(b, uint16(idList))
	b = append(b, make([]byte, idList)...)
	header := 0x1C
	if wide {
		header = 0x24
	}
	li := make([]byte, header)
	put := func(field int, data []byte) {
		le.PutUint32(li[field:], uint32(len(li)))
		li = append(li, data...)
	}
	z := func(s string) []byte {
		var out []byte
		for _, u := range append(utf16.Encode([]rune(s)), 0) {
			out = le.AppendUint16(out, u)
		}
		return out
	}
	if wide {
		put(0x10, []byte("?\x00"))
		put(0x18, []byte("\x00"))
		put(0x1C, z(base))
		put(0x20, z(suffix))
	} else {
		put(0x10, append([]byte(base), 0))
		put(0x18, append([]byte(suffix), 0))
	}
	le.PutUint32(li[4:], uint32(header))
	le.PutUint32(li[8:], 1)
	le.PutUint32(li, uint32(len(li)))
	return append(b, li...)
}

func TestLnkTarget(t *testing.T) {
	for _, b := range [][]byte{
		makeLnk(`C:\Apps\Pad\Pad.exe`, "", 0, false),
		makeLnk(`C:\Apps\`, `Pad\Pad.exe`, 40, false),
		makeLnk(`C:\Apps\Pad\Pad.exe`, "", 40, true),
	} {
		if got := lnkTarget(b); got != `C:\Apps\Pad\Pad.exe` {
			t.Errorf("target = %q", got)
		}
		for n := range b { // every cut is refused without a panic
			if got := lnkTarget(b[:n]); got != "" {
				t.Fatalf("cut to %d of %d bytes: %q", n, len(b), got)
			}
		}
	}
	if got := lnkTarget(makeLnk(`C:\Użytkownicy\Pad.exe`, "", 3, true)); got != `C:\Użytkownicy\Pad.exe` {
		t.Errorf("Unicode target = %q", got)
	}
}

func FuzzLnkTarget(f *testing.F) {
	f.Add(makeLnk(`C:\Pad.exe`, "", 4, false))
	f.Add(makeLnk(`C:\Pad.exe`, "x", 4, true))
	f.Fuzz(func(t *testing.T, b []byte) { lnkTarget(b) })
}

// A shortcut the shell rewrote is still Install's while it starts the
// program; one that starts something else, or lies at another place, is
// not (radgo #112).
func TestRemoveRewrittenShortcut(t *testing.T) {
	dir := t.TempDir()
	desk := filepath.Join(dir, "Desktop")
	target := filepath.Join(dir, "Programs", "Pad", "Pad.exe")
	if err := os.MkdirAll(desk, 0o755); err != nil {
		t.Fatal(err)
	}
	ours, other := filepath.Join(desk, "Pad.lnk"), filepath.Join(desk, "Other.lnk")
	for _, tc := range []struct {
		name, path, to string
		want           bool
	}{
		{"rewritten", ours, target, true},
		{"starts another program", ours, filepath.Join(dir, "x.exe"), false},
		{"another file", other, target, false},
	} {
		if err := os.WriteFile(tc.path, makeLnk(tc.to, "", 8, true), 0o644); err != nil {
			t.Fatal(err)
		}
		rs := &roots{dir: filepath.Dir(target), target: target, others: []string{desk}, owned: []string{ours}}
		if got := rs.removeEntry(entry{Path: tc.path, SHA256: "00"}); got != tc.want {
			t.Errorf("%s: removed = %v, want %v", tc.name, got, tc.want)
		}
		if _, err := os.Lstat(tc.path); (err != nil) != tc.want {
			t.Errorf("%s: Lstat = %v", tc.name, err)
		}
		w := &writer{rec: &record{Target: target, Files: []entry{{Path: tc.path, SHA256: "00"}}}, roots: rs}
		if !tc.want {
			if err := w.check(tc.path, nil); err == nil {
				t.Errorf("%s: Install would replace it", tc.name)
			}
		}
	}
	if err := os.WriteFile(ours, makeLnk(target, "", 8, false), 0o644); err != nil {
		t.Fatal(err)
	}
	rs := &roots{dir: filepath.Dir(target), target: target, others: []string{desk}, owned: []string{ours}}
	w := &writer{rec: &record{Target: target, Files: []entry{{Path: ours, SHA256: "00"}}}, roots: rs}
	if err := w.check(ours, nil); err != nil {
		t.Errorf("reinstall over a rewritten shortcut: %v", err)
	}
	if b, _ := os.ReadFile(ours); !bytes.Equal(b, makeLnk(target, "", 8, false)) {
		t.Error("check changed the file")
	}
}
