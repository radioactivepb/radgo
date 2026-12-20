package toml

import (
	"bytes"
	"errors"
	"fmt"
	"math"
	"reflect"
	"strings"
	"testing"
	"time"

	"git.radon.win/radon/radgo/radlib/internal/testutil"
)

type server struct {
	Host    string        `toml:"host"`
	Port    uint16        `toml:"port"`
	Timeout time.Duration `toml:"timeout"`
	Tags    []string      `toml:"tags,omitempty"`
}

type embedded struct {
	Owner string `toml:"owner"`
}

type config struct {
	embedded
	Title    string             `toml:"title"`
	Ratio    float32            `toml:"ratio"`
	Enabled  *bool              `toml:"enabled"`
	Started  time.Time          `toml:"started"`
	Birthday LocalDate          `toml:"birthday"`
	Alarm    LocalTime          `toml:"alarm"`
	Server   server             `toml:"server"`
	Backends []server           `toml:"backend"`
	Limits   map[string]int     `toml:"limits"`
	Inline   server             `toml:"inline,inline"`
	Extra    map[string]any     `toml:"extra,omitempty"`
	Skip     string             `toml:"-"`
	Nested   map[string]*server `toml:"nested,omitempty"`
	Level    level              `toml:"level"`
}

type level int

func (l level) MarshalText() ([]byte, error) {
	return []byte([]string{"low", "high"}[l]), nil
}

func (l *level) UnmarshalText(b []byte) error {
	switch string(b) {
	case "low":
		*l = 0
	case "high":
		*l = 1
	default:
		return errors.New("bad level")
	}
	return nil
}

const doc = `
owner = "radon"
title = "Example"
ratio = 0.5
enabled = true
started = 2026-12-07T10:00:00-05:00
birthday = 1990-05-01
alarm = 06:30
level = "high"

[server]
host = "localhost"
port = 8080
timeout = "1m30s"

[[backend]]
host = "a"
port = 1

[[backend]]
host = "b"
port = 2
tags = ["x", "y"]

[limits]
cpu = 4
mem = 1024

[inline]
host = "i"
port = 3
`

func TestUnmarshalStruct(t *testing.T) {
	var c config
	if err := Unmarshal([]byte(doc), &c); err != nil {
		t.Fatal(err)
	}
	if c.Owner != "radon" || c.Title != "Example" || c.Ratio != 0.5 || c.Enabled == nil || !*c.Enabled {
		t.Errorf("scalars: %+v", c)
	}
	if want := time.Date(2026, 12, 7, 15, 0, 0, 0, time.UTC); !c.Started.Equal(want) {
		t.Errorf("started = %v", c.Started)
	}
	if c.Birthday != (LocalDate{1990, 5, 1}) || c.Alarm != (LocalTime{Hour: 6, Minute: 30}) {
		t.Errorf("local: %v %v", c.Birthday, c.Alarm)
	}
	if !reflect.DeepEqual(c.Server, server{Host: "localhost", Port: 8080, Timeout: 90 * time.Second}) {
		t.Errorf("server = %+v", c.Server)
	}
	if len(c.Backends) != 2 || c.Backends[1].Host != "b" || !reflect.DeepEqual(c.Backends[1].Tags, []string{"x", "y"}) {
		t.Errorf("backends = %+v", c.Backends)
	}
	if !reflect.DeepEqual(c.Limits, map[string]int{"cpu": 4, "mem": 1024}) {
		t.Errorf("limits = %v", c.Limits)
	}
	if c.Level != 1 {
		t.Errorf("level = %v", c.Level)
	}

	// Encode and decode again.
	out, err := Marshal(&c)
	if err != nil {
		t.Fatal(err)
	}
	var c2 config
	if err := Unmarshal(out, &c2); err != nil {
		t.Fatalf("%v\n%s", err, out)
	}
	c.Started, c2.Started = c.Started.UTC(), c2.Started.UTC()
	if !reflect.DeepEqual(c, c2) {
		t.Errorf("round trip:\n%+v\n%+v\n%s", c, c2, out)
	}
	if !bytes.Contains(out, []byte(`inline = { host = "i", port = 3, timeout = 0 }`)) {
		t.Errorf("inline table not inline:\n%s", out)
	}
}

func TestDecodeErrors(t *testing.T) {
	var c config
	for _, tc := range []struct{ src, key string }{
		{"title = 1", "title"},
		{"[server]\nport = 70000", "server.port"},
		{"[server]\nport = -1", "server.port"},
		{"[server]\ntimeout = \"xyz\"", "server.timeout"},
		{"level = \"mid\"", "level"},
		{"backend = 3", "backend"},
		{"[limits]\ncpu = 1.5", "limits.cpu"},
	} {
		err := Unmarshal([]byte(tc.src), &c)
		var de *DecodeError
		if !errors.As(err, &de) || de.Key != tc.key {
			t.Errorf("%q: err = %v, want DecodeError at %s", tc.src, err, tc.key)
		}
	}
	err := NewDecoder(strings.NewReader("nope = 1")).DisallowUnknownFields().Decode(&c)
	var de *DecodeError
	if !errors.As(err, &de) || de.Key != "nope" {
		t.Errorf("unknown field: %v", err)
	}
	var pe *ParseError
	err = Unmarshal([]byte("a = 1\nb = \n"), &c)
	if !errors.As(err, &pe) || pe.Line != 2 || pe.Column != 5 {
		t.Errorf("parse error position: %v", err)
	}
}

func TestVersion(t *testing.T) {
	src := "t = { a = 1,\n b = 2, }\ns = \"\\e\\x41\"\nh = 10:30\n"
	var m map[string]any
	if err := Unmarshal([]byte(src), &m); err != nil {
		t.Fatal(err)
	}
	if m["s"] != "\x1bA" || m["h"] != (LocalTime{Hour: 10, Minute: 30}) {
		t.Errorf("1.1 values: %#v", m)
	}
	if err := NewDecoder(strings.NewReader(src)).SetVersion(V1_0).Decode(&m); err == nil {
		t.Error("TOML 1.0 accepted 1.1 syntax")
	}
}

func TestIntoInterfaceAndFloats(t *testing.T) {
	var v struct {
		Any any
		F   float64
		Big float64
	}
	if err := Unmarshal([]byte("Any = [1, \"a\", {b = 2}]\nF = 3\nbig = 9007199254740993"), &v); err == nil {
		t.Error("inexact int to float accepted")
	}
	if err := Unmarshal([]byte("Any = [1, \"a\", {b = 2}]\nF = 3"), &v); err != nil {
		t.Fatal(err)
	}
	if !reflect.DeepEqual(v.Any, []any{int64(1), "a", map[string]any{"b": int64(2)}}) || v.F != 3 {
		t.Errorf("%#v", v)
	}
}

func TestMarshalMap(t *testing.T) {
	m := map[string]any{
		"b":     1,
		"a b":   "x\ny\x01",
		"f":     2.0,
		"nan":   math.NaN(),
		"empty": map[string]any{},
		"t": map[string]any{
			"sub": map[string]any{"z": true},
		},
		"aot":  []map[string]any{{"k": 1}, {"k": 2, "deep": map[string]any{"x": 1}}},
		"arr":  []any{1, "two", []int{3}},
		"nilv": nil,
		"when": LocalDateTime{LocalDate{2026, 1, 2}, LocalTime{3, 4, 5, 600000000}},
	}
	out, err := Marshal(m)
	if err != nil {
		t.Fatal(err)
	}
	want := `"a b" = "x\ny\u0001"
arr = [1, "two", [3]]
b = 1
f = 2.0
nan = nan
when = 2026-01-02T03:04:05.6

[empty]

[t.sub]
z = true

[[aot]]
k = 1

[[aot]]
k = 2

[aot.deep]
x = 1
`
	if string(out) != want {
		t.Errorf("got:\n%s\nwant:\n%s", out, want)
	}
	if _, err := Marshal([]any{nil}); err == nil {
		t.Error("top-level array accepted")
	}
	if _, err := Marshal(map[string]any{"a": []any{nil}}); err == nil {
		t.Error("nil in array accepted")
	}
}

func TestLocalTypesText(t *testing.T) {
	var d LocalDateTime
	if err := d.UnmarshalText([]byte("2024-02-29T23:59:60.123456789123")); err != nil {
		t.Fatal(err)
	}
	if d.String() != "2024-02-29T23:59:60.123456789" {
		t.Errorf("got %s", d)
	}
	var lt LocalTime
	if err := lt.UnmarshalText([]byte("2024-02-29")); err == nil {
		t.Error("date accepted as time")
	}
}

func TestDeepNesting(t *testing.T) {
	src := "a = " + strings.Repeat("[", 100000) + strings.Repeat("]", 100000)
	if _, err := Parse([]byte(src)); err == nil {
		t.Error("deep nesting accepted")
	}
	src = "a = " + strings.Repeat("{b=", 100000) + "1" + strings.Repeat("}", 100000)
	if _, err := Parse([]byte(src)); err == nil {
		t.Error("deep nesting accepted")
	}
	for _, src := range []string{
		"a" + strings.Repeat(".a", 100000) + " = 1",
		"[a" + strings.Repeat(".a", 100000) + "]",
		"x = {" + "a" + strings.Repeat(".a", 600) + " = {" + "a" + strings.Repeat(".a", 600) + " = 1}}",
	} {
		if _, err := Parse([]byte(src)); err == nil {
			t.Error("deep dotted key accepted")
		}
	}
	// Many long dotted keys stay linear: 1000 lines of 900 components.
	var b strings.Builder
	for i := 0; i < 1000; i++ {
		fmt.Fprintf(&b, "%s.k%d = 1\n", strings.Repeat("a.", 900)+"a", i)
	}
	start := time.Now()
	if _, err := Parse([]byte(b.String())); err != nil {
		t.Fatal(err)
	}
	if d := time.Since(start); d > testutil.Scale(5*time.Second) {
		t.Errorf("long dotted keys took %v", d)
	}
}

// TestFloatOutOfRange checks #117: a finite float literal past float64's
// range is a ParseError, not ±Inf; underflow rounds to zero.
func TestFloatOutOfRange(t *testing.T) {
	for _, src := range []string{
		"f = 1e400",
		"f = -1e400",
		"f = +1e400",
		"f = 1.7976931348623159e308",
		"f = 1_000e306",
		"a = [1.0, 2e999]",
		"t = { f = 1e400 }",
	} {
		var m map[string]any
		err := Unmarshal([]byte(src), &m)
		var pe *ParseError
		if !errors.As(err, &pe) {
			t.Errorf("%q: err = %v, want ParseError", src, err)
			continue
		}
		if !strings.Contains(pe.Error(), "float out of range") {
			t.Errorf("%q: err = %v", src, err)
		}
	}
	var pe *ParseError
	err := Unmarshal([]byte("ok = 1\nf = -1e400\n"), new(map[string]any))
	if !errors.As(err, &pe) || pe.Line != 2 || pe.Column != 5 {
		t.Errorf("position: %v", err)
	}
	for src, want := range map[string]float64{
		"f = 1.7976931348623157e308":  math.MaxFloat64,
		"f = -1.7976931348623157e308": -math.MaxFloat64,
		"f = 1e-400":                  0,
		"f = 5e-324":                  math.SmallestNonzeroFloat64,
	} {
		var m map[string]any
		if err := Unmarshal([]byte(src), &m); err != nil {
			t.Errorf("%q: %v", src, err)
			continue
		}
		if m["f"] != want {
			t.Errorf("%q = %v, want %v", src, m["f"], want)
		}
	}
	for _, src := range []string{"f = inf", "f = -inf", "f = +inf"} {
		var m map[string]any
		if err := Unmarshal([]byte(src), &m); err != nil {
			t.Errorf("%q: %v", src, err)
		} else if f, _ := m["f"].(float64); !math.IsInf(f, 0) {
			t.Errorf("%q = %v", src, m["f"])
		}
	}
}
