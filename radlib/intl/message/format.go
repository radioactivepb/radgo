package message

import (
	"errors"
	"fmt"
	"math"
	"strconv"
	"strings"
	"sync"
	"time"

	"git.radon.win/radon/radgo/internal/intlplain"
	"git.radon.win/radon/radgo/radlib/internal/errs"
	"git.radon.win/radon/radgo/radlib/intl/datetime"
	"git.radon.win/radon/radgo/radlib/intl/locale"
	"git.radon.win/radon/radgo/radlib/intl/number"
	"git.radon.win/radon/radgo/radlib/intl/plural"
)

// Args are the values of a message's arguments by name. Numbered arguments
// ({0}, {1}) use the keys "0", "1"; Positional builds them.
type Args map[string]any

// Positional makes Args for patterns with numbered arguments.
func Positional(values ...any) Args {
	a := make(Args, len(values))
	for i, v := range values {
		a[strconv.Itoa(i)] = v
	}
	return a
}

// FormatError reports an argument that is missing or of the wrong kind,
// or whose style or skeleton cannot be used (then Err wraps
// ErrUnsupported).
type FormatError struct {
	Arg string
	Msg string
	Err error // the cause, if any; nil for a missing or mistyped argument
}

// Error implements error.
func (e *FormatError) Error() string {
	return "message: argument " + strconv.Quote(e.Arg) + ": " + e.Msg
}

// Unwrap returns Err.
func (e *FormatError) Unwrap() error { return e.Err }

// ErrUnsupported is wrapped by the *FormatError for a number or date
// style or skeleton this package does not support. It matches
// errors.ErrUnsupported.
var ErrUnsupported = errs.Unsupported("message: unsupported style")

// styleError is an unsupported style; its text is the detail alone,
// as FormatError.Msg already names the package and argument.
type styleError string

func (e styleError) Error() string { return string(e) }
func (e styleError) Unwrap() error { return ErrUnsupported }

func unsupportedf(format string, a ...any) error { return styleError(fmt.Sprintf(format, a...)) }

// maxCached bounds each of a Formatter's caches of number and date
// formatters (keyed by style, skeleton and zone); past it, formatters
// for new keys are made for each use and not kept.
const maxCached = 256

// Formatter formats messages for one locale. It is safe for concurrent use
// and caches the number and date formatters it creates (up to 256 of
// each). Format parses its pattern on every call; Parse a pattern once
// and use FormatMessage to format it many times.
type Formatter struct {
	tag     string
	lenient bool

	card, ord *plural.Rules

	mu    sync.Mutex
	nums  map[string]*number.Formatter
	dts   map[string]timeFormatter
	zones map[string]*time.Location // loaded IANA zones by name; nil = not loadable

	from sources
}

// sources make a Formatter's number and date formatters: all that New gives
// them, or fewer (see internal/intlplain).
type sources struct {
	number func(tag string, o number.Options) (*number.Formatter, error)
	date   func(tag, kind, style, zone string) (timeFormatter, error) // nil without dates
}

// timeFormatter is a *datetime.Formatter. Only newDate refers to those, so
// that the linker can leave package datetime out.
type timeFormatter interface{ Format(t time.Time) string }

// Options configure a Formatter. The zero value formats strictly.
type Options struct {
	// Lenient makes a missing or mistyped argument appear in the output
	// as {name} instead of being an error, as ICU does.
	Lenient bool
}

// New returns a Formatter for a BCP 47 locale such as "en-US" or "pt-BR".
// It takes its options by value, as the other intl packages' New do.
func New(tag string, o Options) (*Formatter, error) {
	return newFormatter(tag, o, sources{number.New, newDate})
}

func init() {
	intlplain.Message = func(tag string, opts any) (any, error) {
		plain := func(tag string, o number.Options) (*number.Formatter, error) {
			f, err := intlplain.Number(tag, o)
			if err != nil {
				return nil, err
			}
			return f.(*number.Formatter), nil
		}
		return newFormatter(tag, opts.(Options), sources{number: plain})
	}
}

func newFormatter(tag string, o Options, from sources) (*Formatter, error) {
	t, err := locale.Parse(tag)
	if err != nil {
		return nil, err
	}
	f := &Formatter{tag: t.String(), lenient: o.Lenient, from: from,
		nums: map[string]*number.Formatter{}, dts: map[string]timeFormatter{}, zones: map[string]*time.Location{}}
	f.card, f.ord = plural.Cardinal(f.tag), plural.Ordinal(f.tag)
	// Fail early on a locale the number data does not know.
	if _, err := f.numberFormatter(""); err != nil {
		return nil, err
	}
	return f, nil
}

// Locale returns the canonical locale the Formatter uses.
func (f *Formatter) Locale() string { return f.tag }

// Format parses and formats a pattern.
func (f *Formatter) Format(pattern string, args Args) (string, error) {
	m, err := Parse(pattern)
	if err != nil {
		return "", err
	}
	return f.FormatMessage(m, args)
}

// FormatMessage formats a parsed message.
func (f *Formatter) FormatMessage(m *Message, args Args) (string, error) {
	var b strings.Builder
	st := &state{f: f, args: args}
	if err := st.run(&b, m.nodes, nil); err != nil {
		return "", err
	}
	return b.String(), nil
}

type state struct {
	f    *Formatter
	args Args
}

func (f *Formatter) numberFormatter(style string) (*number.Formatter, error) {
	f.mu.Lock()
	defer f.mu.Unlock()
	if nf, ok := f.nums[style]; ok {
		return nf, nil
	}
	o, err := numberOptions(style)
	if err != nil {
		return nil, err
	}
	nf, err := f.from.number(f.tag, o)
	if err != nil {
		return nil, err
	}
	if len(f.nums) < maxCached {
		f.nums[style] = nf
	}
	return nf, nil
}

func (f *Formatter) dateFormatter(kind, style, zone string) (timeFormatter, error) {
	key := kind + "\x00" + style + "\x00" + zone
	f.mu.Lock()
	defer f.mu.Unlock()
	if df, ok := f.dts[key]; ok {
		return df, nil
	}
	if f.from.date == nil {
		return nil, errors.New("no dates and times here")
	}
	df, err := f.from.date(f.tag, kind, style, zone)
	if err != nil {
		return nil, err
	}
	if len(f.dts) < maxCached {
		f.dts[key] = df
	}
	return df, nil
}

func newDate(tag, kind, style, zone string) (timeFormatter, error) {
	var o datetime.Options
	if kind == "datetime" {
		o = datetime.Options{DateStyle: "short", TimeStyle: "short"}
	} else {
		var err error
		if o, err = dateOptions(kind, style); err != nil {
			return nil, err
		}
		if kind == "time" && o.TimeStyle == "" {
			o.Defaults = "time"
		}
	}
	o.TimeZone = zone
	df, err := datetime.New(tag, o)
	if err != nil {
		return nil, err
	}
	return df, nil
}

// pound is what # stands for inside a plural.
type pound struct{ value decimal }

func (s *state) run(b *strings.Builder, nodes []node, p *pound) error {
	for _, n := range nodes {
		switch n := n.(type) {
		case textNode:
			b.WriteString(string(n))
		case poundNode:
			if p == nil {
				b.WriteByte('#')
				continue
			}
			nf, err := s.f.numberFormatter("")
			if err != nil {
				return err
			}
			out, err := nf.FormatString(p.value.String())
			if err != nil {
				return err
			}
			b.WriteString(out)
		case *argNode:
			if err := s.arg(b, n); err != nil {
				return err
			}
		case *selectNode:
			if err := s.selectArg(b, n); err != nil {
				return err
			}
		case *pluralNode:
			if err := s.pluralArg(b, n); err != nil {
				return err
			}
		}
	}
	return nil
}

// missing handles an absent argument or one of the wrong kind.
func (s *state) missing(b *strings.Builder, name, msg string) error {
	if s.f.lenient {
		b.WriteString("{" + name + "}")
		return nil
	}
	return &FormatError{Arg: name, Msg: msg}
}

func (s *state) lookup(name string) (any, bool) {
	v, ok := s.args[name]
	if ok && v == nil {
		return nil, false
	}
	return v, ok
}

func (s *state) arg(b *strings.Builder, n *argNode) error {
	v, ok := s.lookup(n.name)
	if !ok {
		return s.missing(b, n.name, "no value")
	}
	switch n.kind {
	case "number":
		return s.formatNumber(b, n, v, n.style)
	case "date", "time":
		return s.formatDate(b, n, v, n.kind, n.style)
	}
	// A plain {name}: numbers and times in the locale's default style.
	switch x := v.(type) {
	case string:
		b.WriteString(x)
		return nil
	case time.Time:
		return s.formatDate(b, n, v, "datetime", "")
	case bool:
		b.WriteString(strconv.FormatBool(x))
		return nil
	case error:
		b.WriteString(x.Error())
		return nil
	}
	if _, _, ok := toDecimal(v); ok {
		return s.formatNumber(b, n, v, "")
	}
	if f, ok := v.(float64); ok { // NaN or an infinity
		return s.formatNumber(b, n, f, "")
	}
	if f, ok := v.(float32); ok {
		return s.formatNumber(b, n, float64(f), "")
	}
	if st, ok := v.(fmt.Stringer); ok {
		b.WriteString(st.String())
		return nil
	}
	fmt.Fprint(b, v)
	return nil
}

func (s *state) formatNumber(b *strings.Builder, n *argNode, v any, style string) error {
	nf, err := s.f.numberFormatter(style)
	if err != nil {
		return &FormatError{Arg: n.name, Msg: err.Error(), Err: err}
	}
	d, special, ok := toDecimal(v)
	if !ok {
		if special != "" {
			f := map[string]float64{"nan": math.NaN(), "inf": math.Inf(1), "-inf": math.Inf(-1)}[special]
			b.WriteString(nf.Format(f))
			return nil
		}
		return s.missing(b, n.name, fmt.Sprintf("%T is not a number", v))
	}
	out, err := nf.FormatString(d.String())
	if err != nil {
		return &FormatError{Arg: n.name, Msg: err.Error(), Err: err}
	}
	b.WriteString(out)
	return nil
}

// zoneFor returns the intl/datetime TimeZone that formats t in t's own
// zone: "" for time.Local, the Location's name when it is an IANA zone
// that has t's offset at t, and otherwise t's UTC offset as "+hh:mm"
// (fixed zones such as those time.Parse makes for "-07:00", or a
// time.FixedZone with a name like "CEST").
func (f *Formatter) zoneFor(t time.Time) string {
	loc := t.Location()
	if loc == time.Local {
		return ""
	}
	if loc == time.UTC {
		return "UTC"
	}
	name := loc.String()
	_, off := t.Zone()
	if name != "" && name != "Local" && name[0] != '+' && name[0] != '-' {
		f.mu.Lock()
		l, seen := f.zones[name]
		f.mu.Unlock()
		if !seen {
			l, _ = time.LoadLocation(name)
			f.mu.Lock()
			if len(f.zones) < maxCached {
				f.zones[name] = l
			}
			f.mu.Unlock()
		}
		if l != nil {
			if _, o := t.In(l).Zone(); o == off {
				return name
			}
		}
	}
	sign := byte('+')
	if off < 0 {
		sign, off = '-', -off
	}
	off /= 60 // intl/datetime offsets have no seconds
	return fmt.Sprintf("%c%02d:%02d", sign, off/60, off%60)
}

func (s *state) formatDate(b *strings.Builder, n *argNode, v any, kind, style string) error {
	t, ok := v.(time.Time)
	if !ok {
		if p, isPtr := v.(*time.Time); isPtr && p != nil {
			t, ok = *p, true
		}
	}
	if !ok {
		return s.missing(b, n.name, fmt.Sprintf("%T is not a time", v))
	}
	zone := s.f.zoneFor(t)
	df, err := s.f.dateFormatter(kind, style, zone)
	if err != nil {
		return &FormatError{Arg: n.name, Msg: err.Error(), Err: err}
	}
	b.WriteString(df.Format(t))
	return nil
}

func (s *state) selectArg(b *strings.Builder, n *selectNode) error {
	v, ok := s.lookup(n.name)
	if !ok {
		return s.missing(b, n.name, "no value")
	}
	var key string
	switch x := v.(type) {
	case string:
		key = x
	case bool:
		key = strconv.FormatBool(x)
	case fmt.Stringer:
		key = x.String()
	default:
		if d, _, ok := toDecimal(v); ok {
			key = d.String()
		} else {
			return s.missing(b, n.name, fmt.Sprintf("%T cannot select", v))
		}
	}
	for _, c := range n.cases {
		if c.key == key {
			return s.run(b, c.msg, nil)
		}
	}
	return s.run(b, n.other, nil)
}

func (s *state) pluralArg(b *strings.Builder, n *pluralNode) error {
	v, ok := s.lookup(n.name)
	if !ok {
		return s.missing(b, n.name, "no value")
	}
	d, special, ok := toDecimal(v)
	if !ok {
		if special != "" { // NaN and infinities select other
			return s.run(b, n.other, nil)
		}
		return s.missing(b, n.name, fmt.Sprintf("%T is not a number", v))
	}
	// An explicit =N matches the number itself, before the offset.
	for _, c := range n.explicit {
		if e, ok := parseDecimal(c.num); ok && e.cmp(d) == 0 {
			return s.run(b, c.msg, &pound{d.sub(n.offset)})
		}
	}
	rest := d.sub(n.offset)
	rules := s.f.card
	if n.ordinal {
		rules = s.f.ord
	}
	cat := rules.SelectString(rest.String())
	for _, c := range n.keywords {
		if c.key == cat.String() {
			return s.run(b, c.msg, &pound{rest})
		}
	}
	return s.run(b, n.other, &pound{rest})
}
