package ini

import (
	"errors"
	"reflect"
	"strings"
	"testing"
	"time"

	"git.radon.win/radon/radlib-go/v2/internal/testutil"
)

const sample = `; global comment
name = radon
debug

[server]
host = localhost   
port: 8080
timeout = 1m30s
tags = a
tags = b
motd = first line
  second line

  fourth line
# comment ends a value
empty =

[ paths ]
home = /home/x
`

func TestParse(t *testing.T) {
	f, err := Parse([]byte(sample), Options{})
	if err != nil {
		t.Fatal(err)
	}
	if len(f.Sections) != 3 || f.Sections[0].Name != "" || f.Sections[1].Name != "server" || f.Sections[2].Name != " paths " {
		t.Fatalf("sections: %+v", f.Sections)
	}
	g := f.Section("")
	if v, _ := g.Get("name"); v != "radon" {
		t.Errorf("name = %q", v)
	}
	if k := g.Keys[1]; k.Name != "debug" || k.HasValue {
		t.Errorf("bare key: %+v", k)
	}
	s := f.Section("server")
	if v, _ := s.Get("host"); v != "localhost" {
		t.Errorf("host = %q", v)
	}
	if v, _ := s.Get("motd"); v != "first line\nsecond line\n\nfourth line" {
		t.Errorf("motd = %q", v)
	}
	if v, ok := s.Get("empty"); !ok || v != "" {
		t.Errorf("empty = %q %v", v, ok)
	}
	if !reflect.DeepEqual(s.All("tags"), []string{"a", "b"}) {
		t.Errorf("tags = %v", s.All("tags"))
	}
	if s.Keys[0].Line != 6 || s.Line != 5 {
		t.Errorf("lines: %d %d", s.Line, s.Keys[0].Line)
	}
}

func TestOptions(t *testing.T) {
	src := "a = 1 ; note\nb = 'x ; y' # z\nc = \"multi\n line\"\nd = ' pad '\n"
	f, err := Parse([]byte(src), Options{InlineComments: true, Quotes: true})
	if err != nil {
		t.Fatal(err)
	}
	g := f.Section("")
	for k, want := range map[string]string{"a": "1", "b": "x ; y", "c": "multi\n line", "d": " pad "} {
		if v, _ := g.Get(k); v != want {
			t.Errorf("%s = %q, want %q", k, v, want)
		}
	}
	if _, err := Parse([]byte("a = 1\n"), Options{NoGlobal: true}); err == nil {
		t.Error("NoGlobal accepted a global key")
	}
	if _, err := Parse([]byte("[a]\nx\n"), Options{NoBareKeys: true}); err == nil {
		t.Error("NoBareKeys accepted a bare key")
	}
	if _, err := Parse([]byte("[a]\n[a]\n"), Options{Strict: true}); err == nil {
		t.Error("Strict accepted a repeated section")
	}
	if _, err := Parse([]byte("[a]\nx=1\nx=2\n"), Options{Strict: true}); err == nil {
		t.Error("Strict accepted a repeated key")
	}
	f, _ = Parse([]byte("[A]\nKey = 1\n"), Options{CaseInsensitive: true})
	if v, ok := f.Section("a").Get("key"); !ok || v != "1" {
		t.Error("CaseInsensitive")
	}
	f, _ = Parse([]byte("[a]\nx = 1\n  y = 2\n"), Options{NoContinuation: true})
	if len(f.Section("a").Keys) != 2 {
		t.Errorf("NoContinuation: %+v", f.Section("a").Keys)
	}
	var pe *ParseError
	if _, err := Parse([]byte("[a]\n[oops\n"), Options{}); !errors.As(err, &pe) || pe.Line != 2 {
		t.Errorf("error: %v", err)
	}
	if _, err := Parse([]byte("= x\n"), Options{}); err == nil {
		t.Error("empty key accepted")
	}
}

type server struct {
	Host    string        `ini:"host"`
	Port    uint16        `ini:"port"`
	Timeout time.Duration `ini:"timeout"`
	Tags    []string      `ini:"tags"`
	Motd    string
	Empty   *string `ini:"empty"`
	Debug   bool    `ini:"debug"`
}

type conf struct {
	Name   string            `ini:"name"`
	Debug  bool              `ini:"debug"`
	Server server            `ini:"server"`
	Paths  map[string]string `ini:"paths"`
	Skip   string            `ini:"-"`
}

func TestUnmarshal(t *testing.T) {
	var c conf
	src := strings.Replace(sample, "[ paths ]", "[paths]", 1)
	if err := Unmarshal([]byte(src), &c); err != nil {
		t.Fatal(err)
	}
	want := conf{
		Name: "radon", Debug: true,
		Server: server{Host: "localhost", Port: 8080, Timeout: 90 * time.Second, Tags: []string{"a", "b"},
			Motd: "first line\nsecond line\n\nfourth line", Empty: new(string)},
		Paths: map[string]string{"home": "/home/x"},
	}
	if !reflect.DeepEqual(c, want) {
		t.Errorf("got  %+v\nwant %+v", c, want)
	}

	var all map[string]map[string]string
	if err := Unmarshal([]byte(src), &all); err != nil {
		t.Fatal(err)
	}
	if all["paths"]["home"] != "/home/x" || all[""]["name"] != "radon" || all["server"]["port"] != "8080" {
		t.Errorf("map decode: %v", all)
	}

	var de *DecodeError
	if err := Unmarshal([]byte("[server]\nport = x\n"), &c); !errors.As(err, &de) || de.Key != "port" || de.Line != 2 {
		t.Errorf("decode error: %v", err)
	}
	if err := Unmarshal([]byte("[server]\nport = 99999\n"), &c); err == nil {
		t.Error("uint16 overflow accepted")
	}
}

func TestMarshalRoundTrip(t *testing.T) {
	empty := ""
	c := conf{
		Name: "radon", Debug: true,
		Server: server{Host: "localhost", Port: 8080, Timeout: time.Minute, Tags: []string{"a", "b"},
			Motd: "one\ntwo\n\nfour", Empty: &empty},
		Paths: map[string]string{"home": "/home/x", "tmp": "/tmp"},
	}
	out, err := Marshal(&c)
	if err != nil {
		t.Fatal(err)
	}
	want := "name = radon\ndebug = true\n\n[server]\nhost = localhost\nport = 8080\ntimeout = 1m0s\ntags = a\ntags = b\nMotd = one\n  two\n  \n  four\nempty =\ndebug = false\n\n[paths]\nhome = /home/x\ntmp = /tmp\n"
	if string(out) != want {
		t.Errorf("got:\n%s\nwant:\n%s", out, want)
	}
	var back conf
	if err := Unmarshal(out, &back); err != nil {
		t.Fatal(err)
	}
	if !reflect.DeepEqual(c, back) {
		t.Errorf("round trip:\n%+v\n%+v", c, back)
	}
}

func TestMarshalQuoting(t *testing.T) {
	vals := map[string]string{
		"pad": " x ", "semi": "a ; b", "quote": `"q"`, "nl": "a\nb\n", "tab": "a\tb", "empty": "",
		"back": `a\b`, "cr": "a\rb", "lead": "; no", "multi": "x\n; y",
	}
	if _, err := Marshal(map[string]map[string]string{"s": vals}); err == nil {
		t.Error("unrepresentable values written without Quotes")
	}
	o := Options{Quotes: true, InlineComments: true}
	out, err := o.Marshal(map[string]map[string]string{"s": vals})
	if err != nil {
		t.Fatal(err)
	}
	var back map[string]map[string]string
	if err := o.Unmarshal(out, &back); err != nil {
		t.Fatalf("%v\n%s", err, out)
	}
	if !reflect.DeepEqual(back["s"], vals) {
		t.Errorf("round trip differs:\n%s\n%q", out, back["s"])
	}
}

func TestHostile(t *testing.T) {
	src := "k = v\n" + strings.Repeat(" more\n", 1<<18)
	if f, err := Parse([]byte(src), Options{}); err != nil || len(f.Section("").Keys) != 1 {
		t.Errorf("long continuation: %v", err)
	}
	if _, err := Parse([]byte("\xff"), Options{}); err == nil {
		t.Error("invalid UTF-8 accepted")
	}
	if _, err := Parse([]byte("k = \"unterminated\n"+strings.Repeat("x\n", 10000)), Options{Quotes: true}); err != nil {
		t.Error(err)
	}
}

func TestQuotedQuadratic(t *testing.T) {
	src := "k = \"" + strings.Repeat("x\n", 1<<20)
	start := time.Now()
	if _, err := Parse([]byte(src), Options{Quotes: true}); err != nil {
		t.Fatal(err)
	}
	if d, limit := time.Since(start), testutil.Scale(5*time.Second); d > limit {
		t.Errorf("took %v, want at most %v", d, limit)
	}
}
