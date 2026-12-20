package regex

import (
	"errors"
	"slices"
	"strings"
	"testing"
	"unicode/utf16"

	"git.radon.win/radon/radlib-go/v2/internal/testutil"
)

func execInput() []uint16 {
	var s []rune
	for len(s) < 10000 {
		s = append(s, []rune("key1=value one; key2=value two; ")...)
	}
	return utf16.Encode(s)
}

// BenchmarkExecUTF16 walks every match of a pattern with groups, as a
// tokenizer would.
func BenchmarkExecUTF16(b *testing.B) {
	re := MustCompile(`(\w+)=(\w+)( \w+)?`, "g")
	in := execInput()
	b.ReportAllocs()
	for i := 0; i < b.N; i++ {
		for at := 0; ; {
			m, err := re.ExecUTF16(in, at)
			if err != nil {
				b.Fatal(err)
			}
			if m == nil {
				break
			}
			at = max(m.End(), at+1)
		}
	}
}

// BenchmarkAppendExecUTF16 is BenchmarkExecUTF16 reusing one slice
// (issue #62): no allocation per match.
func BenchmarkAppendExecUTF16(b *testing.B) {
	re := MustCompile(`(\w+)=(\w+)( \w+)?`, "g")
	in := execInput()
	var groups []int
	var err error
	b.ReportAllocs()
	for i := 0; i < b.N; i++ {
		for at := 0; ; {
			groups, err = re.AppendExecUTF16(groups[:0], in, at)
			if err != nil {
				b.Fatal(err)
			}
			if len(groups) == 0 {
				break
			}
			at = max(groups[1], at+1)
		}
	}
}

// AppendExecUTF16 gives what ExecUTF16 gives, appended after dst.
func TestAppendExecUTF16MatchesExec(t *testing.T) {
	in := utf16.Encode([]rune("ab 😀x key=val k2=v2 zz"))
	for _, c := range [][2]string{
		{`(\w+)=(\w+)( \w+)?`, "g"}, {`(a)|(b)`, "g"}, {`.`, "gu"}, {`(?<n>z)+`, "y"}, {`q`, ""}, {`\w`, ""},
	} {
		re := MustCompile(c[0], c[1])
		prefix := []int{7, 8, 9}
		for at := -1; at <= len(in)+1; at++ {
			m, err := re.ExecUTF16(in, at)
			got, gerr := re.AppendExecUTF16(slices.Clone(prefix), in, at)
			if !errors.Is(gerr, err) || err != nil && gerr == nil {
				t.Fatalf("%s at %d: err %v, ExecUTF16 %v", c[0], at, gerr, err)
			}
			want := prefix
			if m != nil {
				want = append(slices.Clone(prefix), m.Groups...)
			}
			if !slices.Equal(got, want) {
				t.Errorf("/%s/%s at %d: got %v, want %v", c[0], c[1], at, got, want)
			}
		}
	}
}

// With no match or an error, dst comes back unchanged.
func TestAppendExecUTF16Unchanged(t *testing.T) {
	dst := []int{1, 2}
	got, err := MustCompile(`x`, "").AppendExecUTF16(dst, utf16.Encode([]rune("abc")), 0)
	if err != nil || !slices.Equal(got, dst) {
		t.Errorf("no match: %v, %v; want %v, nil", got, err, dst)
	}
	re := MustCompile(`(a*)*b`, "")
	re.BacktrackLimit = 1000
	got, err = re.AppendExecUTF16(dst, utf16.Encode([]rune(strings.Repeat("a", 40))), 0)
	if err == nil || !slices.Equal(got, dst) {
		t.Errorf("limit: %v, %v; want %v and an error", got, err, dst)
	}
}

// Issue #62: reusing the slice, a match allocates nothing.
func TestAppendExecUTF16NoAlloc(t *testing.T) {
	if testutil.RaceEnabled {
		t.Skip("sync.Pool drops items at random under the race detector")
	}
	re := MustCompile(`(\w+)=(\w+)( \w+)?`, "g")
	in := execInput()
	groups := make([]int, 0, 2*(re.NumGroups()+1))
	var at int
	allocs := testing.AllocsPerRun(200, func() {
		var err error
		groups, err = re.AppendExecUTF16(groups[:0], in, at)
		if err != nil || len(groups) == 0 {
			t.Fatalf("no match at %d: %v", at, err)
		}
		at = groups[1]
		if at >= len(in)-40 {
			at = 0
		}
	})
	if allocs != 0 {
		t.Errorf("AppendExecUTF16 allocated %v times a match, want 0", allocs)
	}
}
