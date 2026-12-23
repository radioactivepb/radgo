package linebreak_test

import (
	"fmt"

	"git.radon.win/radon/radgo/radlib/unicode/linebreak"
)

// Split text into the pieces a line may end after; a line wrapper fits as
// many pieces as it can on each line.
func Example() {
	for seg := range linebreak.Segments("Hello, world-wide web.\nNext") {
		fmt.Printf("%q mandatory=%v\n", seg.Text, seg.Mandatory)
	}
	// Output:
	// "Hello, " mandatory=false
	// "world-" mandatory=false
	// "wide " mandatory=false
	// "web.\n" mandatory=true
	// "Next" mandatory=true
}

func ExampleBreaks() {
	fmt.Println(linebreak.Breaks("a b"), linebreak.Breaks(""))
	// Output: [2 3] []
}

func ExampleBreaker() {
	b := linebreak.NewBreaker([]byte("one two"))
	for {
		pos, mandatory := b.Next()
		if pos < 0 {
			break
		}
		fmt.Println(pos, mandatory)
	}
	// Output:
	// 4 false
	// 7 true
}

func ExampleClass() {
	fmt.Println(linebreak.Class('a'), linebreak.Class(' '), linebreak.Class('\n'), linebreak.Class('\u3041'), linebreak.Class('\u0E01'), linebreak.Class('\u0E31'))
	// Output: AL SP LF CJ AL CM
}

// splitter is a toy Dictionary that knows two Thai words. Real programs
// use git.radon.win/radon/radgo/radlib/unicode/linebreak/dict.
type splitter struct{}

func (splitter) WordBreaks(dst []int, run []rune) []int {
	// "ภาษาไทย" (Thai language) is "ภาษา" + "ไทย".
	if string(run) == "ภาษาไทย" {
		dst = append(dst, 4)
	}
	return dst
}

// A Dictionary adds break opportunities inside Thai, Lao, Khmer and
// Myanmar text, which has no spaces between words.
func ExampleOptions() {
	o := &linebreak.Options{Dictionary: splitter{}}
	for seg := range linebreak.SegmentsOptions("ภาษาไทย ok", o) {
		fmt.Printf("%q\n", seg.Text)
	}
	fmt.Println(linebreak.Breaks("ภาษาไทย ok"), linebreak.BreaksOptions("ภาษาไทย ok", o))
	// Output:
	// "ภาษา"
	// "ไทย "
	// "ok"
	// [22 24] [12 22 24]
}
