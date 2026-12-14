package toml

import (
	"errors"
	"fmt"
	"strings"
	"sync"
	"testing"
)

type metaColors struct {
	Foreground string            `toml:"foreground"`
	Palette    map[string]string `toml:"palette"`
}

type metaServer struct {
	Host string `toml:"host"`
	Port int    `toml:"port"`
}

type metaConfig struct {
	Title    string                `toml:"title"`
	Colors   metaColors            `toml:"colors"`
	Servers  []metaServer          `toml:"server"`
	Inline   metaServer            `toml:"inline"`
	Limits   map[string]int        `toml:"limits"`
	Named    map[string]metaServer `toml:"named"`
	Level    level                 `toml:"level"`
	Extra    any                   `toml:"extra"`
	Raw      map[string]any        `toml:"raw"`
	Points   []metaServer          `toml:"points"`
	Embedded struct {
		Deep struct {
			X int `toml:"x"`
		} `toml:"deep"`
	} `toml:"embedded"`
}

type badUnmarshaler struct{}

func (badUnmarshaler) UnmarshalTOML(any) error {
	return &DecodeError{Msg: "no thanks"}
}

func TestDecodeErrorPosition(t *testing.T) {
	type deep struct {
		A struct {
			B []struct {
				C int `toml:"c"`
			} `toml:"b"`
		} `toml:"a"`
	}
	tests := []struct {
		name      string
		doc       string
		v         any
		key       string
		line, col int
	}{
		{"top level", "x = 1\ntitle = 2", &metaConfig{}, "title", 2, 9},
		{"in table", "[colors]\n\nforeground = true", &metaConfig{}, "colors.foreground", 3, 14},
		{"table into scalar", "\n[title]\na = 1", &metaConfig{}, "title", 2, 1},
		{"implicit table", "[title.x]\na = 1", &metaConfig{}, "title", 1, 1},
		{"dotted implicit", "title.x = 1", &metaConfig{}, "title", 1, 1},
		{"array of tables", "[[server]]\nport = 1\n[[server]]\nport = 'x'", &metaConfig{}, "server.1.port", 4, 8},
		{"array element", "points = [{host = 'a'},\n  {port = 1.5}]", &metaConfig{}, "points.1.port", 2, 11},
		{"array into struct", "inline = [1, 2]", &metaConfig{}, "inline", 1, 10},
		{"inline table", "inline = {host = 'a', port = false}", &metaConfig{}, "inline.port", 1, 30},
		{"overflow", "[inline]\nport = 99999999999999999", &struct {
			Inline struct{ Port int8 } `toml:"inline"`
		}{}, "inline.port", 2, 8},
		{"text unmarshaler", "\nlevel = 'mid'", &metaConfig{}, "level", 2, 9},
		{"unmarshaler", "u = [1]", &struct{ U badUnmarshaler }{}, "", 1, 5},
		{"map value", "[limits]\ncpu = 'lots'", &metaConfig{}, "limits.cpu", 2, 7},
		{"map key", "[m]\nx = 1", &struct{ M map[int]int }{}, "m.x", 2, 5},
		{"nested arrays of tables", "[a]\n[[a.b]]\nc = 1\n[[a.b]]\nc = 'no'", &deep{}, "a.b.1.c", 5, 5},
		{"bom", "\xef\xbb\xbftitle = 1", &metaConfig{}, "title", 1, 9},
		{"nul in key", "[m]\n\"a\\u0000b\" = 1\n\"a\" = 'x'", &struct{ M map[string]int }{}, "m.a", 3, 7},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			for _, meta := range []bool{false, true} {
				var err error
				if meta {
					_, err = NewDecoder(strings.NewReader(tt.doc)).DecodeMetadata(tt.v)
				} else {
					err = Unmarshal([]byte(tt.doc), tt.v)
				}
				var de *DecodeError
				if !errors.As(err, &de) {
					t.Fatalf("meta %v: err = %v, want *DecodeError", meta, err)
				}
				if de.Key != tt.key || de.Line != tt.line || de.Column != tt.col {
					t.Errorf("meta %v: got %q at %d:%d, want %q at %d:%d (%v)", meta, de.Key, de.Line, de.Column, tt.key, tt.line, tt.col, err)
				}
				if !strings.HasPrefix(err.Error(), fmt.Sprintf("toml: line %d, column %d: ", tt.line, tt.col)) {
					t.Errorf("Error() = %q", err)
				}
			}
		})
	}

	// Errors not about a value keep no position.
	err := Unmarshal([]byte("a = 1"), nil)
	var de *DecodeError
	if !errors.As(err, &de) || de.Line != 0 || strings.Contains(err.Error(), "line") {
		t.Errorf("nil target: %v", err)
	}
	// DecodeError stays comparable.
	_ = *de == DecodeError{}
}

var errSharedDecode = &DecodeError{Msg: "shared"}

type sharedUnmarshaler struct{}

func (sharedUnmarshaler) UnmarshalTOML(any) error { return errSharedDecode }

// An Unmarshaler that returns the same *DecodeError every time must get the
// position of each value it was given, and the value itself stays as it was.
func TestDecodeErrorUnmarshalerShared(t *testing.T) {
	type doc struct{ A, B sharedUnmarshaler }
	check := func(src string, line, col int) error {
		err := Unmarshal([]byte(src), &doc{})
		var de *DecodeError
		if !errors.As(err, &de) {
			return fmt.Errorf("%q: err = %v, want *DecodeError", src, err)
		}
		if de.Line != line || de.Column != col || de.Msg != "shared" {
			return fmt.Errorf("%q: got line %d, column %d, msg %q; want %d, %d", src, de.Line, de.Column, de.Msg, line, col)
		}
		// The positioned copy still matches the Unmarshaler's own value.
		if !errors.Is(err, errSharedDecode) {
			return fmt.Errorf("%q: errors.Is(err, errSharedDecode) = false", src)
		}
		return nil
	}
	if err := check("\n\nA = 1\n", 3, 5); err != nil {
		t.Fatal(err)
	}
	if err := check("B = 1\n", 1, 5); err != nil {
		t.Fatal(err)
	}
	if errSharedDecode.Line != 0 || errSharedDecode.Column != 0 || errSharedDecode.path != nil {
		t.Fatalf("shared error changed: %+v", *errSharedDecode)
	}
	// Concurrent decodes must not race on it (run with -race).
	var wg sync.WaitGroup
	errs := make(chan error, 8)
	for i := range 8 {
		wg.Add(1)
		go func() {
			defer wg.Done()
			src, line := strings.Repeat("\n", i)+"A = 1\n", i+1
			errs <- check(src, line, 5)
		}()
	}
	wg.Wait()
	close(errs)
	for err := range errs {
		if err != nil {
			t.Error(err)
		}
	}
}

// DecodeMetadata positions the copy too, and it still matches the original.
func TestDecodeErrorUnmarshalerSharedMetadata(t *testing.T) {
	var v struct{ A sharedUnmarshaler }
	_, err := NewDecoder(strings.NewReader("\nA = 1\n")).DecodeMetadata(&v)
	var de *DecodeError
	if !errors.As(err, &de) || de.Line != 2 || de.Column != 5 {
		t.Fatalf("err = %v, want a *DecodeError at line 2, column 5", err)
	}
	if !errors.Is(err, errSharedDecode) {
		t.Fatalf("errors.Is(%v, errSharedDecode) = false", err)
	}
}

// Unwrap returns a plain nil, not a typed nil, when there is no original.
func TestDecodeErrorUnwrapNil(t *testing.T) {
	if err := (&DecodeError{Msg: "x"}).Unwrap(); err != nil {
		t.Fatalf("Unwrap() = %#v, want nil", err)
	}
	var target *DecodeError
	if errors.Is(&DecodeError{Msg: "x"}, target) {
		t.Fatal("errors.Is matched a nil *DecodeError")
	}
}

type typedNilUnmarshaler struct{}

func (typedNilUnmarshaler) UnmarshalTOML(any) error {
	var e *DecodeError
	return e
}

// An Unmarshaler that returns a nil *DecodeError in a non-nil error (a
// common Go mistake) gets it back unchanged, as before positions existed,
// and nothing panics.
func TestDecodeErrorUnmarshalerTypedNil(t *testing.T) {
	var v struct{ A typedNilUnmarshaler }
	err := Unmarshal([]byte("A = 1\n"), &v)
	if de, ok := err.(*DecodeError); !ok || de != nil {
		t.Fatalf("Unmarshal: err = %#v, want the nil *DecodeError", err)
	}
	_, err = NewDecoder(strings.NewReader("A = 1\n")).DecodeMetadata(&v)
	if de, ok := err.(*DecodeError); !ok || de != nil {
		t.Fatalf("DecodeMetadata: err = %#v, want the nil *DecodeError", err)
	}
}

// A nil *DecodeError must not panic in errors.Is/As (re-review R1 of #132).
func TestDecodeErrorUnwrapNilReceiver(t *testing.T) {
	var e *DecodeError
	if got := e.Unwrap(); got != nil {
		t.Fatalf("nil receiver Unwrap = %v, want nil", got)
	}
}
