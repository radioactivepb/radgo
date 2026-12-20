// Command fixmd post-processes the README.md files that gomarkdoc writes so
// that Forgejo's KaTeX renderer leaves them alone: gomarkdoc escapes
// parentheses as \( and \), which Forgejo reads as math delimiters, and a
// bare $ can start a math span. Outside fenced code blocks and inline code
// spans, \( \) \[ \] become plain brackets and $ becomes \$.
package main

import (
	"fmt"
	"os"
	"strings"
)

var plain = strings.NewReplacer(`\(`, "(", `\)`, ")", `\[`, "[", `\]`, "]", "$", `\$`)

func fix(s string) string {
	lines := strings.Split(s, "\n")
	fence := false
	for i, l := range lines {
		if strings.HasPrefix(strings.TrimSpace(l), "```") {
			fence = !fence
			continue
		}
		if fence {
			continue
		}
		parts := strings.Split(l, "`")
		for j := 0; j < len(parts); j += 2 { // even parts are outside code spans
			parts[j] = plain.Replace(parts[j])
		}
		lines[i] = strings.Join(parts, "`")
	}
	return strings.Join(lines, "\n")
}

func main() {
	for _, p := range os.Args[1:] {
		b, err := os.ReadFile(p)
		if err != nil {
			fmt.Fprintln(os.Stderr, err)
			os.Exit(1)
		}
		if out := fix(string(b)); out != string(b) {
			if err := os.WriteFile(p, []byte(out), 0o644); err != nil {
				fmt.Fprintln(os.Stderr, err)
				os.Exit(1)
			}
		}
	}
}
