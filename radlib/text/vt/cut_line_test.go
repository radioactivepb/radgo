package vt

import (
	"fmt"
	"math/rand"
	"slices"
	"strings"
	"testing"
)

// A line that is printed, with the line break after it yet to come, keeps its
// end in a window too low for all of it (#633).
func TestResizeKeepsCursorLine(t *testing.T) {
	type size struct{ cols, rows int }
	const line = "SOAK-END-1234"
	tests := []struct {
		name  string
		out   string
		sizes []size
		then  string // before the window is as large as at first again
		want  []string
	}{
		{"one row", "one\r\n" + line + "\r", []size{{8, 1}}, "", []string{"one", line, "two"}},
		{"two rows", "one\r\n" + line + "\r", []size{{5, 2}}, "", []string{"one", line, "two"}},
		{"cursor inside", "one\r\nhello world\x1b[6D", []size{{5, 1}}, "", []string{"one", "hello world", "two"}},
		{"in steps", "one\r\n" + line + "\r", []size{{12, 4}, {8, 3}, {8, 1}, {3, 1}, {4, 2}, {2, 1}, {9, 1}}, "", []string{"one", line, "two"}},
		{"lower only", "one\r\n" + line + "\r", []size{{8, 10}, {8, 1}, {8, 10}}, "", []string{"one", line, "two"}},
		{"line break while small", "one\r\n" + line + "\r", []size{{5, 1}}, "\ntwo\r\nthree", []string{"one", line, "two", "three", "two"}},
		{"written over", "one\r\n" + line + "\r", []size{{8, 1}}, "other", []string{"one", "otherEND", "two"}},
		{"written over by a longer one", "one\r\n" + line + "\r", []size{{8, 1}}, "another line", []string{"one", "another line", "two"}},
		{"erased", "one\r\n" + line + "\r", []size{{8, 1}}, "\x1b[J", []string{"one", "", "two"}},
		{"erased from the cursor", "one\r\n" + line + "\x1b[6D", []size{{7, 1}}, "\x1b[J", []string{"one", "SOAK-EN", "two"}},
		{"wide characters", "one\r\nab日本語日本語\r", []size{{5, 1}, {3, 1}}, "", []string{"one", "ab日本語日本語", "two"}},
	}
	for _, history := range []int{0, 100} {
		for _, tt := range tests {
			t.Run(fmt.Sprintf("%s, history %d", tt.name, history), func(t *testing.T) {
				s, _ := newTest(40, 10)
				s.SetScrollback(history)
				feed(s, tt.out)
				for _, z := range tt.sizes {
					s.Resize(z.cols, z.rows)
				}
				feed(s, tt.then)
				s.Resize(40, 10)
				feed(s, "\r\ntwo")
				got, want := logicalLines(s), tt.want
				if history == 0 { // what has scrolled off is gone
					got = got[max(0, len(got)-1):]
					want = want[len(want)-1:]
				}
				if !slices.Equal(got, want) {
					t.Errorf("lines are %q, want %q", got, want)
				}
			})
		}
	}
}

// A Resize comes between the CR and the LF at the end of a line, and the line
// takes more rows after it. The LF is still the end of the line: what comes next
// is not written over its end (#633).
func TestResizeInsideLineBreak(t *testing.T) {
	const line = "a line of output that is to stay"
	for _, tt := range []struct {
		name  string
		sizes [][2]int
		end   string // what comes after the resizes
		want  []string
	}{
		{"narrower", [][2]int{{10, 10}}, "\n", []string{"one", line, "next"}},
		{"low too", [][2]int{{10, 2}}, "\n", []string{"one", line, "next"}},
		{"twice", [][2]int{{10, 3}, {7, 4}}, "\n", []string{"one", line, "next"}},
		{"CR CR LF", [][2]int{{10, 10}}, "\r\n", []string{"one", line, "next"}},
		{"not a line break", [][2]int{{16, 10}}, "\x1b[B", []string{"one", "a line of outputnextt is to stay"}},
	} {
		t.Run(tt.name, func(t *testing.T) {
			s, _ := newTest(40, 10)
			s.SetScrollback(100)
			feed(s, "one\r\n"+line+"\r")
			for _, z := range tt.sizes {
				s.Resize(z[0], z[1])
			}
			feed(s, tt.end+"next")
			s.Resize(40, 10)
			if got := logicalLines(s); !slices.Equal(got, tt.want) {
				t.Errorf("lines are %q, want %q", got, tt.want)
			}
		})
	}
}

// Lines are printed while the window takes one size after the other, at any
// point between two bytes. All of the text is there at the end, once and in
// order (#633).
func TestResizeWhileLinesPrint(t *testing.T) {
	for seed := range 300 {
		r := rand.New(rand.NewSource(int64(seed)))
		s, _ := newTest(40, 10)
		s.SetScrollback(5000)
		var out string
		for i := range 30 {
			out += fmt.Sprintf("<%d%s>\r\n", i, strings.Repeat(string(rune('a'+i%26)), r.Intn(40)))
		}
		for left := out; left != ""; {
			k := 1 + r.Intn(min(len(left), 30))
			if i := strings.IndexByte(left, '\r'); r.Intn(2) == 0 && i >= 0 {
				k = i + 1
			}
			feed(s, left[:k])
			left = left[k:]
			for range r.Intn(4) {
				s.Resize(1+r.Intn(45), 1+r.Intn(6))
			}
		}
		s.Resize(60, 10)
		got, want := strings.Join(logicalLines(s), ""), strings.ReplaceAll(out, "\r\n", "")
		if got != want {
			t.Fatalf("seed %d: the text is\n%s\nwant\n%s", seed, got, want)
		}
	}
}
