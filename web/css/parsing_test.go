package css

import (
	"encoding/json"
	"fmt"
	"math"
	"os"
	"reflect"
	"strings"
	"testing"
)

// The css-parsing-tests suite (testdata/parsing, from
// github.com/SimonSapin/css-parsing-tests) encodes inputs and expected
// results as JSON pairs. Most files follow the 2021 CRD of CSS Syntax;
// this package follows the current Editor's Draft, so the harness
// translates the few representations that changed (match tokens such as
// "~=" are now two delims) and lists cases whose expected results come
// from the old algorithms.

func loadPairs(t *testing.T, name string) [][2]any {
	t.Helper()
	b, err := os.ReadFile("testdata/parsing/" + name)
	if err != nil {
		t.Fatal(err)
	}
	var raw []any
	if err := json.Unmarshal(b, &raw); err != nil {
		t.Fatal(err)
	}
	var pairs [][2]any
	for i := 0; i+1 < len(raw); i += 2 {
		pairs = append(pairs, [2]any{raw[i], raw[i+1]})
	}
	return pairs
}

func jsonValues(vs []Value) []any {
	out := []any{}
	for _, v := range vs {
		out = append(out, jsonValue(v)...)
	}
	return out
}

// jsonValue returns the representation of one component value; old
// match tokens are split by the expectation rewriter instead, so this
// always returns one item.
func jsonValue(v Value) []any {
	num := func(kind string) []any {
		typ := "number"
		if v.Integer {
			typ = "integer"
		}
		return []any{kind, v.Repr, v.Num, typ}
	}
	switch v.Type {
	case Ident:
		return []any{[]any{"ident", v.Value}}
	case AtKeyword:
		return []any{[]any{"at-keyword", v.Value}}
	case Hash:
		typ := "unrestricted"
		if v.HashID {
			typ = "id"
		}
		return []any{[]any{"hash", v.Value, typ}}
	case String:
		return []any{[]any{"string", v.Value}}
	case BadString:
		return []any{[]any{"error", "bad-string"}}
	case URL:
		return []any{[]any{"url", v.Value}}
	case BadURL:
		return []any{[]any{"error", "bad-url"}}
	case Delim:
		return []any{v.Value}
	case Number:
		return []any{num("number")}
	case Percentage:
		return []any{num("percentage")}
	case Dimension:
		return []any{append(num("dimension"), v.Unit)}
	case UnicodeRange:
		return []any{[]any{"unicode-range", float64(v.Start), float64(v.End)}}
	case Whitespace:
		return []any{" "}
	case CDO:
		return []any{"<!--"}
	case CDC:
		return []any{"-->"}
	case Colon:
		return []any{":"}
	case Semicolon:
		return []any{";"}
	case Comma:
		return []any{","}
	case RightBracket:
		return []any{[]any{"error", "]"}}
	case RightParen:
		return []any{[]any{"error", ")"}}
	case RightBrace:
		return []any{[]any{"error", "}"}}
	case LeftBrace:
		return []any{append([]any{"{}"}, jsonValues(v.Children)...)}
	case LeftBracket:
		return []any{append([]any{"[]"}, jsonValues(v.Children)...)}
	case LeftParen:
		return []any{append([]any{"()"}, jsonValues(v.Children)...)}
	case Function:
		return []any{append([]any{"function", v.Value}, jsonValues(v.Children)...)}
	}
	return []any{fmt.Sprintf("?%v", v.Type)}
}

func jsonDecl(d Declaration) any {
	return []any{"declaration", d.Name, jsonValues(d.Value), d.Important}
}

func jsonRule(r *Rule) any {
	switch r.Kind {
	case AtRule:
		var block any
		if r.HasBlock {
			block = jsonValues(r.Block)
		}
		return []any{"at-rule", r.Name, jsonValues(r.Prelude), block}
	case QualifiedRule:
		return []any{"qualified rule", jsonValues(r.Prelude), jsonValues(r.Block)}
	}
	return "nested declarations"
}

// rewriteOld translates 2021-CRD token representations into current
// ones: the match tokens and the column token became delims, and EOF in
// a string or URL is no longer reported in the token list.
func rewriteOld(x any) any {
	switch x := x.(type) {
	case []any:
		var out []any = []any{}
		for _, e := range x {
			if a, ok := e.([]any); ok && len(a) == 2 && a[0] == "error" && (a[1] == "eof-in-string" || a[1] == "eof-in-url") {
				continue
			}
			if s, ok := e.(string); ok {
				switch s {
				case "~=", "|=", "^=", "$=", "*=", "||":
					out = append(out, s[:1], s[1:])
					continue
				}
			}
			out = append(out, rewriteOld(e))
		}
		return out
	}
	return x
}

// equalJSON compares with a tolerance for float noise in numbers.
func equalJSON(a, b any) bool {
	switch a := a.(type) {
	case float64:
		bf, ok := b.(float64)
		if !ok {
			return false
		}
		if a == bf {
			return true
		}
		return math.Abs(a-bf) <= 1e-6*math.Max(math.Abs(a), math.Abs(bf))
	case []any:
		bs, ok := b.([]any)
		if !ok || len(a) != len(bs) {
			return false
		}
		for i := range a {
			if !equalJSON(a[i], bs[i]) {
				return false
			}
		}
		return true
	}
	return reflect.DeepEqual(a, b)
}

func show(x any) string {
	b, _ := json.Marshal(x)
	return string(b)
}

type suiteCase struct {
	file string
	run  func(input string) any
	// skip lists inputs whose expectations follow the 2021 CRD
	// algorithms, with the reason.
	skip map[string]string
}

func runSuite(t *testing.T, c suiteCase) {
	t.Run(strings.TrimSuffix(c.file, ".json"), func(t *testing.T) {
		pass, skipped := 0, 0
		for _, p := range loadPairs(t, c.file) {
			in, _ := p[0].(string)
			if _, ok := c.skip[in]; ok {
				skipped++
				continue
			}
			want := rewriteOld(p[1])
			got := c.run(in)
			if !equalJSON(got, want) {
				t.Errorf("input %q\n got %s\nwant %s", in, show(got), show(want))
				continue
			}
			pass++
		}
		t.Logf("%d pass, %d skipped (old algorithm)", pass, skipped)
	})
}

func errorJSON(err error) any {
	switch err {
	case ErrEmpty:
		return []any{"error", "empty"}
	case ErrExtraInput:
		return []any{"error", "extra-input"}
	}
	return []any{"error", "invalid"}
}

// blockJSON parses in as a stylesheet (top) or block contents, listing
// rules, declarations and ["error","invalid"] in source order.
func blockJSON(in string, top bool) any {
	src := Preprocess(in)
	items := []any{}
	p := &parser{src: src}
	p.onError = func(k string) { items = append(items, []any{"error", k}) }
	s := &stream{v: group(src, false)}
	if top {
		rulesHook(p, s, &items)
	} else {
		blockItems(p, s, &items)
	}
	return items
}

// rulesHook mirrors stylesheetContents, appending each rule as it is
// produced so that errors land in order.
func rulesHook(p *parser, s *stream, items *[]any) {
	for {
		switch s.nextType() {
		case Whitespace, CDO, CDC:
			s.i++
		case EOF:
			return
		case AtKeyword:
			*items = append(*items, jsonRule(p.atRule(s, false)))
		default:
			if r, _ := p.qualifiedRule(s, EOF, false); r != nil {
				*items = append(*items, jsonRule(r))
			}
		}
	}
}

// blockItems mirrors blockContents for the test representation: every
// declaration, rule and error in source order.
func blockItems(p *parser, s *stream, items *[]any) {
	for {
		switch s.nextType() {
		case Whitespace, Semicolon:
			s.i++
		case EOF, RightBrace:
			return
		case AtKeyword:
			*items = append(*items, jsonRule(p.atRule(s, true)))
		default:
			mark := s.i
			hook := p.onError
			p.onError = nil
			d, ok := p.declaration(s, true, true)
			p.onError = hook
			if ok {
				*items = append(*items, jsonDecl(d))
				continue
			}
			s.i = mark
			if r, _ := p.qualifiedRule(s, Semicolon, true); r != nil {
				*items = append(*items, jsonRule(r))
			}
		}
	}
}

func TestParsingSuite(t *testing.T) {
	runSuite(t, suiteCase{file: "component_value_list.json", run: func(in string) any {
		if strings.Contains(strings.ToLower(in), "u+") {
			// The 2021 tokenizer always produced unicode-range
			// tokens; now only unicode-range values do.
			return jsonValues(group(Preprocess(in), true))
		}
		return jsonValues(ParseComponentValues(in))
	}, skip: map[string]string{
		"\\- red0 -red --red -\\-red\\ blue 0red -0red \x00red _Red .red rêd r\\êd \x7f\u0080\u0081": "U+0080 and U+0081 are no longer ident code points",
	}})
	runSuite(t, suiteCase{file: "one_component_value.json", run: func(in string) any {
		v, err := ParseComponentValue(in)
		if err != nil {
			return errorJSON(err)
		}
		return jsonValue(v)[0]
	}})
	runSuite(t, suiteCase{file: "one_declaration.json", run: func(in string) any {
		d, err := ParseDeclaration(in)
		if err != nil {
			return errorJSON(err)
		}
		return jsonDecl(d)
	}, skip: map[string]string{
		// The 2021 algorithm consumed to EOF and kept whitespace
		// around the value; now the value is trimmed and ";" ends it.
		"\n/**/ foo: ":                         "value trimmed",
		"foo:;":                                "semicolon ends the declaration",
		"foo:;bar:;":                           "semicolon ends the declaration",
		"foo: 9000  !Important":                "value trimmed",
		"foo: 9000  ! /**/\t IMPORTant /**/\f": "value trimmed",
		"foo: 9000  /* Dotted capital I */!İmportant": "value trimmed",
		"foo: 9000  !important!":                      "value trimmed",
		"foo: 9000  important":                        "value trimmed",
	}})
	runSuite(t, suiteCase{file: "one_rule.json", run: func(in string) any {
		r, err := ParseRule(in)
		if err != nil {
			return errorJSON(err)
		}
		return jsonRule(r)
	}})
	runSuite(t, suiteCase{file: "blocks_contents.json", run: func(in string) any {
		return blockJSON(in, false)
	}})
	runSuite(t, suiteCase{file: "stylesheet.json", run: func(in string) any {
		return blockJSON(in, true)
	}})
	runSuite(t, suiteCase{file: "rule_list.json", run: func(in string) any {
		return blockJSON(in, true)
	}, skip: map[string]string{
		// "Parse a list of rules" (non-top-level, CDO/CDC kept) is gone;
		// "parse a stylesheet's contents" always skips them.
		" /* CDO/CDC are not special */ <!-- --> {": "CDO/CDC skipped",
		"div {} -->": "CDO/CDC skipped",
	}})
	runSuite(t, suiteCase{file: "declaration_list.json", run: func(in string) any {
		return blockJSON(in, false)
	}, skip: map[string]string{
		"@ media screen { div{;}} a:b;; @media print{div{": "now parsed as a nested rule (see blocks_contents.json)",
	}})
}

func TestAnBSuite(t *testing.T) {
	for _, p := range loadPairs(t, "An+B.json") {
		in := p[0].(string)
		a, b, ok := ParseAnB(ParseComponentValues(in))
		var got any
		if ok {
			got = []any{float64(a), float64(b)}
		}
		if !equalJSON(got, p[1]) {
			t.Errorf("ParseAnB(%q) = %v, want %v", in, show(got), show(p[1]))
		}
	}
}

func TestStylesheetBytesSuite(t *testing.T) {
	for _, p := range loadPairs(t, "stylesheet_bytes.json") {
		in := p[0].(map[string]any)
		str := in["css_bytes"].(string)
		var raw []byte
		for _, r := range str {
			raw = append(raw, byte(r))
		}
		label := func(k string) string { s, _ := in[k].(string); return s }
		text, enc := DecodeStylesheet(raw, label("protocol_encoding"), label("environment_encoding"))
		got := []any{blockJSON(text, true), strings.ToLower(enc.Name())}
		if !equalJSON(got, rewriteOld(p[1])) {
			t.Errorf("input %q %v\n got %s\nwant %s", str, in, show(got), show(p[1]))
		}
	}
}
