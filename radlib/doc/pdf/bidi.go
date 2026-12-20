package pdf

import "unicode"

func isRTL(r rune) bool {
	return r >= 0x0590 && r <= 0x08ff || r >= 0xfb1d && r <= 0xfdff || r >= 0xfe70 && r <= 0xfeff ||
		r >= 0x10800 && r <= 0x10fff || r >= 0x1e800 && r <= 0x1efff
}

func isLTRStrong(r rune) bool {
	return !isRTL(r) && (unicode.IsLetter(r) || unicode.IsDigit(r))
}

var mirror = map[rune]rune{'(': ')', ')': '(', '[': ']', ']': '[', '{': '}', '}': '{', '<': '>', '>': '<', '«': '»', '»': '«'}

// visualToLogical converts a line laid out left to right on the page into
// logical order when it holds right-to-left script: an RTL line is
// reversed except for its runs of left-to-right text and numbers, and RTL
// runs inside an LTR line are reversed.
func visualToLogical(s string) string {
	rs := []rune(s)
	rtl, ltr := 0, 0
	for _, r := range rs {
		if isRTL(r) {
			rtl++
		} else if unicode.IsLetter(r) {
			ltr++
		}
	}
	if rtl == 0 {
		return s
	}
	if rtl >= ltr {
		reverse(rs)
		mirrorAll(rs)
		reverseRuns(rs, isLTRStrong)
		return string(rs)
	}
	reverseRuns(rs, isRTL)
	return string(rs)
}

func reverse(rs []rune) {
	for i, j := 0, len(rs)-1; i < j; i, j = i+1, j-1 {
		rs[i], rs[j] = rs[j], rs[i]
	}
}

func mirrorAll(rs []rune) {
	for i, r := range rs {
		if m, ok := mirror[r]; ok {
			rs[i] = m
		}
	}
}

// reverseRuns reverses each maximal run that starts and ends with a rune
// matching strong, with only neutrals or strong runes between.
func reverseRuns(rs []rune, strong func(rune) bool) {
	opposite := func(r rune) bool {
		if strong(r) {
			return false
		}
		return isRTL(r) || isLTRStrong(r)
	}
	for i := 0; i < len(rs); {
		if !strong(rs[i]) {
			i++
			continue
		}
		j, last := i, i
		for j < len(rs) && !opposite(rs[j]) {
			if strong(rs[j]) {
				last = j
			}
			j++
		}
		run := rs[i : last+1]
		reverse(run)
		mirrorAll(run)
		i = last + 1
	}
}
