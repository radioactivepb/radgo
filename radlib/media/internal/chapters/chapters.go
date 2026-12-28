// Package chapters finishes the chapter lists that container readers gather.
package chapters

import (
	"cmp"
	"slices"
	"strings"
	"time"

	"git.radon.win/radon/radgo/radlib/media"
)

// Max is the most chapters a reader keeps of a file.
const Max = 1 << 12

// MaxTitle is the most bytes of a chapter's title that are kept.
const MaxTitle = 1 << 10

// Title returns a title as it is kept: valid UTF-8 of at most MaxTitle
// bytes, without the zeros some files end it with.
func Title(b []byte) string {
	b = b[:min(len(b), MaxTitle)]
	return strings.ToValidUTF8(strings.TrimRight(string(b), "\x00"), "\uFFFD")
}

// Finish returns a copy of ch ordered by Start, in which a chapter without an
// end ends where the next one begins, and the last at total, if that is past
// its start.
func Finish(ch []media.Chapter, total time.Duration) []media.Chapter {
	if len(ch) == 0 {
		return nil
	}
	out := slices.Clone(ch)
	slices.SortStableFunc(out, func(a, b media.Chapter) int { return cmp.Compare(a.Start, b.Start) })
	next := total // where the next chapter that starts later begins
	for i := len(out) - 1; i >= 0; i-- {
		if out[i].End <= out[i].Start {
			out[i].End = max(next, out[i].Start)
		}
		if i > 0 && out[i-1].Start < out[i].Start {
			next = out[i].Start
		}
	}
	return out
}
