package cli

import (
	"errors"
	"strings"

	"git.radon.win/radon/radgo/radlib/internal/errs"
)

// Limits of [Split].
const (
	MaxLine  = 1 << 20 // bytes
	MaxWords = 4096
)

// Errors from [Split].
var (
	// ErrUnterminated means the line ends inside quotes or after a
	// backslash: a REPL can read another line and try again.
	ErrUnterminated = errors.New("cli: unterminated quote or escape")
	// ErrTooLarge means the line is over a limit. ErrTooLong and
	// ErrTooManyWords, which say which one, wrap it.
	ErrTooLarge     = errors.New("cli: input too large")
	ErrTooLong      = errs.Kind("cli: line too long", ErrTooLarge)
	ErrTooManyWords = errs.Kind("cli: too many words", ErrTooLarge)
)

// Split cuts line into words as a POSIX shell does, without any
// expansion: words are separated by spaces, tabs, newlines and carriage
// returns; text in
// single quotes is taken as it is; in double quotes a backslash escapes
// only $, `, ", \ and a newline; elsewhere a backslash escapes the next
// character, and a backslash before a newline joins the lines. A '#' at
// the start of a word begins a comment to the end of the line. "" and ”
// give an empty word. $, ` and globs have no special meaning. Lines over
// [MaxLine] bytes or with more than [MaxWords] words are refused.
func Split(line string) ([]string, error) {
	if len(line) > MaxLine {
		return nil, ErrTooLong
	}
	var words []string
	var b strings.Builder
	inWord := false
	for i := 0; i < len(line); i++ {
		c := line[i]
		switch {
		case c == ' ' || c == '\t' || c == '\n' || c == '\r':
			if inWord {
				if len(words) == MaxWords {
					return nil, ErrTooManyWords
				}
				words = append(words, b.String())
				b.Reset()
				inWord = false
			}
		case c == '#' && !inWord:
			for i < len(line) && line[i] != '\n' {
				i++
			}
		case c == '\\':
			if i+1 >= len(line) {
				return nil, ErrUnterminated
			}
			i++
			if line[i] != '\n' {
				b.WriteByte(line[i])
				inWord = true
			}
		case c == '\'':
			j := strings.IndexByte(line[i+1:], '\'')
			if j < 0 {
				return nil, ErrUnterminated
			}
			b.WriteString(line[i+1 : i+1+j])
			i += j + 1
			inWord = true
		case c == '"':
			inWord = true
			i++
			for ; ; i++ {
				if i >= len(line) {
					return nil, ErrUnterminated
				}
				c := line[i]
				if c == '"' {
					break
				}
				if c == '\\' && i+1 < len(line) && strings.IndexByte("$`\"\\\n", line[i+1]) >= 0 {
					i++
					if line[i] != '\n' {
						b.WriteByte(line[i])
					}
					continue
				}
				b.WriteByte(c)
			}
		default:
			b.WriteByte(c)
			inWord = true
		}
	}
	if inWord {
		if len(words) == MaxWords {
			return nil, ErrTooManyWords
		}
		words = append(words, b.String())
	}
	return words, nil
}
