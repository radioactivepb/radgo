package toml

import (
	"errors"
	"fmt"
	"strings"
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
