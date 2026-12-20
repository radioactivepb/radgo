package spellcheck_test

import (
	"fmt"

	"git.radon.win/radon/radgo/radlib/text/spell"
	"git.radon.win/radon/radgo/radui/widget/spellcheck"
)

// WordAt finds the misspelled word under a position, for a custom menu or
// a shortcut that fixes the word at the caret.
func ExampleChecker_WordAt() {
	d, err := spell.Load([]byte("SET UTF-8\n"), []byte("3\nhello\nworld\nthere\n"))
	if err != nil {
		panic(err)
	}
	c := spellcheck.New(d)

	text := "hello wrold there"
	for _, at := range []int{2, 8} {
		start, end, word, ok := c.WordAt(text, at)
		fmt.Println(at, ok, word, start, end)
	}
	// Output:
	// 2 false  0 0
	// 8 true wrold 6 11
}
