package semver

import (
	"fmt"
	"math"
	"regexp"
	"strconv"
	"strings"
	"unicode/utf8"
)

// maxErrInput is how much of a rejected input a SyntaxError keeps.
const maxErrInput = 64

// syntaxError returns a *SyntaxError for input s.
func syntaxError(s string, off int, msg string, err error) *SyntaxError {
	if len(s) > maxErrInput {
		s = s[:maxErrInput] + "..."
	}
	return &SyntaxError{Input: s, Offset: off, Msg: msg, Err: err}
}

// isBlank reports whether c is an ASCII blank: space, tab, line feed,
// vertical tab, form feed or carriage return.
func isBlank(c byte) bool {
	return c == ' ' || c == '\t' || c == '\n' || c == '\v' || c == '\f' || c == '\r'
}

// trimBlanks returns the bounds of s without leading and trailing blanks.
func trimBlanks(s string) (i, j int) {
	i, j = 0, len(s)
	for i < j && isBlank(s[i]) {
		i++
	}
	for j > i && isBlank(s[j-1]) {
		j--
	}
	return i, j
}

func isDigit(c byte) bool { return '0' <= c && c <= '9' }

// isIDChar reports whether c may appear in an identifier: [0-9A-Za-z-].
func isIDChar(c byte) bool {
	return isDigit(c) || 'a' <= c && c <= 'z' || 'A' <= c && c <= 'Z' || c == '-'
}

// allDigits reports whether s is non-empty and only ASCII digits.
func allDigits(s string) bool {
	if s == "" {
		return false
	}
	for i := 0; i < len(s); i++ {
		if !isDigit(s[i]) {
			return false
		}
	}
	return true
}

// validPreID reports whether id is a pre-release identifier (section 9).
func validPreID(id string) bool {
	if !validBuildID(id) {
		return false
	}
	return !(len(id) > 1 && id[0] == '0' && allDigits(id))
}

// validBuildID reports whether id is a build identifier (section 10).
func validBuildID(id string) bool {
	if id == "" {
		return false
	}
	for i := 0; i < len(id); i++ {
		if !isIDChar(id[i]) {
			return false
		}
	}
	return true
}

// splitIDs splits dot-separated identifiers; "" gives nil.
func splitIDs(s string) []string {
	if s == "" {
		return nil
	}
	return strings.Split(s, ".")
}

// quoteChar quotes the character at s[i] for a message.
func quoteChar(s string, i int) string {
	r, n := utf8.DecodeRuneInString(s[i:])
	if r == utf8.RuneError && n <= 1 {
		return strconv.Quote(s[i : i+1])
	}
	return strconv.Quote(string(r))
}

// parseVersion parses s in dialect d with a length limit.
func parseVersion(s string, d Dialect, maxLen int) (Version, error) {
	if len(s) > maxLen {
		return Version{}, syntaxError(s, maxLen, "longer than "+strconv.Itoa(maxLen)+" bytes", ErrTooLarge)
	}
	switch d {
	case Strict:
		return parseCore(s, 0, len(s), false)
	case NPM:
		i, j := trimBlanks(s)
		if i < j && s[i] == 'v' {
			i++
		}
		return parseCore(s, i, j, false)
	case NPMLoose:
		return parseLoose(s)
	case GoModule:
		if s == "" || s[0] != 'v' {
			return Version{}, syntaxError(s, 0, `missing "v" prefix`, ErrInvalid)
		}
		return parseCore(s, 1, len(s), true)
	}
	return Version{}, syntaxError(s, 0, "unknown dialect "+d.String(), ErrUnsupported)
}

var partNames = [3]string{"major", "minor", "patch"}

// parseCore parses s[i:j] as a strict version; offsets in errors are into
// s. With short, the GoModule shorthands vMAJOR and vMAJOR.MINOR are
// accepted.
func parseCore(s string, i, j int, short bool) (Version, error) {
	var nums [3]uint64
	for k := 0; k < 3; k++ {
		name := partNames[k]
		if k > 0 {
			if i == j && short {
				return Version{major: nums[0], minor: nums[1]}, nil
			}
			if i == j {
				return Version{}, syntaxError(s, i, "missing "+name+" version", ErrInvalid)
			}
			if s[i] != '.' {
				return Version{}, syntaxError(s, i, "unexpected "+quoteChar(s, i)+" after "+partNames[k-1]+" version", ErrInvalid)
			}
			i++
		}
		start := i
		for i < j && isDigit(s[i]) {
			i++
		}
		if i == start {
			if k == 0 && i == 0 && j > 0 && (s[0] == 'v' || s[0] == 'V') {
				return Version{}, syntaxError(s, 0, `unexpected "`+s[:1]+`" (a leading "v" needs the NPM, NPMLoose or GoModule dialect)`, ErrInvalid)
			}
			if i == j {
				return Version{}, syntaxError(s, i, "missing "+name+" version", ErrInvalid)
			}
			return Version{}, syntaxError(s, i, "unexpected "+quoteChar(s, i)+" in "+name+" version", ErrInvalid)
		}
		if s[start] == '0' && i-start > 1 {
			return Version{}, syntaxError(s, start, "leading zero in "+name+" version", ErrInvalid)
		}
		n, ok := parseUint(s[start:i])
		if !ok {
			return Version{}, syntaxError(s, start, name+" version overflows uint64", ErrOverflow)
		}
		nums[k] = n
	}
	v := Version{major: nums[0], minor: nums[1], patch: nums[2]}
	if i < j && s[i] == '-' {
		end, err := scanIDs(s, i+1, j, "pre-release")
		if err != nil {
			return Version{}, err
		}
		v.pre = s[i+1 : end]
		i = end
	}
	if i < j && s[i] == '+' {
		end, err := scanIDs(s, i+1, j, "build")
		if err != nil {
			return Version{}, err
		}
		v.build = s[i+1 : end]
		i = end
	}
	if i < j {
		return Version{}, syntaxError(s, i, "unexpected "+quoteChar(s, i)+" after version", ErrInvalid)
	}
	return v, nil
}

// scanIDs scans dot-separated identifiers of the given kind starting at
// s[i], up to j or the first byte that cannot continue them ('+' after a
// pre-release). It returns the end offset.
func scanIDs(s string, i, j int, kind string) (int, error) {
	for {
		start := i
		for i < j && isIDChar(s[i]) {
			i++
		}
		if i == start {
			if i < j && s[i] != '.' && s[i] != '+' {
				return 0, syntaxError(s, i, "invalid character "+quoteChar(s, i)+" in "+kind+" identifier", ErrInvalid)
			}
			return 0, syntaxError(s, i, "empty "+kind+" identifier", ErrInvalid)
		}
		if kind == "pre-release" && s[start] == '0' && i-start > 1 && allDigits(s[start:i]) {
			return 0, syntaxError(s, start, "leading zero in pre-release identifier", ErrInvalid)
		}
		if i < j && s[i] == '.' {
			i++
			continue
		}
		if i < j && !(kind == "pre-release" && s[i] == '+') {
			return 0, syntaxError(s, i, "invalid character "+quoteChar(s, i)+" in "+kind+" identifier", ErrInvalid)
		}
		return i, nil
	}
}

// parseUint parses decimal digits, which may have leading zeros, and
// reports false if the value does not fit in a uint64.
func parseUint(d string) (uint64, bool) {
	var n uint64
	for i := 0; i < len(d); i++ {
		c := uint64(d[i] - '0')
		if n > (math.MaxUint64-c)/10 {
			return 0, false
		}
		n = n*10 + c
	}
	return n, true
}

// stripZeros removes leading zeros from a digit string, keeping one "0".
func stripZeros(d string) string {
	for len(d) > 1 && d[0] == '0' {
		d = d[1:]
	}
	return d
}

// Loose versions follow node-semver's LOOSE expression exactly. Go's
// regexp package is linear in the input (RE2), so this has none of the
// backtracking cost the JavaScript expression has.
const (
	srcPreIDLoose = `(?:\d*[a-zA-Z-][a-zA-Z0-9-]*|\d+)`
	srcPreID      = `(?:\d*[a-zA-Z-][a-zA-Z0-9-]*|0|[1-9]\d*)`
	srcBuild      = `(?:\+([a-zA-Z0-9-]+(?:\.[a-zA-Z0-9-]+)*))`
	srcLoosePlain = `[v=\s]*(\d+)\.(\d+)\.(\d+)(?:-?(` + srcPreIDLoose + `(?:\.` + srcPreIDLoose + `)*))?` + srcBuild + `?`
)

var reLoose = regexp.MustCompile(`^` + srcLoosePlain + `$`)

// parseLoose parses s as node-semver does with {loose: true}.
func parseLoose(s string) (Version, error) {
	i, j := trimBlanks(s)
	t := s[i:j]
	if strings.IndexByte(t, '\v') >= 0 {
		// Go's \s lacks \v, JavaScript's has it.
		t = strings.ReplaceAll(t, "\v", " ")
	}
	m := reLoose.FindStringSubmatchIndex(t)
	if m == nil {
		return Version{}, syntaxError(s, i, "not a version in the npm-loose dialect", ErrInvalid)
	}
	var nums [3]uint64
	for k := 0; k < 3; k++ {
		d := t[m[2+2*k]:m[3+2*k]]
		n, ok := parseUint(d)
		if !ok {
			return Version{}, syntaxError(s, i+m[2+2*k], partNames[k]+" version overflows uint64", ErrOverflow)
		}
		nums[k] = n
	}
	v := Version{major: nums[0], minor: nums[1], patch: nums[2]}
	if m[8] >= 0 {
		ids := strings.Split(t[m[8]:m[9]], ".")
		for k, id := range ids {
			if allDigits(id) {
				ids[k] = stripZeros(id)
			}
		}
		v.pre = strings.Join(ids, ".")
	}
	if m[10] >= 0 {
		v.build = t[m[10]:m[11]]
	}
	return v, nil
}

// errorf returns a plain error wrapping a sentinel.
func errorf(sentinel error, format string, args ...any) error {
	return fmt.Errorf("semver: "+format+": %w", append(args, sentinel)...)
}
