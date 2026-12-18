package emoji

import (
	"iter"
	"sort"
	"strings"
)

// maxShortcode is the longest shortcode ReplaceShortcodes looks for, in
// bytes, colons excluded. The longest gemoji shortcode is 40 bytes.
const maxShortcode = 64

// Shortcode returns the emoji for a gemoji shortcode such as "smile" or
// ":smile:" (GitHub's, also used by many chat clients), or nil. Shortcodes
// are case-sensitive and always lowercase.
func Shortcode(code string) *Emoji {
	load()
	if len(code) >= 2 && code[0] == ':' && code[len(code)-1] == ':' {
		code = code[1 : len(code)-1]
	}
	return db.byCode[code]
}

// ShortcodesWithPrefix yields the shortcodes that start with prefix and
// their emoji, in byte order of the shortcode, for ":smi" completion. A
// leading colon in prefix is ignored. An emoji with several shortcodes is
// yielded once for each.
func ShortcodesWithPrefix(prefix string) iter.Seq2[string, *Emoji] {
	load()
	prefix = strings.TrimPrefix(prefix, ":")
	return func(yield func(string, *Emoji) bool) {
		i := sort.Search(len(db.codes), func(i int) bool { return db.codes[i].code >= prefix })
		for ; i < len(db.codes) && strings.HasPrefix(db.codes[i].code, prefix); i++ {
			if !yield(db.codes[i].code, db.codes[i].e) {
				return
			}
		}
	}
}

func isCodeByte(c byte) bool {
	return c >= 'a' && c <= 'z' || c >= '0' && c <= '9' || c == '_' || c == '+' || c == '-'
}

// ReplaceShortcodes replaces every known ":shortcode:" in s by its emoji
// and leaves the rest of s, unknown shortcodes included, as it is. It scans
// left to right: in ":x:smile:" the ":x:" is tried first and, being
// unknown, the scan resumes at its closing colon. It runs in time linear
// in len(s).
func ReplaceShortcodes(s string) string {
	load()
	var b strings.Builder
	last := 0 // s[:last] is written
	i := strings.IndexByte(s, ':')
	for i >= 0 && i+1 < len(s) {
		j := i + 1
		for j < len(s) && j-i-1 <= maxShortcode && isCodeByte(s[j]) {
			j++
		}
		if j < len(s) && s[j] == ':' && j > i+1 {
			if e := db.byCode[s[i+1:j]]; e != nil {
				if b.Len() == 0 {
					b.Grow(len(s))
				}
				b.WriteString(s[last:i])
				b.WriteString(e.seq)
				last = j + 1
				k := strings.IndexByte(s[last:], ':')
				if k < 0 {
					break
				}
				i = last + k
				continue
			}
			i = j // the closing colon may open the next shortcode
			continue
		}
		k := strings.IndexByte(s[j:], ':')
		if k < 0 {
			break
		}
		i = j + k
	}
	if last == 0 {
		return s
	}
	b.WriteString(s[last:])
	return b.String()
}
