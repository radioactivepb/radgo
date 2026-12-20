package ini

import (
	"fmt"
	"reflect"
	"strings"
	"testing"

	"git.radon.win/radon/radgo/radlib/internal/testutil"
)

func issue427Section(n int) []byte {
	var b strings.Builder
	b.WriteString("[s]\n")
	for i := 0; i < n; i++ {
		fmt.Fprintf(&b, "k%d=\n", i)
	}
	return []byte(b.String())
}

// Issue #427: Unmarshal walked every key of a section once per distinct
// key name, so a section of n keys cost n*n compares when decoded into a
// map. The keys are now grouped by name once.
func TestIssue427UnmarshalMapGrowth(t *testing.T) {
	testutil.CheckGrowth(t, 5000, 40000, 1.6, func(n int) func() {
		data := issue427Section(n)
		return func() {
			m := map[string]map[string]string{}
			if err := Unmarshal(data, &m); err != nil {
				t.Fatal(err)
			}
			if len(m["s"]) != n {
				t.Fatalf("%d keys, want %d", len(m["s"]), n)
			}
		}
	})
}

// The sibling loop: global keys (and section keys) of a struct, where
// many spellings of one field name each walked the whole section.
func TestIssue427UnmarshalStructGrowth(t *testing.T) {
	type sec struct{ Abcdefghijklmnop string }
	type file struct {
		Abcdefghijklmnop string
		S                sec
	}
	testutil.CheckGrowth(t, 4000, 32000, 1.6, func(n int) func() {
		var b strings.Builder
		for _, head := range []string{"", "[S]\n"} {
			b.WriteString(head)
			for i := 0; i < n; i++ {
				name := []byte("abcdefghijklmnop")
				for bit := range name {
					if i>>bit&1 == 1 {
						name[bit] -= 'a' - 'A'
					}
				}
				fmt.Fprintf(&b, "%s=%d\n", name, i)
			}
		}
		data := []byte(b.String())
		return func() {
			var f file
			if err := Unmarshal(data, &f); err != nil {
				t.Fatal(err)
			}
		}
	})
}

// Repeated keys keep their meaning: a slice gets every value in file
// order, anything else the last one, and map keys are the distinct names.
func TestIssue427RepeatedKeys(t *testing.T) {
	data := []byte("g=1\nx=0\ng=2\n[s]\na=1\nb=2\na=3\n[t]\na=1\nb=2\na=3\n")
	var v struct {
		G []int
		X int
		S map[string][]string
		T struct {
			A int
			B string
		}
	}
	if err := Unmarshal(data, &v); err != nil {
		t.Fatal(err)
	}
	if !reflect.DeepEqual(v.G, []int{1, 2}) || v.X != 0 ||
		!reflect.DeepEqual(v.S, map[string][]string{"a": {"1", "3"}, "b": {"2"}}) ||
		v.T.A != 3 || v.T.B != "2" {
		t.Fatalf("got %+v", v)
	}
}
