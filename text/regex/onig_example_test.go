package regex_test

import (
	"fmt"
	"unicode/utf16"

	"git.radon.win/radon/radlib-go/text/regex"
)

func ExampleCompileOniguruma() {
	// A TextMate-style rule: a keyword, then a name, with \G pinning the
	// second search to where the first one stopped.
	kw := regex.MustCompileOniguruma(`\b(func)\s+`)
	name := regex.MustCompileOniguruma(`\G([[:alpha:]_]\w*)`)
	line := utf16.Encode([]rune("func naïve() {}\n"))

	m, _ := kw.ExecUTF16(line, 0)
	fmt.Println(m.Group(1))
	m, _ = name.ExecUTF16(line, m.End())
	s, e := m.Group(1)
	fmt.Println(string(utf16.Decode(line[s:e])))
	// Output:
	// 0 4
	// naïve
}
