package yaml

import (
	"bytes"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"math"
	"os"
	"path/filepath"
	"reflect"
	"runtime"
	"strings"
	"testing"
	"time"

	"git.radon.win/radon/radgo/radlib/internal/testutil"
)

// TestSuiteJSON decodes every valid yaml-test-suite case that has an
// in.json and compares the values.
func TestSuiteJSON(t *testing.T) {
	n := 0
	for _, c := range suiteCases(t) {
		if c.fail {
			continue
		}
		wantJSON, err := os.ReadFile(filepath.Join(c.dir, "in.json"))
		if err != nil || bytes.Contains(c.input, []byte("!!binary")) {
			continue // the suite keeps !!binary as base64 text; we decode it
		}
		var want []any
		dec := json.NewDecoder(bytes.NewReader(wantJSON))
		for {
			var v any
			if err := dec.Decode(&v); err == io.EOF {
				break
			} else if err != nil {
				t.Fatalf("%s: in.json: %v", c.name, err)
			}
			want = append(want, v)
		}
		d := NewDecoder(bytes.NewReader(c.input))
		var got []any
		for {
			var v any
			err := d.Decode(&v)
			if err == io.EOF {
				break
			}
			if err != nil {
				t.Errorf("%s: %v\n%s", c.name, err, c.input)
				got = nil
				break
			}
			got = append(got, v)
		}
		if got == nil {
			continue
		}
		gj, err := json.Marshal(got)
		if err != nil {
			continue // non-string keys: JSON cannot express them
		}
		var back []any
		json.Unmarshal(gj, &back)
		if len(got) == 0 {
			back = nil
		}
		if len(want) == 0 {
			want = nil
		}
		if !reflect.DeepEqual(back, want) {
			t.Errorf("%s: values differ\ninput:\n%s\ngot:  %s\nwant: %s", c.name, c.input, gj, bytes.TrimSpace(wantJSON))
			continue
		}
		n++
	}
	t.Logf("%d cases match their in.json", n)
}

func sameNode(a, b *Node, path string) error {
	if a.Kind != b.Kind {
		return fmt.Errorf("%s: kind %v vs %v", path, a.Kind, b.Kind)
	}
	if a.Kind == AliasNode {
		if a.Value != b.Value {
			return fmt.Errorf("%s: alias %q vs %q", path, a.Value, b.Value)
		}
		return nil
	}
	if a.Anchor != b.Anchor || a.Flow != b.Flow && len(a.Content) > 0 {
		return fmt.Errorf("%s: anchor/flow differ: %q %v vs %q %v", path, a.Anchor, a.Flow, b.Anchor, b.Flow)
	}
	if a.Kind != DocumentNode && a.ShortTag() != b.ShortTag() {
		return fmt.Errorf("%s: tag %q vs %q", path, a.ShortTag(), b.ShortTag())
	}
	if a.Kind == ScalarNode && a.Value != b.Value && a.ShortTag() != nullTag {
		return fmt.Errorf("%s: value %q vs %q", path, a.Value, b.Value)
	}
	if len(a.Content) != len(b.Content) {
		return fmt.Errorf("%s: %d children vs %d", path, len(a.Content), len(b.Content))
	}
	for i := range a.Content {
		if err := sameNode(a.Content[i], b.Content[i], fmt.Sprintf("%s/%d", path, i)); err != nil {
			return err
		}
	}
	return nil
}

// TestSuiteRoundTrip writes each parsed document with the emitter and
// parses it again.
func TestSuiteRoundTrip(t *testing.T) {
	n := 0
	for _, c := range suiteCases(t) {
		if c.fail {
			continue
		}
		docs, err := Parse(c.input)
		if err != nil {
			t.Errorf("%s: %v", c.name, err)
			continue
		}
		var out bytes.Buffer
		enc := NewEncoder(&out)
		ok := true
		for _, d := range docs {
			if err := enc.Encode(d); err != nil {
				t.Errorf("%s: encode: %v", c.name, err)
				ok = false
			}
		}
		if !ok {
			continue
		}
		docs2, err := Parse(out.Bytes())
		if err != nil {
			t.Errorf("%s: re-parse: %v\ninput:\n%s\nwritten:\n%s", c.name, err, c.input, out.Bytes())
			continue
		}
		if len(docs) != len(docs2) {
			t.Errorf("%s: %d documents became %d\nwritten:\n%s", c.name, len(docs), len(docs2), out.Bytes())
			continue
		}
		for i := range docs {
			if err := sameNode(docs[i], docs2[i], "doc"); err != nil {
				t.Errorf("%s: round trip: %v\ninput:\n%s\nwritten:\n%s", c.name, err, c.input, out.Bytes())
				break
			}
		}
		n++
	}
	t.Logf("%d cases round trip", n)
}

type srv struct {
	Host    string        `yaml:"host"`
	Port    uint16        `yaml:"port"`
	Timeout time.Duration `yaml:"timeout"`
	Tags    []string      `yaml:"tags,omitempty,flow"`
}

type base struct {
	Owner string `yaml:"owner"`
}

type config struct {
	base     `yaml:",inline"`
	Title    string         `yaml:"title"`
	Ratio    float64        `yaml:"ratio"`
	On       *bool          `yaml:"on"`
	Started  time.Time      `yaml:"started"`
	Blob     []byte         `yaml:"blob"`
	Server   srv            `yaml:"server"`
	Backends []srv          `yaml:"backends"`
	Limits   map[string]int `yaml:"limits"`
	Extra    map[string]any `yaml:",inline"`
	Skip     string         `yaml:"-"`
	Lower    string
}

const doc = `
owner: radon
title: "Example: 1"
ratio: 0.5
on: true
started: 2026-12-07T10:00:00-05:00
blob: !!binary aGVsbG8=
server: &s
  host: localhost
  port: 8080
  timeout: 1m30s
backends:
  - *s
  - {host: b, port: 2, tags: [x, y]}
  - <<: *s
    port: 9
limits: {cpu: 4, mem: 1024}
lower: yes
future: [1, 2]
`

func TestUnmarshalStruct(t *testing.T) {
	var c config
	if err := Unmarshal([]byte(doc), &c); err != nil {
		t.Fatal(err)
	}
	if c.Owner != "radon" || c.Title != "Example: 1" || c.Ratio != 0.5 || c.On == nil || !*c.On {
		t.Errorf("scalars: %+v", c)
	}
	if want := time.Date(2026, 12, 7, 15, 0, 0, 0, time.UTC); !c.Started.Equal(want) {
		t.Errorf("started = %v", c.Started)
	}
	if string(c.Blob) != "hello" {
		t.Errorf("blob = %q", c.Blob)
	}
	if c.Lower != "yes" { // YAML 1.2: yes is a string
		t.Errorf("lower = %q", c.Lower)
	}
	if len(c.Backends) != 3 || c.Backends[0].Host != "localhost" || c.Backends[1].Tags[1] != "y" ||
		c.Backends[2].Host != "localhost" || c.Backends[2].Port != 9 || c.Backends[2].Timeout != 90*time.Second {
		t.Errorf("backends = %+v", c.Backends)
	}
	if !reflect.DeepEqual(c.Extra["future"], []any{int64(1), int64(2)}) {
		t.Errorf("extra = %v", c.Extra)
	}

	out, err := Marshal(&c)
	if err != nil {
		t.Fatal(err)
	}
	var c2 config
	if err := Unmarshal(out, &c2); err != nil {
		t.Fatalf("%v\n%s", err, out)
	}
	if !reflect.DeepEqual(c.Backends, c2.Backends) || c.Title != c2.Title || !c.Started.Equal(c2.Started) ||
		!reflect.DeepEqual(c.Extra, c2.Extra) || !bytes.Equal(c.Blob, c2.Blob) {
		t.Errorf("round trip:\n%+v\n%+v\n%s", c, c2, out)
	}
}

func TestCoreSchema(t *testing.T) {
	var m map[string]any
	src := `
a: 0o17
b: 0x1F
c: 017
d: 1e3
e: .inf
f: -.INF
g: ~
h: Null
i: 1_000
j: 12:30:45
k: 2001-12-14
l: 'true'
m: no
n: 0b11
o: +12
p: 1.
q: 9223372036854775808
`
	if err := Unmarshal([]byte(src), &m); err != nil {
		t.Fatal(err)
	}
	want := map[string]any{
		"a": int64(15), "b": int64(31), "c": int64(17), "d": 1000.0, "e": math.Inf(1), "f": math.Inf(-1),
		"g": nil, "h": nil, "i": "1_000", "j": "12:30:45", "k": "2001-12-14", "l": "true", "m": "no",
		"n": "0b11", "o": int64(12), "p": 1.0, "q": uint64(9223372036854775808),
	}
	if !reflect.DeepEqual(m, want) {
		t.Errorf("got  %#v\nwant %#v", m, want)
	}
}

func TestMarshalQuoting(t *testing.T) {
	m := map[string]any{
		"plain":   "hello world",
		"num":     "123",
		"bool":    "true",
		"yes":     "yes",
		"null":    "null",
		"empty":   "",
		"colon":   "a: b",
		"hash":    "a #b",
		"lead":    " x",
		"star":    "*x",
		"dash":    "- x",
		"multi":   "one\ntwo\n",
		"multi2":  "one\ntwo",
		"keep":    "one\n\n",
		"tab":     "a\tb",
		"ctrl":    "a\x01b",
		"unicode": "héllo ✓",
		"date":    "2001-12-14",
		"quote":   "it's",
	}
	out, err := Marshal(m)
	if err != nil {
		t.Fatal(err)
	}
	var back map[string]any
	if err := Unmarshal(out, &back); err != nil {
		t.Fatalf("%v\n%s", err, out)
	}
	if !reflect.DeepEqual(m, back) {
		t.Errorf("round trip differs:\n%s\n%v", out, back)
	}
	for _, want := range []string{"plain: hello world\n", "num: \"123\"\n"[:5] + "'123'\n", "multi: |\n  one\n  two\n", "multi2: |-\n  one\n  two\n", "keep: |+\n  one\n\n"} {
		if !strings.Contains(string(out), want) {
			t.Errorf("missing %q in\n%s", want, out)
		}
	}
}

func TestMarshalNodeKeepsStructure(t *testing.T) {
	src := "base: &b\n  x: 1\nuse:\n  <<: *b\n  y: [1, 2]\nlist:\n- a\n- - b\n  - c\n- k: v\n  w: z\n"
	docs, err := Parse([]byte(src))
	if err != nil {
		t.Fatal(err)
	}
	out, err := Marshal(docs[0])
	if err != nil {
		t.Fatal(err)
	}
	want := "base: &b\n  x: 1\nuse:\n  <<: *b\n  y: [1, 2]\nlist:\n  - a\n  - - b\n    - c\n  - k: v\n    w: z\n"
	if string(out) != want {
		t.Errorf("got:\n%s\nwant:\n%s", out, want)
	}
}

func TestErrors(t *testing.T) {
	var c config
	for _, tc := range []struct{ src, key string }{
		{"title: [1]", "title"},
		{"server:\n  port: 70000", "server.port"},
		{"server:\n  timeout: xyz", "server.timeout"},
		{"backends: 3", "backends"},
		{"limits:\n  cpu: 1.5", "limits.cpu"},
		{"limits: {a: 1, a: 2}", "limits"},
	} {
		err := Unmarshal([]byte(tc.src), &c)
		var de *DecodeError
		if !errors.As(err, &de) || tc.key != "" && de.Key != tc.key {
			t.Errorf("%q: err = %v, want DecodeError at %s", tc.src, err, tc.key)
		}
	}
	var se *SyntaxError
	if err := Unmarshal([]byte("a: [1\nb: 2\n"), &c); !errors.As(err, &se) || se.Mark.Line != 2 {
		t.Errorf("syntax error: %v", err)
	}
	var sv srv
	err := NewDecoder(strings.NewReader("nope: 1")).DisallowUnknownFields().Decode(&sv)
	var de *DecodeError
	if !errors.As(err, &de) || de.Key != "nope" {
		t.Errorf("unknown field: %v", err)
	}
	if err := Unmarshal([]byte("a: *missing"), &c); err == nil {
		t.Error("unknown alias accepted")
	}
}

func TestAliasBomb(t *testing.T) {
	var b strings.Builder
	b.WriteString("a0: &a0 [x,x,x,x,x,x,x,x,x]\n")
	for i := 1; i < 10; i++ {
		fmt.Fprintf(&b, "a%d: &a%d [*a%d,*a%d,*a%d,*a%d,*a%d,*a%d,*a%d,*a%d,*a%d]\n", i, i, i-1, i-1, i-1, i-1, i-1, i-1, i-1, i-1, i-1)
	}
	checkBombRejected(t, b.String())
}

// TestAliasBombMerge nests merge keys: each level merges the previous one
// nine times.
func TestAliasBombMerge(t *testing.T) {
	var b strings.Builder
	b.WriteString("m0: &m0 {a: 1}\n")
	for i := 1; i < 10; i++ {
		fmt.Fprintf(&b, "m%d: &m%d {<<: [*m%d,*m%d,*m%d,*m%d,*m%d,*m%d,*m%d,*m%d,*m%d], k%d: 1}\n", i, i, i-1, i-1, i-1, i-1, i-1, i-1, i-1, i-1, i-1, i)
	}
	checkBombRejected(t, b.String())
	var v any
	if err := Unmarshal([]byte(b.String()), &v); err == nil {
		t.Error("merge bomb accepted into any")
	}
}

// checkBombRejected asserts the error and that the work done stays within
// the alias budget (a bound on work, with a loose wall-clock guard).
func checkBombRejected(t *testing.T, src string) {
	t.Helper()
	docs, err := Parse([]byte(src))
	if err != nil || len(docs) != 1 {
		t.Fatal(err, len(docs))
	}
	n := docs[0]
	d := &decoder{}
	var v any
	start := time.Now()
	err = d.decodeRoot(n, reflect.ValueOf(&v).Elem())
	took := time.Since(start)
	if err == nil || !strings.Contains(err.Error(), "expands too much") {
		t.Fatalf("alias bomb: err = %v", err)
	}
	if d.spent > aliasFloor+aliasRatio*1000 {
		t.Errorf("alias visits = %d, want at most a small multiple of the floor", d.spent)
	}
	// The visit count above is the real bound; this only catches a hang.
	if took > testutil.Scale(5*time.Second) {
		t.Errorf("took %v", took)
	}
	t.Logf("rejected after %d alias visits in %v", d.spent, took)
}

func TestAliasBudgetLargeMerge(t *testing.T) {
	var b strings.Builder
	b.WriteString("base: &base {a: 1, b: two, c: [x, y]}\nitems:\n")
	const n = 50000
	for i := 0; i < n; i++ {
		fmt.Fprintf(&b, "  - {<<: *base, id: %d}\n", i)
	}
	var v struct {
		Items []map[string]any
	}
	if err := Unmarshal([]byte(b.String()), &v); err != nil {
		t.Fatal(err)
	}
	if len(v.Items) != n || fmt.Sprint(v.Items[n-1]["id"]) != fmt.Sprint(n-1) || v.Items[n-1]["b"] != "two" || fmt.Sprint(v.Items[n-1]["a"]) != "1" {
		t.Errorf("bad result: %d items, last %v", len(v.Items), v.Items[len(v.Items)-1])
	}
}

// mergeDefaultsDoc builds a defaults mapping of the given number of keys
// merged into each of entries services.
func mergeDefaultsDoc(keys, entries int) string {
	var b strings.Builder
	b.WriteString("defaults: &d\n")
	for i := 0; i < keys; i++ {
		fmt.Fprintf(&b, "  k%d: [a, b]\n", i)
	}
	b.WriteString("services:\n")
	for i := 0; i < entries; i++ {
		fmt.Fprintf(&b, "  - {<<: *d, name: s%d}\n", i)
	}
	return b.String()
}

func TestAliasBudgetLargeDefaultsBlock(t *testing.T) {
	for _, c := range [][2]int{{666, 100}, {666, 300}, {2000, 200}} {
		src := mergeDefaultsDoc(c[0], c[1])
		var v struct {
			Services []map[string]any
		}
		if err := Unmarshal([]byte(src), &v); err != nil {
			t.Fatalf("%d keys x %d entries: %v", c[0], c[1], err)
		}
		if len(v.Services) != c[1] || len(v.Services[c[1]-1]) != c[0]+1 {
			t.Errorf("%d x %d: bad result", c[0], c[1])
		}
	}
}

// allocated reports the bytes Unmarshal of src into an any allocates in
// total (an upper bound on its peak heap use) and its error.
func allocated(src string) (uint64, error) {
	var v any
	var m0, m1 runtime.MemStats
	runtime.GC()
	runtime.ReadMemStats(&m0)
	err := Unmarshal([]byte(src), &v)
	runtime.ReadMemStats(&m1)
	return m1.TotalAlloc - m0.TotalAlloc, err
}

// TestAliasBudgetMemory checks that small hostile inputs cannot allocate
// much more than 500 MB, using element shapes that allocate the most per
// visit.
func TestAliasBudgetMemory(t *testing.T) {
	if testing.Short() {
		t.Skip("allocates hundreds of MB")
	}
	for _, el := range []string{"{a: {b: {c: d}}}", "[[x]]", "{a: b, c: d, e: f}"} {
		var b strings.Builder
		b.WriteString("a: &a [")
		for i := 0; i < 100; i++ {
			b.WriteString(el + ",")
		}
		b.WriteString("]\nl:\n")
		for b.Len() < 100_000 {
			b.WriteString("- *a\n")
		}
		n, err := allocated(b.String())
		if err == nil {
			t.Errorf("%s: accepted", el)
		}
		t.Logf("%s: %d MB", el, n>>20)
		if n > 600<<20 {
			t.Errorf("%s: allocated %d MB", el, n>>20)
		}
	}
	// The 2,000-key defaults block is accepted and stays well within bounds.
	n, err := allocated(mergeDefaultsDoc(2000, 200))
	if err != nil || n > 500<<20 {
		t.Errorf("defaults block: %d MB, %v", n>>20, err)
	}
}

func TestNodeDecodeCycle(t *testing.T) {
	a := &Node{Kind: SequenceNode}
	b := &Node{Kind: SequenceNode, Content: []*Node{a}}
	a.Content = []*Node{b}
	var v any
	if err := a.Decode(&v); err == nil {
		t.Error("cyclic node tree accepted")
	}
}

func TestAliasBudgetManyPlainAliases(t *testing.T) {
	var b strings.Builder
	b.WriteString("s: &s [1, 2, 3, 4, 5]\nl:\n")
	for i := 0; i < 50000; i++ {
		b.WriteString("  - *s\n")
	}
	var v struct{ L [][]int }
	if err := Unmarshal([]byte(b.String()), &v); err != nil {
		t.Fatal(err)
	}
	if len(v.L) != 50000 {
		t.Errorf("got %d", len(v.L))
	}
}

func TestNoAliasLargeDocument(t *testing.T) {
	var b strings.Builder
	b.WriteString("[")
	const n = 1_100_000
	for i := 0; i < n; i++ {
		b.WriteString("1,")
	}
	b.WriteString("2]")
	var v []int
	if err := Unmarshal([]byte(b.String()), &v); err != nil {
		t.Fatal(err)
	}
	if len(v) != n+1 {
		t.Errorf("got %d", len(v))
	}
}

func TestDeepNesting(t *testing.T) {
	for _, src := range []string{
		strings.Repeat("[", 100000),
		strings.Repeat("- ", 100000) + "x",
		strings.Repeat("{a: ", 100000),
		strings.Repeat("a:\n"+" ", 0) + strings.Repeat("? ", 100000),
	} {
		var v any
		if err := Unmarshal([]byte(src), &v); err == nil {
			t.Errorf("deep nesting accepted: %.20q", src)
		}
	}
	// Writing a deep Go value fails instead of overflowing the stack.
	var v any = "x"
	for i := 0; i < 5000; i++ {
		v = []any{v}
	}
	if _, err := Marshal(v); err == nil {
		t.Error("deep value encoded")
	}
}

func TestUTF16(t *testing.T) {
	var s struct{ A string }
	for _, enc := range [][]byte{
		{0xff, 0xfe, 'a', 0, ':', 0, ' ', 0, 'x', 0},
		{0xfe, 0xff, 0, 'a', 0, ':', 0, ' ', 0, 'x'},
		{0, 'a', 0, ':', 0, ' ', 0, 'x'},
		{'a', 0, ':', 0, ' ', 0, 'x', 0},
	} {
		s.A = ""
		if err := Unmarshal(enc, &s); err != nil || s.A != "x" {
			t.Errorf("% x: %v %q", enc, err, s.A)
		}
	}
}

func TestRecursiveAlias(t *testing.T) {
	for _, src := range []string{
		"&a [*a]",
		"&a {k: *a}",
		"&a: x\nfoo:\n  *a:\n",
		"&m {<<: *m, a: 1}",
		"a: &x {<<: *y}\nb: &y {<<: *x}",
	} {
		var v any
		err := Unmarshal([]byte(src), &v)
		var de *DecodeError
		var se *SyntaxError
		if err == nil || !errors.As(err, &de) && !errors.As(err, &se) {
			t.Errorf("%q: err = %v, v = %v", src, err, v)
		}
	}
}

// A long key in a flow mapping is written so that it reads back.
func TestLongKeyInFlowMapping(t *testing.T) {
	long := strings.Repeat("l", 1500)
	for _, in := range []string{"{" + long + ", b: 2}", "{? " + long + ": 1}", "{? [" + long + "]: 1}"} {
		docs, err := Parse([]byte(in))
		if err != nil {
			t.Fatal(err)
		}
		var out bytes.Buffer
		if err := NewEncoder(&out).Encode(docs[0]); err != nil {
			t.Fatal(err)
		}
		again, err := Parse(out.Bytes())
		if err != nil {
			t.Fatalf("re-parse: %v", err)
		}
		if err := sameNode(docs[0], again[0], "doc"); err != nil {
			t.Fatal(err)
		}
	}
}
