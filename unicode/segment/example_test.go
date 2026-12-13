package segment_test

import (
	"fmt"

	"git.radon.win/radon/radlib-go/v2/unicode/segment"
)

// Count user-perceived characters: a flag and an accented letter written
// with a combining mark are one grapheme cluster each.
func Example() {
	s := "e" + string(rune(0x301)) + "!" + string([]rune{0x1F1FA, 0x1F1F8})
	fmt.Println(len(s), "bytes,", len([]rune(s)), "code points,", segment.GraphemeCount(s), "graphemes")
	for g := range segment.Graphemes(s) {
		fmt.Printf("%d ", len(g))
	}
	fmt.Println()
	// Output:
	// 12 bytes, 5 code points, 3 graphemes
	// 3 1 8
}

// Words yields spaces and punctuation too; IsWordLike keeps the words.
func ExampleWords() {
	for w := range segment.Words("Don't stop, 3.14!") {
		fmt.Printf("%q %v\n", w, segment.IsWordLike(w))
	}
	// Output:
	// "Don't" true
	// " " false
	// "stop" true
	// "," false
	// " " false
	// "3.14" true
	// "!" false
}

func ExampleSentences() {
	for s := range segment.Sentences("Hi there. How are you? Fine.") {
		fmt.Printf("%q\n", s)
	}
	// Output:
	// "Hi there. "
	// "How are you? "
	// "Fine."
}

// The First functions give the byte length of the first segment, for
// moving a cursor one step at a time.
func ExampleFirstGrapheme() {
	s := []byte("a" + string(rune(0x308)) + "bc")
	n := segment.FirstGrapheme(s)
	fmt.Println(n, string(s[:n]) == "a"+string(rune(0x308)), segment.FirstGrapheme(""))
	// Output: 3 true 0
}

func ExampleIsExtendedPictographic() {
	fmt.Println(segment.IsExtendedPictographic(0x1F600), segment.IsExtendedPictographic('a'))
	// Output: true false
}
