package fswatch

import (
	"encoding/binary"
	"path/filepath"
	"slices"
	"strings"
	"testing"
	"unicode/utf16"
)

// notifyBuf builds a ReadDirectoryChangesW buffer as Windows lays it out:
// each record DWORD-aligned, the last with NextEntryOffset 0.
func notifyBuf(recs ...notifyRecord) []byte {
	var out []byte
	for i, r := range recs {
		rec := make([]byte, notifyHeader+2*len(r.name))
		binary.LittleEndian.PutUint32(rec[4:], r.action)
		binary.LittleEndian.PutUint32(rec[8:], uint32(2*len(r.name)))
		for j, u := range r.name {
			binary.LittleEndian.PutUint16(rec[notifyHeader+2*j:], u)
		}
		for len(rec)%4 != 0 {
			rec = append(rec, 0)
		}
		if i < len(recs)-1 {
			binary.LittleEndian.PutUint32(rec, uint32(len(rec)))
		}
		out = append(out, rec...)
	}
	return out
}

func rec(action uint32, name string) notifyRecord {
	return notifyRecord{action: action, name: utf16.Encode([]rune(name))}
}

func TestParseNotify(t *testing.T) {
	want := []notifyRecord{
		rec(fileActionAdded, "a.txt"),
		rec(fileActionRenamedOldName, `sub\old`),
		rec(fileActionRenamedNewName, `sub\new name ünï 😀`),
		rec(fileActionModified, "x"),
	}
	got, ok := parseNotify(notifyBuf(want...))
	if !ok || len(got) != len(want) {
		t.Fatalf("parseNotify = %d records, ok %v; want %d", len(got), ok, len(want))
	}
	for i := range want {
		if got[i].action != want[i].action || !slices.Equal(got[i].name, want[i].name) {
			t.Errorf("record %d = %d %q, want %d %q", i, got[i].action, string(utf16.Decode(got[i].name)),
				want[i].action, string(utf16.Decode(want[i].name)))
		}
	}
}

func TestParseNotifyBad(t *testing.T) {
	good := notifyBuf(rec(fileActionAdded, "abc"), rec(fileActionRemoved, "de"))
	for name, buf := range map[string][]byte{
		"empty":        nil,
		"short header": good[:8],
		"short name":   good[:notifyHeader+3],
		"odd length": func() []byte {
			b := slices.Clone(good)
			binary.LittleEndian.PutUint32(b[8:], 5)
			return b
		}(),
		"name past end": func() []byte {
			b := slices.Clone(good)
			binary.LittleEndian.PutUint32(b[8:], 1<<30)
			return b
		}(),
		"next past end": func() []byte {
			b := slices.Clone(good)
			binary.LittleEndian.PutUint32(b, uint32(len(b)+4))
			return b
		}(),
		"next inside header": func() []byte {
			b := slices.Clone(good)
			binary.LittleEndian.PutUint32(b, 4)
			return b
		}(),
		"next at the end": func() []byte {
			b := slices.Clone(good[:20])
			binary.LittleEndian.PutUint32(b, 20)
			return b
		}(),
	} {
		recs, ok := parseNotify(buf)
		if ok {
			t.Errorf("%s: ok with %d records", name, len(recs))
		}
		if len(recs) > 1 {
			t.Errorf("%s: %d records from a bad buffer", name, len(recs))
		}
	}
	// A huge NextEntryOffset must not wrap around on 32-bit systems.
	b := slices.Clone(good)
	binary.LittleEndian.PutUint32(b, 0xFFFFFFF0)
	if _, ok := parseNotify(b); ok {
		t.Error("NextEntryOffset 0xFFFFFFF0 accepted")
	}
}

// FuzzParseNotify checks that no buffer makes the parser panic or loop,
// and that every name it returns lay inside the buffer.
func FuzzParseNotify(f *testing.F) {
	f.Add(notifyBuf(rec(fileActionAdded, "a"), rec(fileActionModified, `b\c`)))
	f.Add([]byte{})
	f.Add(make([]byte, 12))
	f.Fuzz(func(t *testing.T, buf []byte) {
		recs, _ := parseNotify(buf)
		total := 0
		for _, r := range recs {
			total += notifyHeader + 2*len(r.name)
		}
		if len(recs) > len(buf)/notifyHeader+1 || (len(recs) > 0 && total > len(buf)*len(recs)) {
			t.Fatalf("%d records, %d bytes of names, from %d bytes", len(recs), total, len(buf))
		}
		for _, r := range recs {
			if notifyHeader+2*len(r.name) > len(buf) {
				t.Fatalf("a name of %d units from %d bytes", len(r.name), len(buf))
			}
		}
	})
}

func TestRoute(t *testing.T) {
	j := filepath.Join
	top := filepath.FromSlash("/w")
	roots := map[string]bool{
		top:                    true,
		j(top, "a"):            true,
		j(top, "a", "b"):       true,
		j(top, "conf"):         true, // a watched file
		j(top, "a", "b", "fr"): true, // a watched file below
	}
	isRoot := func(p string) []string {
		if roots[p] {
			return []string{p}
		}
		return nil
	}
	sorted := func(s []string) []string { slices.Sort(s); return s }
	for _, tc := range []struct {
		name      string
		recursive bool
		full      string
		want      []string
		all       bool
	}{
		{"entry of the top", true, j(top, "f"), []string{top}, false},
		{"entry two down", true, j(top, "a", "b", "f"), []string{j(top, "a", "b")}, false},
		{"a root itself", true, j(top, "a"), []string{top, j(top, "a")}, false},
		{"a watched file", true, j(top, "conf"), []string{top, j(top, "conf")}, false},
		{"a watched file below", true, j(top, "a", "b", "fr"), []string{j(top, "a", "b"), j(top, "a", "b", "fr")}, false},
		{"inside an ignored directory", true, j(top, "a", "node_modules", "x", "y.js"), []string{j(top, "a")}, false},
		{"under a short name", true, j(top, "PROGRA~1", "x"), nil, true},
		{"short name in the middle", true, j(top, "a", "LONGDI~2.TXT", "x"), nil, true},
		{"short name last", true, j(top, "a", "LONGNA~1.TXT"), nil, true},
		{"short name, not recursive", false, j(top, "LONGNA~1.TXT"), nil, true},
		{"not recursive: nothing below", false, j(top, "x", "y"), nil, false},
		{"not recursive: entry", false, j(top, "x"), []string{top}, false},
	} {
		got, all := route(top, tc.recursive, tc.full, isRoot)
		if !slices.Equal(sorted(got), sorted(tc.want)) || all != tc.all {
			t.Errorf("%s: route(%q) = %v, %v; want %v, %v", tc.name, tc.full, got, all, tc.want, tc.all)
		}
	}
	// A handle on a directory that is not a root (it serves a watched
	// file) reports other entries: nothing to rescan.
	only := func(p string) []string {
		if p == j(top, "conf") {
			return []string{p}
		}
		return nil
	}
	if got, all := route(top, false, j(top, "other"), only); len(got) != 0 || all {
		t.Errorf("other entry of a file's directory: %v, %v", got, all)
	}
	// Roots are found however lookup compares names: here without case.
	fold := func(p string) []string {
		if strings.EqualFold(p, j(top, "Settings.json")) {
			return []string{j(top, "Settings.json")}
		}
		return nil
	}
	if got, _ := route(top, false, j(top, "settings.json"), fold); !slices.Equal(got, []string{j(top, "Settings.json")}) {
		t.Errorf("root in another case: %v", got)
	}
	// The walk up stops at the handle's directory.
	outer := func(p string) []string {
		if p == filepath.Dir(top) {
			return []string{p}
		}
		return nil
	}
	if got, all := route(top, true, j(top, "x", "y", "z"), outer); len(got) != 0 || all {
		t.Errorf("walk left the handle's directory: %v, %v", got, all)
	}
}

func TestIsShortName(t *testing.T) {
	for s, want := range map[string]bool{
		"PROGRA~1":      true,
		"LONGNA~1.TXT":  true,
		"AB~12":         true,
		"progra~1":      false,
		"file~":         false,
		"a~b":           false,
		"TOOLONGNA~1":   false,
		"LONGNA~1.TEXT": false,
		"~1":            true,
		"NAME":          false,
		"":              false,
	} {
		if got := isShortName(s); got != want {
			t.Errorf("isShortName(%q) = %v, want %v", s, got, want)
		}
	}
}
