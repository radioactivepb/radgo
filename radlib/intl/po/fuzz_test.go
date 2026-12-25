package po

import (
	"bytes"
	"errors"
	"os"
	"reflect"
	"strings"
	"testing"
)

func FuzzReadPO(f *testing.F) {
	f.Add(poSample)
	f.Add(poRu)
	f.Add("#~| msgid \"a\"\n#~ msgctxt \"c\"\n#~ msgid \"\"\n#~ msgstr \"\"\n")
	f.Add("msgid \"a\"\nmsgid_plural \"\"\nmsgstr[0] \"\\x41\\0\"\n")
	f.Fuzz(func(t *testing.T, in string) {
		file, err := ReadPO(strings.NewReader(in), &Options{MaxItems: 1000})
		if err != nil {
			return
		}
		var b bytes.Buffer
		if err := file.WritePO(&b); err != nil {
			t.Fatal(err)
		}
		again, err := ReadPO(bytes.NewReader(b.Bytes()), nil)
		if err != nil {
			t.Fatalf("written file does not read: %v\n%s", err, b.String())
		}
		if !reflect.DeepEqual(poFuzzNorm(file), poFuzzNorm(again)) {
			t.Fatalf("round trip differs:\n%#v\n%#v\n%s", file, again, b.String())
		}
		var mo bytes.Buffer
		if err := file.WriteMO(&mo); err != nil {
			return // duplicates, NULs
		}
		if _, err := ReadMO(bytes.NewReader(mo.Bytes()), nil); err != nil {
			t.Fatalf("written mo does not read: %v", err)
		}
		file.Messages("ru", nil)
	})
}

// poFuzzNorm makes nil and empty slices compare equal.
func poFuzzNorm(f *File) *File {
	g := *f
	norm := func(e Entry) Entry {
		for _, p := range []*[]string{&e.Comments, &e.ExtractedComments, &e.References, &e.Flags} {
			if len(*p) == 0 {
				*p = nil
			}
		}
		return e
	}
	g.Header = norm(g.Header)
	g.Entries = nil
	for _, e := range f.Entries {
		n := norm(*e)
		g.Entries = append(g.Entries, &n)
	}
	return &g
}

func FuzzReadMO(f *testing.F) {
	for _, name := range []string{"ru_le_hash.mo", "ru_be.mo"} {
		data, err := os.ReadFile("testdata/" + name)
		if err != nil {
			f.Fatal(err)
		}
		f.Add(data)
	}
	if b, err := os.ReadFile("testdata/gettext/sysdep.mo"); err == nil {
		f.Add(b)
	}
	f.Fuzz(func(t *testing.T, in []byte) {
		file, err := ReadMO(bytes.NewReader(in), &Options{MaxSize: 1 << 16, MaxItems: 1000})
		if err != nil {
			if !errors.Is(err, ErrFormat) && !errors.Is(err, ErrTooLarge) && !errors.Is(err, ErrUnsupported) {
				t.Fatalf("unexpected error %v", err)
			}
			return
		}
		var b bytes.Buffer
		if err := file.WriteMO(&b); err != nil {
			return
		}
		if _, err := ReadMO(bytes.NewReader(b.Bytes()), nil); err != nil {
			t.Fatalf("written mo does not read: %v", err)
		}
		file.Messages("pl", nil)
	})
}

func FuzzPluralForms(f *testing.F) {
	f.Add("nplurals=3; plural=(n%10==1 && n%100!=11 ? 0 : n%10>=2 && n%10<=4 && (n%100<10 || n%100>=20) ? 1 : 2);", "ru")
	f.Add("nplurals=6; plural=(n==0 ? 0 : n==1 ? 1 : n==2 ? 2 : n%100>=3 && n%100<=10 ? 3 : n%100>=11 ? 4 : 5);", "ar")
	f.Add("nplurals=2; plural=!(n/0) || n-1 >= 18446744073709551615;", "en")
	f.Fuzz(func(t *testing.T, s, tag string) {
		pf, err := ParsePluralForms(s)
		if err != nil {
			if !errors.Is(err, ErrPluralForms) {
				t.Fatalf("unexpected error %v", err)
			}
			return
		}
		for _, n := range []uint64{0, 1, 2, 5, 11, 21, 101, 1 << 32, 1<<64 - 1} {
			if i := pf.Index(n); i < 0 || i >= pf.N {
				t.Fatalf("Index(%d) = %d with N %d", n, i, pf.N)
			}
		}
		if len(tag) > 20 {
			return
		}
		e := &Entry{ID: "x", IDPlural: "xs"}
		for i := 0; i < pf.N; i++ {
			e.Str = append(e.Str, "{count} #")
		}
		file := &File{Header: Entry{Str: []string{"Plural-Forms: " + strings.ReplaceAll(s, "\n", " ") + "\n"}}, Entries: []*Entry{e}}
		if _, err := file.Messages(tag, nil); err != nil && !errors.Is(err, ErrPluralMismatch) && !errors.Is(err, ErrPluralForms) {
			t.Fatalf("Messages: %v", err)
		}
	})
}
