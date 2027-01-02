package css

import (
	"testing"
)

// normalize collapses runs of whitespace values so that round trips can
// be compared (CSS Syntax 9 allows them to merge).
func normalize(vs []Value) any {
	var out []Value
	for _, v := range vs {
		if v.Type == Whitespace && len(out) > 0 && out[len(out)-1].Type == Whitespace {
			continue
		}
		v.Children = nil
		out = append(out, v)
	}
	res := []any{}
	for i, v := range out {
		item := []any{jsonValue(v)[0]}
		_ = i
		res = append(res, item...)
	}
	// Recurse into children separately so block contents normalize too.
	j := 0
	for _, v := range vs {
		if v.Type == Whitespace && j > 0 && out[j-1].Type == Whitespace {
			continue
		}
		if len(v.Children) > 0 {
			res[j] = []any{res[j], normalize(v.Children)}
		}
		j++
	}
	return res
}

func checkRoundTrip(t *testing.T, in string) {
	t.Helper()
	vs := ParseComponentValues(in)
	out := Serialize(vs)
	again := ParseComponentValues(out)
	if a, b := show(normalize(vs)), show(normalize(again)); a != b {
		t.Errorf("round trip of %q via %q\n first %s\nsecond %s", in, out, a, b)
	}
}

func TestSerializeRoundTrip(t *testing.T) {
	for _, f := range []string{"component_value_list.json", "one_component_value.json", "stylesheet.json", "one_rule.json", "blocks_contents.json"} {
		for _, p := range loadPairs(t, f) {
			if in, ok := p[0].(string); ok {
				checkRoundTrip(t, in)
			}
		}
	}
	for _, in := range []string{
		"a b", "a/**/b", "1px-2", "#a-1", "@a b", "1e3", `1\65 3`, `1\65x`,
		"a(b)c", "- -a", "--", "-", "1%2", "url(a b)", `url(a\)b)`, "u+1",
		"a\\\n", "1 .5", "+.5", "-.5em", "#-", "@-", ".1.2", "/ *",
		"\"a\nb", "x\x01y", "1e-7", "10E+2px", "-\\31 x", "\\-",
	} {
		checkRoundTrip(t, in)
	}
}

func TestSerializeIdent(t *testing.T) {
	for in, want := range map[string]string{
		"a": "a", "1a": `\31 a`, "-1": `-\31 `, "-": `\-`, "--": "--",
		"a b": `a\ b`, "a\x00": "a�", "\x7f": `\7f `, "é": "é", "a.b": `a\.b`,
	} {
		if got := SerializeIdent(in); got != want {
			t.Errorf("SerializeIdent(%q) = %q, want %q", in, got, want)
		}
	}
	if got := SerializeString("a\"b\\c\n"); got != `"a\"b\\c\a "` {
		t.Errorf("SerializeString = %q", got)
	}
}

func FuzzSerialize(f *testing.F) {
	for _, s := range []string{"a b", "url(x)", "1e3px", "#a{b:c}", "@m (x) {y}", `\31 `, "a(b[c{d"} {
		f.Add(s)
	}
	f.Fuzz(func(t *testing.T, in string) {
		// Past MaxNesting an opening token stays plain, and the text that
		// is written does not read back the same. Shorter input can't nest
		// that deep.
		if len(in) <= MaxNesting {
			checkRoundTrip(t, in)
		}
		ParseStylesheet(in)
		ParseBlockContents(in)
		ParseDeclarations(in)
		ParseAnB(ParseComponentValues(in))
	})
}
