package yaml

import (
	"fmt"
	"reflect"
	"strings"
	"testing"
	"time"
)

// TestIssue448MarshalReadable checks that Marshal refuses values whose
// YAML Unmarshal would refuse (two keys with the same text, an inline
// map key equal to a field name, a year outside 0000-9999), and still
// writes the values next to them that read back.
func TestIssue448MarshalReadable(t *testing.T) {
	type T struct {
		Name  string
		Extra map[string]string `yaml:",inline"`
	}
	type U struct{ Tm time.Time }
	for i, in := range []any{
		map[any]any{1: "a", "1": "b"},
		map[any]any{nil: 1, "null": 2},
		map[any]any{true: 1, "true": 2},
		T{Name: "a", Extra: map[string]string{"name": "x"}},
		U{time.Date(10000, 1, 1, 0, 0, 0, 0, time.UTC)},
		U{time.Date(-1, 1, 1, 0, 0, 0, 0, time.UTC)},
	} {
		b, err := Marshal(in)
		if err == nil {
			t.Errorf("%d: Marshal wrote %q with no error", i, b)
		} else if !strings.Contains(err.Error(), "twice") && !strings.Contains(err.Error(), "year") {
			t.Errorf("%d: %v", i, err)
		}
	}
	for i, in := range []any{
		map[any]any{1: "a", "2": "b", 1.5: "c"},
		T{Name: "a", Extra: map[string]string{"other": "x"}},
		U{time.Date(9999, 12, 31, 23, 59, 59, 0, time.UTC)},
		U{time.Date(0, 1, 1, 0, 0, 0, 0, time.UTC)},
	} {
		b, err := Marshal(in)
		if err != nil {
			t.Fatalf("%d: %v", i, err)
		}
		out := reflect.New(reflect.TypeOf(in))
		if err := Unmarshal(b, out.Interface()); err != nil {
			t.Errorf("%d: Marshal wrote %q; Unmarshal: %v", i, b, err)
		} else if fmt.Sprint(out.Elem().Interface()) != fmt.Sprint(in) {
			t.Errorf("%d: %#v -> %q -> %#v", i, in, b, out.Elem().Interface())
		}
	}
}
