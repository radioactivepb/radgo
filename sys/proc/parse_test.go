package proc

import (
	"reflect"
	"strings"
	"testing"
	"time"
	"unicode/utf8"
)

func TestProcParseStat(t *testing.T) {
	// A real line from Linux 6.8 (cat /proc/self/stat), with the command
	// name changed to hold spaces and parentheses.
	line := "4242 (a) (b c)) S 4000 4242 4000 34816 4242 4194304 103 0 0 0 7 3 0 0 20 0 1 0 123456 8781824 236 18446744073709551615 1 1 0 0 0 0 0 0 0 0 0 0 17 2 0 0 0 0 0\n"
	s, err := parseStat([]byte(line))
	if err != nil {
		t.Fatal(err)
	}
	want := statFields{comm: "a) (b c)", state: 'S', ppid: 4000, pgrp: 4242, utime: 7, stime: 3, starttime: 123456, rss: 236}
	if s != want {
		t.Errorf("got %+v, want %+v", s, want)
	}
	for _, bad := range []string{
		"", "1 (x", "1 x) S 1", "1 (x) S 2 3",
		strings.Replace(line, " S ", " SS ", 1),
		strings.Replace(line, " 4000 4242 ", " -1 4242 ", 1),
		strings.Replace(line, " 123456 ", " x ", 1),
	} {
		if _, err := parseStat([]byte(bad)); err == nil {
			t.Errorf("parseStat(%q) succeeded", bad)
		}
	}
}

func TestProcSplitNul(t *testing.T) {
	for _, c := range []struct {
		in    string
		max   int
		want  []string
		trunc bool
	}{
		{"a\x00bb\x00", 100, []string{"a", "bb"}, false},
		{"a\x00bb", 100, []string{"a", "bb"}, false},
		{"a\x00\x00b\x00", 100, []string{"a", "", "b"}, false},
		{"", 100, nil, false},
		{"a\x00bb\x00ccc\x00", 5, []string{"a", "bb"}, true},
		{"a\x00bb\x00ccc\x00", 6, []string{"a", "bb"}, true},
		{"abcdef\x00", 3, []string{"abc"}, true},
	} {
		got, trunc := splitNul([]byte(c.in), c.max)
		if !reflect.DeepEqual(got, c.want) || trunc != c.trunc {
			t.Errorf("splitNul(%q, %d) = %q, %v; want %q, %v", c.in, c.max, got, trunc, c.want, c.trunc)
		}
	}
}

func TestProcParseProcArgs(t *testing.T) {
	// argc 2, exec path, padding, two arguments, then the environment.
	b := append([]byte{2, 0, 0, 0}, "/bin/ls\x00\x00\x00\x00ls\x00-l\x00HOME=/x\x00\x00"...)
	exe, args, trunc, ok := parseProcArgs(b, MaxArgBytes, true)
	if !ok || exe != "/bin/ls" || !reflect.DeepEqual(args, []string{"ls", "-l"}) || trunc {
		t.Errorf("got %q %q %v %v", exe, args, trunc, ok)
	}
	be := append([]byte{0, 0, 0, 1}, "/x\x00a\x00b\x00"...)
	if _, args, _, ok := parseProcArgs(be, MaxArgBytes, false); !ok || !reflect.DeepEqual(args, []string{"a"}) {
		t.Errorf("big endian: %q %v", args, ok)
	}
	for _, bad := range [][]byte{nil, {1, 0}, {1, 0, 0, 0}, {0xff, 0xff, 0xff, 0xff, 'x', 0}} {
		if _, _, _, ok := parseProcArgs(bad, MaxArgBytes, true); ok {
			t.Errorf("parseProcArgs(%q) ok", bad)
		}
	}
	// argc larger than the arguments present.
	if _, args, _, ok := parseProcArgs(append([]byte{9, 0, 0, 0}, "/x\x00a\x00b"...), MaxArgBytes, true); !ok || !reflect.DeepEqual(args, []string{"a", "b"}) {
		t.Errorf("short: %q", args)
	}
}

func TestProcSplitCommandLine(t *testing.T) {
	// Cases from Microsoft's "Parsing C++ command-line arguments" table,
	// with a program name in front.
	for _, c := range []struct {
		in   string
		want []string
	}{
		{`p "abc" d e`, []string{"p", "abc", "d", "e"}},
		{`p a\\b d"e f"g h`, []string{"p", `a\\b`, "de fg", "h"}},
		{`p a\\\"b c d`, []string{"p", `a\"b`, "c", "d"}},
		{`p a\\\\"b c" d e`, []string{"p", `a\\b c`, "d", "e"}},
		{`p a"b"" c d`, []string{"p", `ab" c d`}},
		{`"C:\Program Files\x.exe" -v`, []string{`C:\Program Files\x.exe`, "-v"}},
		{`C:\dir\x.exe  a	b `, []string{`C:\dir\x.exe`, "a", "b"}},
		{`x.exe ""`, []string{"x.exe", ""}},
		{``, []string{""}},
	} {
		if got := splitCommandLine([]rune(c.in)); !reflect.DeepEqual(got, c.want) {
			t.Errorf("splitCommandLine(%s) = %q, want %q", c.in, got, c.want)
		}
	}
}

func TestProcDescendants(t *testing.T) {
	t0 := time.Unix(1000, 0)
	at := func(s int) time.Time { return t0.Add(time.Duration(s) * time.Second) }
	list := []Process{
		{PID: 1, PPID: 0, Start: at(0)},
		{PID: 10, PPID: 1, Start: at(1)},
		{PID: 12, PPID: 10, Start: at(3)},
		{PID: 11, PPID: 10, Start: at(2)},
		{PID: 13, PPID: 11, Start: at(4)},
		{PID: 20, PPID: 10, Start: at(0)}, // older than PID 10: a stale PPID
		{PID: 30, PPID: 31},               // a cycle away from the tree
		{PID: 31, PPID: 30},
		{PID: 40, PPID: 13}, // no start time: link followed
	}
	var got []int
	for _, p := range Descendants(list, 10) {
		got = append(got, p.PID)
	}
	if want := []int{11, 12, 13, 40}; !reflect.DeepEqual(got, want) {
		t.Errorf("Descendants(10) = %v, want %v", got, want)
	}
	if d := Descendants(list, 30); len(d) != 1 || d[0].PID != 31 {
		t.Errorf("Descendants(30) = %v", d)
	}
	if d := Descendants(nil, 1); d != nil {
		t.Errorf("Descendants(nil) = %v", d)
	}
}

func FuzzProcParseStat(f *testing.F) {
	f.Add([]byte("1 (init) S 0 1 1 0 -1 4194560 1 2 3 4 5 6 7 8 20 0 1 0 9 10 11 12"))
	f.Add([]byte("1 ((x)) Z 0 1 1"))
	f.Fuzz(func(t *testing.T, b []byte) {
		s, err := parseStat(b)
		if err == nil && (s.ppid < 0 || s.pgrp < 0 || s.rss < 0 || len(s.comm) > len(b)) {
			t.Fatalf("bad result %+v", s)
		}
	})
}

func FuzzProcParseProcArgs(f *testing.F) {
	f.Add(append([]byte{2, 0, 0, 0}, "/bin/ls\x00\x00ls\x00-l\x00HOME=/\x00"...), 16)
	f.Fuzz(func(t *testing.T, b []byte, max int) {
		if max <= 0 || max > 1<<16 {
			max = 64
		}
		_, args, _, _ := parseProcArgs(b, max, true)
		n := 0
		for _, a := range args {
			n += len(a) + 1
		}
		if n > max+1 {
			t.Fatalf("%d bytes of arguments, limit %d", n, max)
		}
	})
}

func FuzzProcSplitCommandLine(f *testing.F) {
	f.Add(`p a\\\\"b c" d e`)
	f.Add(`"x" "" ""`)
	f.Fuzz(func(t *testing.T, s string) {
		r := []rune(s)
		args := splitCommandLine(r)
		n := 0
		for _, a := range args {
			n += len([]rune(a))
		}
		if len(args) == 0 || n > len(r) {
			t.Fatalf("%q: %d args, %d runes from %d", s, len(args), n, len(r))
		}
	})
}

func TestProcCapArgs(t *testing.T) {
	const m = MaxArgBytes
	x := func(n int) string { return strings.Repeat("x", n) }
	for _, c := range []struct {
		name  string
		args  []string
		want  []string
		trunc bool
	}{
		{"empty", nil, nil, false},
		{"fits", []string{"a", "b"}, []string{"a", "b"}, false},
		{"first max-1", []string{x(m - 1)}, []string{x(m - 1)}, false},
		{"first max", []string{x(m)}, []string{x(m)}, true},
		{"first max+1", []string{x(m + 1)}, []string{x(m)}, true},
		{"first max-1 then more", []string{x(m - 1), "b"}, []string{x(m - 1)}, true},
		{"first max then more", []string{x(m), "b"}, []string{x(m)}, true},
		{"exact total", []string{x(m/2 - 1), x(m/2 - 1)}, []string{x(m/2 - 1), x(m/2 - 1)}, false},
		{"total max+1", []string{x(m/2 - 1), x(m / 2)}, []string{x(m/2 - 1)}, true},
		// "é" is two bytes, so byte m falls inside one: back up one.
		{"2-byte straddle", []string{"x" + strings.Repeat("é", m/2)}, []string{"x" + strings.Repeat("é", m/2-1)}, true},
		// "€" is three bytes: m%3 == 1, so the cut lands one byte in.
		{"3-byte straddle", []string{strings.Repeat("€", m/3+1)}, []string{strings.Repeat("€", m/3)}, true},
		// "😀" is four bytes, ending exactly at m: no back-up.
		{"4-byte at boundary", []string{strings.Repeat("😀", m/4+1)}, []string{strings.Repeat("😀", m/4)}, true},
		// Three bytes in: back up the full three.
		{"4-byte straddle", []string{"xxx" + strings.Repeat("😀", m/4)}, []string{"xxx" + strings.Repeat("😀", m/4-1)}, true},
	} {
		got, trunc := capArgs(c.args, m)
		if trunc != c.trunc || !reflect.DeepEqual(got, c.want) {
			t.Errorf("%s: got %d args (first len %d), trunc %v; want %d args, trunc %v", c.name, len(got), firstLen(got), trunc, len(c.want), c.trunc)
		}
	}
	if m%3 != 1 || m%4 != 0 {
		t.Fatalf("MaxArgBytes %d changed: fix the straddle cases", m)
	}
}

func firstLen(a []string) int {
	if len(a) == 0 {
		return -1
	}
	return len(a[0])
}

func FuzzProcCapArgs(f *testing.F) {
	f.Add("é€😀", "ab", 4)
	f.Add("xxxx", "", 4)
	f.Fuzz(func(t *testing.T, a, b string, max int) {
		if max < 0 || max > 64 {
			return
		}
		got, _ := capArgs([]string{a, b}, max)
		n := 0
		for _, s := range got {
			n += len(s)
		}
		if n > max || len(got) > 2 || (utf8.ValidString(a) && len(got) > 0 && !utf8.ValidString(got[0])) {
			t.Fatalf("capArgs(%q, %q, %d) = %q", a, b, max, got)
		}
	})
}
