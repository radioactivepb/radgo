package ics

import (
	"bufio"
	"bytes"
	"fmt"
	"io"
	"strings"
	"unicode/utf8"
)

const (
	// DefaultMaxLineLength is the longest logical (unfolded) line, in
	// bytes. Calendars with inline attachments are the reason it is not
	// smaller.
	DefaultMaxLineLength = 8 << 20
	// DefaultMaxSize is the most bytes of unfolded lines one top-level
	// component (one VCALENDAR) may hold.
	DefaultMaxSize = 32 << 20
	// DefaultMaxProperties is the most properties one top-level
	// component may hold, nested components included.
	DefaultMaxProperties = 100000
	// DefaultMaxParams is the most parameters one top-level component may
	// hold, all properties together.
	DefaultMaxParams = 100000
	// DefaultMaxComponents is the most components one top-level
	// component may hold, itself included.
	DefaultMaxComponents = 100000
	// DefaultMaxDepth is how many components may be open at once,
	// counting the outer one (a VCALENDAR with a VEVENT with a VALARM is
	// 3).
	DefaultMaxDepth = 8
	// DefaultMaxCalendars is the most top-level components Parse returns.
	DefaultMaxCalendars = 10000
)

// Options sets the decoder's limits. The zero value, and a nil
// *Options, mean the defaults; a negative value means no limit.
type Options struct {
	// MaxLineLength is the longest logical line in bytes, measured after
	// unfolding. Zero means DefaultMaxLineLength.
	MaxLineLength int
	// MaxSize is the most bytes of unfolded lines in one top-level
	// component. Zero means DefaultMaxSize.
	MaxSize int
	// MaxProperties is the most properties in one top-level component.
	// Zero means DefaultMaxProperties.
	MaxProperties int
	// MaxParams is the most parameters in one top-level component; each
	// name=value field counts once, and so does each value after the first
	// in a comma-separated list. Zero means DefaultMaxParams.
	MaxParams int
	// MaxComponents is the most components in one top-level component.
	// Zero means DefaultMaxComponents.
	MaxComponents int
	// MaxDepth is the most components open at once. Zero means
	// DefaultMaxDepth.
	MaxDepth int
	// MaxCalendars is the most top-level components Parse returns. Zero
	// means DefaultMaxCalendars.
	MaxCalendars int
}

func (o *Options) limits() Options {
	var l Options
	if o != nil {
		l = *o
	}
	set := func(v *int, def int) {
		switch {
		case *v == 0:
			*v = def
		case *v < 0:
			*v = -1
		}
	}
	set(&l.MaxLineLength, DefaultMaxLineLength)
	set(&l.MaxSize, DefaultMaxSize)
	set(&l.MaxProperties, DefaultMaxProperties)
	set(&l.MaxParams, DefaultMaxParams)
	set(&l.MaxComponents, DefaultMaxComponents)
	set(&l.MaxDepth, DefaultMaxDepth)
	set(&l.MaxCalendars, DefaultMaxCalendars)
	return l
}

// over reports whether n is over the limit max, where -1 is no limit.
func over(n, max int) bool { return max >= 0 && n > max }

// Parse reads every top-level component (normally VCALENDAR) in b. It
// stops at the first error and returns it with no components. It does
// not retain b.
func Parse(b []byte, opt *Options) ([]*Component, error) {
	l := opt.limits()
	d := NewDecoder(bytes.NewReader(b), opt)
	var out []*Component
	for {
		c, err := d.Decode()
		if err == io.EOF {
			return out, nil
		}
		if err != nil {
			return nil, err
		}
		if over(len(out)+1, l.MaxCalendars) {
			return nil, fmt.Errorf("ics: more than %d calendars: %w", l.MaxCalendars, ErrTooLarge)
		}
		out = append(out, c)
	}
}

// A Decoder reads top-level components one at a time from a stream, such
// as a file of several calendars. Use it from one goroutine.
type Decoder struct {
	r    *bufio.Reader
	lim  Options
	line int   // physical lines read
	err  error // sticky error (I/O or ErrTooLarge)
	rerr error // a read error met while looking ahead, not yet returned
}

// NewDecoder returns a Decoder reading from r with the limits in opt
// (nil means the defaults). It reads ahead, buffering up to one line.
func NewDecoder(r io.Reader, opt *Options) *Decoder {
	return &Decoder{r: bufio.NewReader(r), lim: opt.limits()}
}

// Decode returns the next top-level component with everything nested in
// it, or io.EOF when there are no more. Lines outside a BEGIN/END pair
// are ignored.
//
// A malformed component returns a *SyntaxError; the rest of it is
// skipped and Decode may be called again for the next one. Going over a
// limit returns an error wrapping ErrTooLarge, and read errors are
// returned as they are; after either, every call returns the same error.
func (d *Decoder) Decode() (*Component, error) {
	if d.err != nil {
		return nil, d.err
	}
	var (
		top, stack         = (*Component)(nil), []*Component(nil)
		synErr             *SyntaxError
		size, nprop, nparm int
		ncomp              int
	)
	for {
		s, ln, err := d.logical()
		if err == io.EOF {
			if top == nil {
				return nil, io.EOF
			}
			if synErr != nil {
				return nil, synErr
			}
			return nil, &SyntaxError{Line: d.line, Msg: "missing END:" + stack[len(stack)-1].Name}
		}
		if err != nil {
			return nil, d.fail(err)
		}
		name, val, isBE := beginEnd(s)
		if top == nil {
			if isBE && name == "BEGIN" {
				if !validName(val) {
					synErr = &SyntaxError{Line: ln, Msg: "bad component name " + quote(val)}
				}
				top = &Component{Name: strings.ToUpper(val)}
				stack = []*Component{top}
				ncomp = 1
			}
			continue
		}
		size += len(s)
		if over(size, d.lim.MaxSize) {
			return nil, d.fail(fmt.Errorf("ics: line %d: component larger than %d bytes: %w", ln, d.lim.MaxSize, ErrTooLarge))
		}
		if isBE && name == "BEGIN" {
			ncomp++
			if over(ncomp, d.lim.MaxComponents) {
				return nil, d.fail(fmt.Errorf("ics: line %d: more than %d components: %w", ln, d.lim.MaxComponents, ErrTooLarge))
			}
			if over(len(stack)+1, d.lim.MaxDepth) {
				return nil, d.fail(fmt.Errorf("ics: line %d: components nested more than %d deep: %w", ln, d.lim.MaxDepth, ErrTooLarge))
			}
			c := &Component{Name: strings.ToUpper(val)}
			if !validName(val) && synErr == nil {
				synErr = &SyntaxError{Line: ln, Msg: "bad component name " + quote(val)}
			}
			if synErr == nil {
				parent := stack[len(stack)-1]
				parent.Components = append(parent.Components, c)
			}
			stack = append(stack, c)
			continue
		}
		if isBE && name == "END" {
			cur := stack[len(stack)-1]
			if !strings.EqualFold(val, cur.Name) && synErr == nil {
				synErr = &SyntaxError{Line: ln, Msg: "END:" + truncate(val) + " does not match BEGIN:" + cur.Name}
			}
			stack = stack[:len(stack)-1]
			if len(stack) == 0 {
				if synErr != nil {
					return nil, synErr
				}
				return top, nil
			}
			continue
		}
		if synErr != nil {
			continue // skipping to the end of the broken component
		}
		nprop++
		if over(nprop, d.lim.MaxProperties) {
			return nil, d.fail(fmt.Errorf("ics: line %d: more than %d properties: %w", ln, d.lim.MaxProperties, ErrTooLarge))
		}
		left := -1
		if d.lim.MaxParams >= 0 {
			left = d.lim.MaxParams - nparm
		}
		p, msg, n := parseLine(s, left)
		if over(n, left) {
			return nil, d.fail(fmt.Errorf("ics: line %d: more than %d parameters: %w", ln, d.lim.MaxParams, ErrTooLarge))
		}
		nparm += n
		if p == nil {
			synErr = &SyntaxError{Line: ln, Msg: msg}
			continue
		}
		cur := stack[len(stack)-1]
		cur.Properties = append(cur.Properties, p)
	}
}

func (d *Decoder) fail(err error) error {
	d.err = err
	return err
}

// beginEnd recognises "BEGIN:x" and "END:x" lines.
func beginEnd(s string) (name, val string, ok bool) {
	i := strings.IndexByte(s, ':')
	if i < 0 {
		return "", "", false
	}
	switch {
	case strings.EqualFold(strings.TrimSpace(s[:i]), "BEGIN"):
		name = "BEGIN"
	case strings.EqualFold(strings.TrimSpace(s[:i]), "END"):
		name = "END"
	default:
		return "", "", false
	}
	return name, strings.TrimSpace(s[i+1:]), true
}

// physical reads one physical line without its line ending.
func (d *Decoder) physical() ([]byte, error) {
	if d.rerr != nil {
		return nil, d.rerr
	}
	var line []byte
	for {
		chunk, err := d.r.ReadSlice('\n')
		// Subtract rather than add, so a limit near MaxInt cannot wrap.
		if over(len(line)+len(chunk)-2, d.lim.MaxLineLength) {
			return nil, fmt.Errorf("ics: line %d: longer than %d bytes: %w", d.line+1, d.lim.MaxLineLength, ErrTooLarge)
		}
		line = append(line, chunk...)
		if err == bufio.ErrBufferFull {
			continue
		}
		if err == io.EOF {
			if len(line) == 0 {
				return nil, io.EOF
			}
			break
		}
		if err != nil {
			return nil, err
		}
		break
	}
	d.line++
	line = bytes.TrimSuffix(line, []byte("\n"))
	line = bytes.TrimSuffix(line, []byte("\r"))
	if d.line == 1 {
		line = bytes.TrimPrefix(line, []byte("\xef\xbb\xbf"))
	}
	return line, nil
}

// logical reads one unfolded line and the number of its first physical
// line. A physical line starting with a space or tab continues the
// previous one; that character is removed. Empty lines are skipped.
func (d *Decoder) logical() (string, int, error) {
	for {
		first, err := d.physical()
		if err != nil {
			return "", 0, err
		}
		ln := d.line
		if len(first) == 0 {
			continue
		}
		line := first
		for {
			next, err := d.r.Peek(1)
			if err != nil && err != io.EOF {
				// bufio hands a read error over once: keep it for the
				// next call, after this line.
				d.rerr = err
			}
			if err != nil || (next[0] != ' ' && next[0] != '\t') {
				break
			}
			cont, err := d.physical()
			if err != nil {
				return "", 0, err
			}
			if over(len(line)+len(cont)-1, d.lim.MaxLineLength) {
				return "", 0, fmt.Errorf("ics: line %d: unfolded line longer than %d bytes: %w", ln, d.lim.MaxLineLength, ErrTooLarge)
			}
			line = append(line, cont[1:]...) // physical returns a fresh slice, so this never writes into the reader's buffer
		}
		if strings.TrimSpace(string(line)) == "" {
			continue
		}
		return string(line), ln, nil
	}
}

// parseLine parses a content line. n is the number of parameters seen;
// when it passes maxParams (>= 0) parsing stops with p == nil and msg == "".
func parseLine(s string, maxParams int) (p *Property, msg string, n int) {
	colon := indexOutsideQuotes(s, ':')
	if colon < 0 {
		return nil, "no colon in content line", 0
	}
	head, val := s[:colon], s[colon+1:]
	rawName, rest, more := cutQuoted(head, ';')
	name := strings.TrimSpace(rawName)
	if !validName(name) {
		return nil, "bad property name " + quote(rawName), 0
	}
	p = &Property{Name: strings.ToUpper(name)}
	for more {
		var f string
		f, rest, more = cutQuoted(rest, ';')
		if strings.TrimSpace(f) == "" {
			continue
		}
		if n == maxParams {
			return nil, "", n + 1
		}
		n++
		k, v, ok := strings.Cut(f, "=")
		k = strings.ToUpper(strings.TrimSpace(k))
		if !ok || !validName(k) {
			return nil, "bad parameter " + quote(f), n
		}
		for first, more2 := true, true; more2; first = false {
			if !first {
				// Every extra value of a list counts as a parameter, or a
				// line of commas would allocate a string header per byte.
				n++
				if maxParams >= 0 && n > maxParams {
					return nil, "", n
				}
			}
			var one string
			one, v, more2 = cutQuoted(v, ',')
			one = strings.TrimSpace(one)
			if len(one) >= 2 && one[0] == '"' && one[len(one)-1] == '"' {
				one = one[1 : len(one)-1]
			}
			if p.Params == nil {
				p.Params = Params{}
			}
			p.Params[k] = append(p.Params[k], caretDecode(one))
		}
	}
	if utf8.ValidString(val) {
		p.Value = val
	} else {
		p.Value = strings.ToValidUTF8(val, "�")
	}
	return p, "", n
}

func indexOutsideQuotes(s string, sep byte) int {
	inQ := false
	for i := 0; i < len(s); i++ {
		switch s[i] {
		case '"':
			inQ = !inQ
		case sep:
			if !inQ {
				return i
			}
		}
	}
	return -1
}

// cutQuoted cuts s at the first sep outside double quotes.
func cutQuoted(s string, sep byte) (before, after string, found bool) {
	if i := indexOutsideQuotes(s, sep); i >= 0 {
		return s[:i], s[i+1:], true
	}
	return s, "", false
}

// caretDecode undoes RFC 6868 escapes: ^n, ^N, ^' and ^^.
func caretDecode(s string) string {
	if strings.IndexByte(s, '^') < 0 {
		return s
	}
	var b strings.Builder
	for i := 0; i < len(s); i++ {
		if s[i] == '^' && i+1 < len(s) {
			switch s[i+1] {
			case 'n', 'N':
				b.WriteByte('\n')
				i++
				continue
			case '\'':
				b.WriteByte('"')
				i++
				continue
			case '^':
				b.WriteByte('^')
				i++
				continue
			}
		}
		b.WriteByte(s[i])
	}
	return b.String()
}
