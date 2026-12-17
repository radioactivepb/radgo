package toml

import (
	"encoding/json"
	"fmt"
	"math"
	"strings"
	"testing"
)

// TestIssue449LocalRange checks that LocalTime.String does not panic for a
// Nanosecond out of range, and that Marshal and MarshalText refuse local
// dates and times TOML cannot hold instead of writing invalid TOML, while
// MarshalText keeps returning the String text (lead decision for #449), so
// encoding/json of a struct with a zero LocalDate works as before.
func TestIssue449LocalRange(t *testing.T) {
	for _, ns := range []int{1e9, 2e9, -1e9, -1, math.MaxInt} {
		_ = LocalTime{Nanosecond: ns}.String()
	}
	for i, v := range []any{
		LocalTime{Nanosecond: 1e9},
		LocalTime{Nanosecond: -5},
		LocalTime{Hour: 24},
		LocalTime{Minute: 60},
		LocalDate{Year: 12345, Month: 13, Day: 1},
		LocalDate{Year: 2026, Month: 2, Day: 30},
		LocalDate{Year: -1, Month: 1, Day: 1},
		LocalDate{},
		LocalDateTime{LocalDate{2026, 1, 1}, LocalTime{Hour: 25}},
	} {
		b, err := Marshal(map[string]any{"v": v})
		if err == nil || !strings.Contains(err.Error(), "out of range") {
			t.Errorf("%d: Marshal(%#v) wrote %q, err %v", i, v, b, err)
		}
		want := v.(fmt.Stringer).String()
		if b, err := v.(interface{ MarshalText() ([]byte, error) }).MarshalText(); err != nil || string(b) != want {
			t.Errorf("%d: MarshalText = %q, %v; want %q, nil", i, b, err, want)
		}
	}
	type T struct {
		D  LocalDate
		T  LocalTime
		DT LocalDateTime
	}
	in := T{LocalDate{2024, 2, 29}, LocalTime{23, 59, 59, 120000000}, LocalDateTime{LocalDate{0, 1, 1}, LocalTime{0, 0, 0, 1}}}
	b, err := Marshal(in)
	if err != nil {
		t.Fatal(err)
	}
	if want := "D = 2024-02-29\nT = 23:59:59.12\nDT = 0000-01-01T00:00:00.000000001\n"; string(b) != want {
		t.Errorf("wrote %q, want %q", b, want)
	}
	var out T
	if err := Unmarshal(b, &out); err != nil || out != in {
		t.Errorf("read %+v, %v", out, err)
	}
	j, err := json.Marshal(T{})
	if want := `{"D":"0000-00-00","T":"00:00:00","DT":"0000-00-00T00:00:00"}`; err != nil || string(j) != want {
		t.Errorf("json.Marshal(T{}) = %s, %v; want %s", j, err, want)
	}
}
