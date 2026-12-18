package shellenv

import (
	"slices"
	"strings"
	"testing"
)

func TestShellenvParse(t *testing.T) {
	const m = "_M_"
	tests := []struct {
		in   string
		want []string
		ok   bool
	}{
		{"noise\n_M_A=1\x00B=x=y\x00C=\x00_M_", []string{"A=1", "B=x=y", "C="}, true},
		{"_M_A=1\x00=bad\x00junk\x00\x00_M_tail", []string{"A=1"}, true},
		{"_M_A=line\nnext\x00_M_", []string{"A=line\nnext"}, true},
		{"_M_A=1\x00", nil, false},
		{"A=1\x00", nil, false},
		{"_M__M_", nil, false},
		{"_M_junk\x00_M_", nil, false},
		{"", nil, false},
	}
	for _, tt := range tests {
		got, ok := parse([]byte(tt.in), m)
		if ok != tt.ok || !slices.Equal(got, tt.want) {
			t.Errorf("parse(%q) = %q, %v; want %q, %v", tt.in, got, ok, tt.want, tt.ok)
		}
	}
}

func TestShellenvLookup(t *testing.T) {
	env := []string{"A=1", "B=2", "A=3", "NOEQ"}
	if lookup(env, "A") != "3" || lookup(env, "B") != "2" || lookup(env, "NOEQ") != "" || lookup(env, "C") != "" {
		t.Error("lookup wrong")
	}
}

func FuzzShellenvParse(f *testing.F) {
	f.Add([]byte("x_M_A=1\x00B=2\x00_M_y"))
	f.Add([]byte("_M_\x00=\x00_M_"))
	f.Fuzz(func(t *testing.T, b []byte) {
		env, ok := parse(b, "_M_")
		if ok != (len(env) > 0) {
			t.Fatalf("ok = %v with %d entries", ok, len(env))
		}
		for _, kv := range env {
			k, _, found := strings.Cut(kv, "=")
			if !found || k == "" || strings.ContainsRune(kv, 0) || strings.Contains(kv, "_M_") {
				t.Fatalf("bad entry %q", kv)
			}
		}
	})
}
