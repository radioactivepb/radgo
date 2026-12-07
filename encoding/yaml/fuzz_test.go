package yaml

import (
	"bytes"
	"testing"
)

func FuzzParse(f *testing.F) {
	for _, c := range []string{
		doc, "a: &x [1, {b: *x2}]\n", "? [a, b]\n: c\n", "- |+\n  x\n\n- >-\n  y\n  z\n",
		"%YAML 1.2\n--- !!map\n&a k: !t v\n...\n---\n'q''s'\n", "\"a\\\n  b\\x41\\u00e9\"\n",
		"{a: 1, ? b, c: }\n", "[a: b, ? c : d, :e]\n", "<<: *m\n", "- - - - x\n", "a:\n\t- b\n",
	} {
		f.Add([]byte(c))
	}
	f.Fuzz(func(t *testing.T, src []byte) {
		docs, err := Parse(src)
		if err != nil {
			return
		}
		// Decoding must not panic or run away.
		var v any
		for _, d := range docs {
			_ = d.Decode(&v)
		}
		var out bytes.Buffer
		enc := NewEncoder(&out)
		for _, d := range docs {
			if err := enc.Encode(d); err != nil {
				t.Fatalf("Encode: %v", err)
			}
		}
		docs2, err := Parse(out.Bytes())
		if err != nil {
			t.Fatalf("re-parse: %v\ninput: %q\nwritten:\n%s", err, src, out.Bytes())
		}
		if len(docs) != len(docs2) {
			t.Fatalf("%d documents became %d\ninput: %q\nwritten:\n%s", len(docs), len(docs2), src, out.Bytes())
		}
		for i := range docs {
			if err := sameNode(docs[i], docs2[i], "doc"); err != nil {
				t.Fatalf("round trip: %v\ninput: %q\nwritten:\n%s", err, src, out.Bytes())
			}
		}
	})
}
