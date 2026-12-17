package plist

import (
	"reflect"
	"testing"
)

type Issue450Emb struct {
	Name  string
	Other string
}

type Issue450Tagged struct {
	ID string `plist:"Name"`
}

type Issue450Untagged struct{ Name string }

// TestIssue450EmbeddedNameConflict checks that a field of an embedded
// struct with the same name as an outer field does not overwrite it on
// Marshal or Unmarshal: the shallowest field wins, then the only tagged
// one, as in encoding/json; an unresolved conflict drops the name.
func TestIssue450EmbeddedNameConflict(t *testing.T) {
	type T struct {
		Name string
		Issue450Emb
	}
	in := T{Name: "outer", Issue450Emb: Issue450Emb{Name: "inner", Other: "o"}}
	for _, f := range []Format{XML, Binary} {
		b, err := Marshal(in, f)
		if err != nil {
			t.Fatal(err)
		}
		var g map[string]any
		if _, err := Unmarshal(b, &g); err != nil || g["Name"] != "outer" || g["Other"] != "o" || len(g) != 2 {
			t.Errorf("%v: wrote %v, %v", f, g, err)
		}
		var out T
		if _, err := Unmarshal(b, &out); err != nil {
			t.Fatal(err)
		}
		want := in
		want.Issue450Emb.Name = ""
		if !reflect.DeepEqual(out, want) {
			t.Errorf("%v: %+v -> %+v", f, in, out)
		}
	}
	// Same depth: the tagged field wins; two untagged ones are dropped.
	type U struct {
		Issue450Tagged
		Issue450Untagged
	}
	b, err := Marshal(U{Issue450Tagged{"tagged"}, Issue450Untagged{"untagged"}}, XML)
	if err != nil {
		t.Fatal(err)
	}
	var g map[string]any
	if _, err := Unmarshal(b, &g); err != nil || len(g) != 1 || g["Name"] != "tagged" {
		t.Errorf("tagged: %v, %v", g, err)
	}
	type V struct {
		Issue450Emb
		Issue450Untagged
	}
	b, err = Marshal(V{Issue450Emb{"a", "o"}, Issue450Untagged{"b"}}, XML)
	if err != nil {
		t.Fatal(err)
	}
	g = nil
	if _, err := Unmarshal(b, &g); err != nil || len(g) != 1 || g["Other"] != "o" {
		t.Errorf("dropped: %v, %v", g, err)
	}
}
