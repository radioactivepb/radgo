package ini

import (
	"reflect"
	"testing"
)

func FuzzParse(f *testing.F) {
	for _, s := range []string{
		"[a]\nk=v\n", "k: v\n  more\n", "[DEFAULT]\nx\n", "; c\n[s]\nq = \"a b\" ; c\n",
		"[a]\nk = 1\nk = 2\n", "\xef\xbb\xbf[a]\n", "[]\n", "a=\n  b\n",
	} {
		f.Add([]byte(s), uint8(0))
	}
	f.Fuzz(func(t *testing.T, data []byte, flags uint8) {
		o := Options{
			InlineComments:  flags&1 != 0,
			NoContinuation:  flags&2 != 0,
			NoGlobal:        flags&4 != 0,
			NoBareKeys:      flags&8 != 0,
			Strict:          flags&16 != 0,
			Quotes:          flags&32 != 0,
			CaseInsensitive: flags&64 != 0,
		}
		file, err := Parse(data, o)
		if err != nil {
			return
		}
		// Maps must not panic on whatever was parsed.
		var m map[string]map[string]string
		_ = o.Unmarshal(data, &m)
		var g map[string]string
		_ = o.Unmarshal(data, &g)
		out, err := o.Marshal(m)
		if err != nil {
			return
		}
		again, err := Parse(out, o)
		if err != nil {
			t.Fatalf("marshal output does not parse: %v\n%q", err, out)
		}
		var m2 map[string]map[string]string
		if err := o.Unmarshal(out, &m2); err != nil {
			t.Fatalf("round trip: %v\n%q", err, out)
		}
		if !reflect.DeepEqual(m, m2) {
			t.Fatalf("round trip differs:\n%q\n%v\n%v", out, m, m2)
		}
		_ = again
		_ = file
	})
}
