package regex_test

import (
	"fmt"
	"strings"
	"unicode/utf16"

	"git.radon.win/radon/radgo/radlib/text/regex"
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

func ExampleRegexp_AppendExecUTF16() {
	re := regex.MustCompile(`(\w+)=(\w+)`, "g")
	in := utf16.Encode([]rune("a=1 b=2 c=3"))
	var groups []int // reused for every match
	var err error
	for at := 0; ; {
		groups, err = re.AppendExecUTF16(groups[:0], in, at)
		if err != nil || len(groups) == 0 {
			break
		}
		k, v := groups[2:4], groups[4:6]
		fmt.Println(string(utf16.Decode(in[k[0]:k[1]])), string(utf16.Decode(in[v[0]:v[1]])))
		at = max(groups[1], at+1)
	}
	// Output:
	// a 1
	// b 2
	// c 3
}

func ExampleRegexp_AppendExecUTF16Steps() {
	// Several searches share one budget of steps: each gets what is
	// left, and once a search runs out of it the rest are skipped.
	quick := regex.MustCompile(`a+`, "")
	slow := regex.MustCompile(`(a|aa)+b`, "") // exponential on "aaa..."
	in := utf16.Encode([]rune(strings.Repeat("a", 40)))
	budget := 100_000
	for _, re := range []*regex.Regexp{quick, slow, quick} {
		if budget <= 0 {
			fmt.Println(re.Source(), "skipped")
			continue
		}
		m, steps, err := re.AppendExecUTF16Steps(nil, in, 0, budget)
		budget -= steps
		fmt.Println(re.Source(), m, err)
	}
	// Output:
	// a+ [0 40] <nil>
	// (a|aa)+b [] regex: backtracking limit exceeded
	// a+ skipped
}
