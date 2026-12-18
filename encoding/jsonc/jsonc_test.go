package jsonc

import (
	"bytes"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"math"
	"reflect"
	"strings"
	"testing"
	"testing/iotest"
)

func TestStandardizeComments(t *testing.T) {
	cases := []struct{ in, want string }{
		{`{"a":1}`, `{"a":1}`},
		{"// c\n1", "    \n1"},
		{"1 // c", "1     "},
		{"/* a\r\nb */[]", "    \r\n    []"},
		{`{/**/"a"/**/:/**/1/**/}`, `{    "a"    :    1    }`},
		{"[1,/*x*/2,]", "[1,     2 ]"},
		{`{"a":[],}`, `{"a":[] }`},
		{"\xef\xbb\xbf[]", "   []"},
		{"[1/**/]", "[1    ]"},
		{"[1]//\r2", ""},
		{"// é\n0", "    \n0"},
	}
	for _, c := range cases {
		out, err := Standardize([]byte(c.in))
		if c.want == "" {
			if err == nil {
				t.Errorf("%q: accepted as %q", c.in, out)
			}
			continue
		}
		if err != nil {
			t.Errorf("%q: %v", c.in, err)
			continue
		}
		if c.in == "// é\n0" {
			c.want = strings.Repeat(" ", len("// é")) + "\n0"
		}
		if string(out) != c.want {
			t.Errorf("%q: %q, want %q", c.in, out, c.want)
		}
	}
	for _, bad := range []string{"/* x", "1 /", "[1,,]", "[,]", "{,}", "[1,]/*", `{"a":1,,}`, "/*/", "[1 2]", "\x00", "[\"\xff\"]", "// \xff\n1"} {
		if Valid([]byte(bad)) {
			t.Errorf("%q accepted", bad)
		}
	}
	if !Valid([]byte("1//x\r")) || !Valid([]byte("1/**/2"[:5])) {
		t.Error("valid input rejected")
	}
	if (&Options{DisallowTrailingCommas: true}).Valid([]byte("[1,]")) || !(&Options{DisallowTrailingCommas: true}).Valid([]byte("[1/**/]")) {
		t.Error("DisallowTrailingCommas")
	}
}

func TestSyntaxErrorPosition(t *testing.T) {
	cases := []struct {
		in             string
		line, col, off int
		msg            string
	}{
		{"{\n  \"a\": x\n}", 2, 8, 9, "invalid character 'x' looking for beginning of value"},
		{"[1,\r\n2,\r3 4]", 3, 3, 10, "invalid character '4' after array element"},
		{"", 1, 1, 0, "empty document"},
		{"/* x", 1, 1, 0, "unterminated block comment"},
		{"[1]]", 1, 4, 3, "invalid character ']' after top-level value"},
	}
	for _, c := range cases {
		err := Unmarshal([]byte(c.in), new(any))
		var se *SyntaxError
		if !errors.As(err, &se) || se.Line != c.line || se.Column != c.col || se.Offset != int64(c.off) || se.Msg != c.msg {
			t.Errorf("%q: %#v", c.in, err)
		}
	}
	err := Unmarshal([]byte("{\n  \"a\": 1,\n  \"\\u0061\": 2\n}"), new(any))
	if err == nil || err.Error() != `jsonc: line 3, column 3: duplicate key "a" (first at line 2, column 3)` {
		t.Errorf("duplicate: %v", err)
	}
}

func TestDuplicateKeys(t *testing.T) {
	for in, dup := range map[string]bool{
		`{"a":1,"a":2}`:                      true,
		`{"\ud800":1,"\udc00":2,"\ufffd":3}`: true,
		"{\"\\ud800\":1,\"\uFFFD\":3}":       true,
		`{"😀":1,"\ud83d\ude00":2}`:           true,
		`{"k":1,"K":2}`:                      false,
		`{"a":{"a":1},"b":{"a":2}}`:          false,
		`[{"a":1},{"a":1}]`:                  false,
	} {
		err := Unmarshal([]byte(in), new(any))
		if errors.Is(err, ErrDuplicateKey) != dup {
			t.Errorf("%s: %v", in, err)
		}
		if (&Options{AllowDuplicateKeys: true}).Unmarshal([]byte(in), new(any)) != nil {
			t.Errorf("%s: AllowDuplicateKeys", in)
		}
	}
	if ErrDuplicateKey.Error() != "json: duplicate object member" {
		t.Error(ErrDuplicateKey)
	}
}

func TestTypeErrorOffset(t *testing.T) {
	type A struct{ A int }
	type B struct{ B string }
	cases := []struct {
		in    string
		v     func() any
		start int64
	}{
		{`{"A": "x"}`, func() any { return new(A) }, 6},
		{`{"B": 5}`, func() any { return new(B) }, 6},
		{`[true]`, func() any { return new([]int) }, 1},
		{`{"A": {"z":1}}`, func() any { return new(A) }, 6},
		{`{"A": [1,2]}`, func() any { return new(A) }, 6},
		{`{"A": 1e400}`, func() any { return new(map[string]float64) }, 6},
		{"{\"a\": 1e400\n\n   \n}", func() any { return new(any) }, 6},
		{`[1, 1e400 , 2]`, func() any { return new(any) }, 4},
		{`[1e400]`, func() any { return new(any) }, 1},
		{`["a", 1e400]`, func() any { return new(any) }, 6},
		{`1e400`, func() any { return new(any) }, 0},
		{`[[1e400]]`, func() any { return new(any) }, 2},
	}
	for _, c := range cases {
		for _, variant := range []struct {
			in   string
			move int64
		}{
			{c.in, 0},
			{strings.ReplaceAll(c.in, "]", "/* c */]"), 0},
		} {
			err := Unmarshal([]byte(variant.in), c.v())
			var de *DecodeError
			var ute *json.UnmarshalTypeError
			if !errors.As(err, &de) || !errors.As(err, &ute) || de.Offset != c.start || ute.Offset != c.start {
				t.Errorf("%q: %v (offset %v)", variant.in, err, de)
			}
		}
		// In a stream, behind a comment and another value.
		prefix := "/* c */ 7\n"
		d := NewDecoder(strings.NewReader(prefix+c.in), nil)
		if err := d.Decode(new(any)); err != nil {
			t.Fatal(err)
		}
		err := d.Decode(c.v())
		var de *DecodeError
		if !errors.As(err, &de) || de.Offset != c.start+int64(len(prefix)) || de.Line < 2 {
			t.Errorf("stream %q: %v", c.in, err)
		}
	}
	// Unknown fields have no position.
	err := (&Options{DisallowUnknownFields: true}).Unmarshal([]byte(`{"x":1}`), new(struct{ A int }))
	var de *DecodeError
	if !errors.As(err, &de) || de.Offset != -1 || de.Line != 0 || !strings.HasPrefix(err.Error(), "jsonc: json: unknown field") {
		t.Errorf("unknown field: %v", err)
	}
	var iue *json.InvalidUnmarshalError
	if err := Unmarshal([]byte(`1`), nil); !errors.As(err, &iue) {
		t.Errorf("nil target: %v", err)
	}
}

func TestOptionsDecode(t *testing.T) {
	var v any
	if err := (&Options{UseNumber: true}).Unmarshal([]byte(`/**/ 1.50 //`), &v); err != nil || v != json.Number("1.50") {
		t.Errorf("UseNumber: %v %v", v, err)
	}
	v = "kept"
	if err := (&Options{AllowEmpty: true}).Unmarshal([]byte(" // nothing\n"), &v); err != nil || v != "kept" {
		t.Errorf("AllowEmpty: %v %v", v, err)
	}
	if out, err := (&Options{AllowEmpty: true}).Standardize([]byte("/**/")); err != nil || string(out) != "    " {
		t.Errorf("AllowEmpty Standardize: %q %v", out, err)
	}
	if err := Unmarshal([]byte(" // nothing\n"), &v); err == nil {
		t.Error("empty accepted")
	}
	var o *Options
	if err := o.Unmarshal([]byte(`[1,]`), &v); err != nil {
		t.Errorf("nil Options: %v", err)
	}
	if (&Options{Strict: true}).Valid([]byte("\xef\xbb\xbf1")) || !Valid([]byte("\xef\xbb\xbf1")) {
		t.Error("BOM")
	}
}

func TestStandardizeInPlace(t *testing.T) {
	b := []byte(`{"a": /* x */ 1,}`)
	if err := StandardizeInPlace(b); err != nil || string(b) != `{"a":         1 }` {
		t.Errorf("%q %v", b, err)
	}
	bad := []byte(`{"a": /* x */ 1,,}`)
	orig := string(bad)
	if err := StandardizeInPlace(bad); err == nil || string(bad) != orig {
		t.Errorf("modified on error: %q", bad)
	}
}

func TestLimits(t *testing.T) {
	deep := func(n int) []byte { return []byte(strings.Repeat("[", n) + strings.Repeat("]", n)) }
	for _, max := range []int{0, -5, 3, 20000} {
		want := max
		if max <= 0 {
			want = DefaultMaxDepth
		}
		if max > 10000 {
			want = 10000
		}
		o := &Options{MaxDepth: max}
		if !o.Valid(deep(want)) {
			t.Errorf("MaxDepth %d: depth %d rejected", max, want)
		}
		err := o.Unmarshal(deep(want+1), new(any))
		var le *LimitError
		var se *SyntaxError
		if !errors.As(err, &le) || le.Limit != "MaxDepth" || le.Max != int64(want) || !errors.Is(err, ErrTooLarge) ||
			!errors.As(err, &se) || se.Offset != int64(want) {
			t.Errorf("MaxDepth %d: %v", max, err)
		}
	}
	o := &Options{MaxSize: 10}
	err := o.Unmarshal([]byte(`[1,2,3,4,5]`), new(any))
	var le *LimitError
	var se *SyntaxError
	if !errors.As(err, &le) || le.Limit != "MaxSize" || !errors.As(err, &se) || se.Offset != 10 || o.Valid([]byte(`[1,2,3,4,5]`)) {
		t.Errorf("MaxSize: %v", err)
	}
	if le.Error() != "jsonc: too large: over MaxSize (10 bytes)" {
		t.Errorf("message %q", le.Error())
	}
	// The Decoder counts per value, stream-absolute.
	d := NewDecoder(strings.NewReader(`[1] [2] [1,2,3,4,5,6,7,8]`), &Options{MaxSize: 10})
	if d.Decode(new(any)) != nil || d.Decode(new(any)) != nil {
		t.Fatal("small values")
	}
	err = d.Decode(new(any))
	if !errors.As(err, &se) || se.Offset != 17 || !errors.Is(err, ErrTooLarge) {
		t.Errorf("decoder MaxSize: %#v", err)
	}
	if d.Decode(new(any)) != err || !d.More() {
		t.Error("not sticky")
	}
	// A long comment after the last value.
	d = NewDecoder(strings.NewReader(`1 /* `+strings.Repeat("x", 100)+` */`), &Options{MaxSize: 20})
	if d.Decode(new(any)) != nil || !d.More() || !errors.Is(d.Decode(new(any)), ErrTooLarge) {
		t.Error("long trailing comment")
	}
}

type jsoncErrReader struct{}

func (jsoncErrReader) Read([]byte) (int, error) { return 0, errors.New("boom") }

func TestDecoderMore(t *testing.T) {
	cases := []struct {
		in     string
		more   bool
		decode error
	}{
		{`{"n":1} /* unterminated`, true, io.ErrUnexpectedEOF},
		{`{"n":1} /`, true, io.ErrUnexpectedEOF},
		{"{\"n\":1} \x00", true, &SyntaxError{}},
		{`{"n":1} // c`, false, io.EOF},
		{`{"n":1}   `, false, io.EOF},
		{`{"n":1} {"n": `, true, io.ErrUnexpectedEOF},
	}
	for _, c := range cases {
		for _, r := range []io.Reader{strings.NewReader(c.in), iotest.OneByteReader(strings.NewReader(c.in))} {
			d := NewDecoder(r, nil)
			if err := d.Decode(new(any)); err != nil {
				t.Fatalf("%q: %v", c.in, err)
			}
			if d.InputOffset() != 7 {
				t.Errorf("%q: InputOffset %d", c.in, d.InputOffset())
			}
			if d.More() != c.more {
				t.Errorf("%q: More %v", c.in, !c.more)
			}
			err := d.Decode(new(any))
			if _, ok := c.decode.(*SyntaxError); ok {
				var se *SyntaxError
				if !errors.As(err, &se) {
					t.Errorf("%q: %v", c.in, err)
				}
			} else if err != c.decode {
				t.Errorf("%q: %v, want %v", c.in, err, c.decode)
			}
			if c.decode != io.EOF && (d.Decode(new(any)) != err || !d.More()) {
				t.Errorf("%q: error not sticky", c.in)
			}
		}
	}
	d := NewDecoder(io.MultiReader(strings.NewReader("1 "), jsoncErrReader{}), nil)
	if err := d.Decode(new(any)); err != nil {
		t.Fatal(err)
	}
	if !d.More() || d.Decode(new(any)) == nil || d.Decode(new(any)).Error() != "boom" {
		t.Error("read error")
	}
	var zero Decoder
	if !zero.More() || zero.Decode(new(any)) == nil || zero.InputOffset() != 0 {
		t.Error("zero Decoder")
	}
	// A DecodeError is not sticky.
	d = NewDecoder(strings.NewReader(`"x" 2`), nil)
	var n int
	if err := d.Decode(&n); err == nil {
		t.Fatal("string into int")
	}
	if err := d.Decode(&n); err != nil || n != 2 {
		t.Errorf("after DecodeError: %v %d", err, n)
	}
	// Lines across values, with CRLF split between them.
	d = NewDecoder(iotest.OneByteReader(strings.NewReader("1\r\n2\r\n [x]")), nil)
	d.Decode(new(any))
	d.Decode(new(any))
	err := d.Decode(new(any))
	var se *SyntaxError
	if !errors.As(err, &se) || se.Line != 3 || se.Column != 3 || se.Offset != 8 {
		t.Errorf("stream position: %#v", err)
	}
}

func TestDecoderSameAsUnmarshal(t *testing.T) {
	for _, in := range []string{`{"a":[1,2,{"b":null}],}`, `/*x*/ "s" // y`, "\xef\xbb\xbf[]", `-0.5e3`, `true`} {
		var a, b any
		ea := Unmarshal([]byte(in), &a)
		eb := NewDecoder(strings.NewReader(in), nil).Decode(&b)
		if fmt.Sprint(ea) != fmt.Sprint(eb) || !reflect.DeepEqual(a, b) {
			t.Errorf("%q: %v %v / %v %v", in, a, ea, b, eb)
		}
	}
}

func FuzzStandardize(f *testing.F) {
	for _, s := range []string{`{"a": 1, /* note */ "b": [true,],}`, "// x\r\n[1]", "\xef\xbb\xbf{}", `"\u00e9"`, "[1,/*\n*/2]"} {
		f.Add([]byte(s))
	}
	f.Fuzz(func(t *testing.T, src []byte) {
		o := &Options{MaxDepth: 10000}
		out, err := o.Standardize(src)
		if err != nil {
			var se *SyntaxError
			if !errors.As(err, &se) {
				t.Fatalf("error %T", err)
			}
			l, c := jsoncLineCol(src, se.Offset)
			if l != se.Line || c != se.Column {
				t.Fatalf("position %d:%d, offset says %d:%d", se.Line, se.Column, l, c)
			}
			b := bytes.Clone(src)
			if o.StandardizeInPlace(b) == nil || !bytes.Equal(b, src) {
				t.Fatal("StandardizeInPlace changed its buffer on error")
			}
			return
		}
		if len(out) != len(src) || !json.Valid(out) {
			t.Fatalf("output %q", out)
		}
		for i := range src {
			if out[i] != src[i] && out[i] != ' ' || (src[i] == '\n' || src[i] == '\r') && out[i] != src[i] {
				t.Fatalf("byte %d changed from %q to %q", i, src[i], out[i])
			}
		}
		again, err := o.Standardize(out)
		if err != nil || !bytes.Equal(again, out) {
			t.Fatal("not idempotent")
		}
		if !(&Options{Strict: true, MaxDepth: 10000}).Valid(out) {
			t.Fatal("output not strict JSON")
		}
		b := bytes.Clone(src)
		if o.StandardizeInPlace(b) != nil || !bytes.Equal(b, out) {
			t.Fatal("StandardizeInPlace differs")
		}
		var x, y any
		if o.Unmarshal(src, &x) == nil && json.Unmarshal(out, &y) == nil && !reflect.DeepEqual(x, y) {
			t.Fatal("Unmarshal differs from encoding/json on the output")
		}
	})
}

// jsoncLineCol counts lines independently of jsonscan.LineCol.
func jsoncLineCol(src []byte, off int64) (int, int) {
	s := string(src[:min(off, int64(len(src)))])
	s = strings.ReplaceAll(s, "\r\n", "\n")
	s = strings.ReplaceAll(s, "\r", "\n")
	lines := strings.Split(s, "\n")
	col := len(lines[len(lines)-1]) + 1
	if off > 0 && off <= int64(len(src)) && src[off-1] == '\r' && off < int64(len(src)) && src[off] == '\n' {
		// Offset at the LF of a CRLF: still on the CR's line.
		return len(lines) - 1, len(lines[len(lines)-2]) + 2
	}
	return len(lines), col
}

func FuzzDecoder(f *testing.F) {
	for _, s := range []string{"1 2 3", `{"a":1} // x` + "\n[2,]", "/* */", `"x" /`, "\xef\xbb\xbf[1] [2]"} {
		f.Add([]byte(s))
	}
	f.Fuzz(func(t *testing.T, src []byte) {
		run := func(r io.Reader) string {
			d := NewDecoder(r, &Options{MaxSize: 1 << 12, MaxDepth: 50})
			var log strings.Builder
			for i := 0; i < 1000 && d.More(); i++ {
				var v any
				err := d.Decode(&v)
				fmt.Fprintf(&log, "%v|%v|%d\n", v, err, d.InputOffset())
				if err != nil {
					var de *DecodeError
					if !errors.As(err, &de) {
						break
					}
				}
			}
			return log.String()
		}
		a := run(bytes.NewReader(src))
		b := run(iotest.OneByteReader(bytes.NewReader(src)))
		if a != b {
			t.Fatalf("whole vs one byte:\n%s\n%s", a, b)
		}
	})
}

func TestFuzzSeedsLimits(t *testing.T) {
	// MaxDepth above encoding/json's own limit is lowered to it.
	if (&Options{MaxDepth: math.MaxInt}).config().MaxDepth != 10000 {
		t.Error("MaxDepth not capped")
	}
}
