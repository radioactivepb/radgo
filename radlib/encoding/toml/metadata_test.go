package toml

import (
	"errors"
	"fmt"
	"reflect"
	"strings"
	"testing"
)

// keyList formats keys as "path@line:col" for comparison.
func keyList(ks []Key) []string {
	var out []string
	for _, k := range ks {
		out = append(out, fmt.Sprintf("%s@%d:%d", k, k.Line, k.Column))
	}
	return out
}

func TestDecodeMetadataUndecoded(t *testing.T) {
	tests := []struct {
		name      string
		doc       string
		undecoded []string
	}{
		{"none", "title = 'x'\n[colors]\nforeground = '#fff'", nil},
		{"top level", "title = 'x'\nbogus = 1\nzz = 2", []string{"bogus@2:1", "zz@3:1"}},
		{"nested table", "[colors]\nforeground = '#fff'\nbackgrond = '#000'", []string{"colors.backgrond@3:1"}},
		{"unknown table", "[nope]\na = 1\n[nope.deeper]\nb = 2", []string{"nope@1:1", "nope.a@2:1", "nope.deeper@3:1", "nope.deeper.b@4:1"}},
		{"deep known", "[embedded.deep]\nx = 1\ny = 2", []string{"embedded.deep.y@3:1"}},
		{"array of tables", "[[server]]\nhost = 'a'\n[[server]]\nhost = 'b'\nprot = 2\n[[server]]\nprot = 3",
			[]string{"server.prot@5:1", "server.prot@7:1"}},
		{"unknown array of tables", "[[srv]]\nhost = 'a'\n[[srv]]", []string{"srv@1:1", "srv.host@2:1", "srv@3:1"}},
		{"inline table", "inline = {host = 'a', bogus = 1, port = 2}", []string{"inline.bogus@1:23"}},
		{"inline in array", "points = [{host = 'a'}, {hots = 'b'}]", []string{"points.hots@1:26"}},
		{"dotted keys", "colors.foreground = 'x'\ncolors.bogus.deep = 1\na.b.c = 2",
			[]string{"colors.bogus@2:8", "colors.bogus.deep@2:14", "a@3:1", "a.b@3:3", "a.b.c@3:5"}},
		{"dotted under header", "[colors]\npalette.0 = '#000'\nfg.x = 1", []string{"colors.fg@3:1", "colors.fg.x@3:4"}},
		{"map keys decoded", "[limits]\ncpu = 1\nmem = 2\n[colors.palette]\n1 = '#111'", nil},
		{"map of structs", "[named.alpha]\nhost = 'a'\nbogus = 1\n[named.beta]\nport = 2", []string{"named.alpha.bogus@3:1"}},
		{"text unmarshaler", "level = 'high'", nil},
		{"interface", "[extra]\na = 1\nb = {c = [1, {d = 2}]}\n[extra.e]\nf = 1", nil},
		{"map any", "[raw]\na.b = 1\nc = [{d = 1}]", nil},
		{"quoted key", "\"we ird\" = 1", []string{`"we ird"@1:1`}},
		{"crlf", "title = 'x'\r\nbogus = 1\r\n", []string{"bogus@2:1"}},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			var c metaConfig
			md, err := NewDecoder(strings.NewReader(tt.doc)).DecodeMetadata(&c)
			if err != nil {
				t.Fatal(err)
			}
			if got := keyList(md.Undecoded()); !reflect.DeepEqual(got, tt.undecoded) {
				t.Errorf("Undecoded = %q, want %q", got, tt.undecoded)
			}
		})
	}
}

func TestDecodeMetadataKeysAndDefined(t *testing.T) {
	doc := `title = "x"
[colors]
foreground = "#fff"
palette.1 = "#111"
[[server]]
host = "a"
[[server]]
port = 1
[inline.more]
x = {y.z = 1}
`
	var c metaConfig
	md, err := NewDecoder(strings.NewReader(doc)).DecodeMetadata(&c)
	if err != nil {
		t.Fatal(err)
	}
	want := []string{
		"title@1:1", "colors@2:1", "colors.foreground@3:1", "colors.palette@4:1", "colors.palette.1@4:9",
		"server@5:1", "server.host@6:1", "server@7:1", "server.port@8:1",
		"inline.more@9:1", "inline.more.x@10:1", "inline.more.x.y@10:6", "inline.more.x.y.z@10:8",
	}
	if got := keyList(md.Keys()); !reflect.DeepEqual(got, want) {
		t.Errorf("Keys =\n%q\nwant\n%q", got, want)
	}
	if got := keyList(md.Undecoded()); !reflect.DeepEqual(got, []string{"inline.more@9:1", "inline.more.x@10:1", "inline.more.x.y@10:6", "inline.more.x.y.z@10:8"}) {
		t.Errorf("Undecoded = %q", got)
	}
	for _, tt := range []struct {
		path []string
		want bool
	}{
		{nil, true},
		{[]string{"title"}, true},
		{[]string{"colors"}, true},
		{[]string{"colors", "foreground"}, true},
		{[]string{"colors", "background"}, false},
		{[]string{"colors", "palette", "1"}, true},
		{[]string{"server", "port"}, true},
		{[]string{"server", "0"}, false},
		{[]string{"inline"}, true}, // named only by [inline.more]
		{[]string{"inline", "more", "x", "y", "z"}, true},
		{[]string{"nothing"}, false},
	} {
		if got := md.IsDefined(tt.path...); got != tt.want {
			t.Errorf("IsDefined(%q) = %v, want %v", tt.path, got, tt.want)
		}
	}

	empty, err := NewDecoder(strings.NewReader("# nothing\n")).DecodeMetadata(&c)
	if err != nil {
		t.Fatal(err)
	}
	if empty.IsDefined() || len(empty.Keys()) != 0 || len(empty.Undecoded()) != 0 {
		t.Error("empty document has keys")
	}
}

func TestDecodeMetadataRootAny(t *testing.T) {
	for _, v := range []any{new(any), new(map[string]any)} {
		md, err := NewDecoder(strings.NewReader("a.b = 1\n[[c]]\nd = {e = 1}")).DecodeMetadata(v)
		if err != nil {
			t.Fatal(err)
		}
		if u := md.Undecoded(); len(u) != 0 {
			t.Errorf("%T: Undecoded = %q", v, keyList(u))
		}
	}
}

func TestDecodeMetadataStrictAndErrors(t *testing.T) {
	var c metaConfig
	_, err := NewDecoder(strings.NewReader("title = 'x'\n\n  bogus = 1")).DisallowUnknownFields().DecodeMetadata(&c)
	var de *DecodeError
	if !errors.As(err, &de) || de.Key != "bogus" || de.Line != 3 || de.Column != 11 {
		t.Fatalf("err = %#v", err)
	}
	if md, err := NewDecoder(strings.NewReader("title = 1")).DecodeMetadata(&c); err == nil || md != nil {
		t.Fatalf("md, err = %v, %v", md, err)
	}
	if _, err := NewDecoder(strings.NewReader("a = ")).DecodeMetadata(&c); !errors.As(err, new(*ParseError)) {
		t.Fatalf("err = %v", err)
	}
}

func TestZeroKey(t *testing.T) {
	if (Key{}).Path() != nil || (Key{}).String() != "" {
		t.Error("zero Key has a path")
	}
}

func TestMetadataZero(t *testing.T) {
	var zero Metadata
	var nilMD *Metadata
	for _, m := range []*Metadata{&zero, nilMD} {
		if m.IsDefined() || m.IsDefined("a") || m.IsDefined("a", "b") {
			t.Errorf("%v: IsDefined true", m)
		}
		if len(m.Keys()) != 0 || len(m.Undecoded()) != 0 {
			t.Errorf("%v: has keys", m)
		}
	}
}

func TestDecodeMetadataMaxBytes(t *testing.T) {
	var v map[string]any
	_, err := NewDecoder(strings.NewReader("a = 1\nb = 2\n")).SetMaxBytes(4).DecodeMetadata(&v)
	if !errors.Is(err, ErrTooLarge) {
		t.Fatalf("err = %v, want ErrTooLarge", err)
	}
	md, err := NewDecoder(strings.NewReader("a = 1\n")).SetMaxBytes(6).DecodeMetadata(&v)
	if err != nil || !md.IsDefined("a") {
		t.Fatalf("at the limit: %v, %v", md, err)
	}
}
