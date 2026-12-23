package logging

import (
	"context"
	"encoding"
	"fmt"
	"io"
	"log/slog"
	"os"
	"reflect"
	"runtime"
	"slices"
	"strconv"
	"sync"
	"time"
	"unicode"
	"unicode/utf8"

	"git.radon.win/radon/radgo/radlib/sys/term"
)

// DefaultTimeFormat is the time layout of a TerminalHandler when
// TerminalOptions.TimeFormat is "": the time of day to the millisecond.
const DefaultTimeFormat = "15:04:05.000"

// ColorMode says when a TerminalHandler writes colour.
type ColorMode int

// Colour modes.
const (
	// ColorAuto writes colour when the writer is an *os.File that
	// term.DetectColor finds takes it (a terminal, NO_COLOR not set).
	ColorAuto ColorMode = iota
	// ColorNever writes plain text.
	ColorNever
	// ColorAlways writes colour whatever the writer, as for a
	// --color=always flag.
	ColorAlways
)

// TerminalOptions configure NewTerminalHandler. A nil *TerminalOptions,
// and every zero field, means the default.
type TerminalOptions struct {
	// Level is the lowest level written. nil means slog.LevelInfo.
	Level slog.Leveler

	// Color says when to write colour; the default is ColorAuto.
	Color ColorMode

	// TimeFormat is the time.Time layout of each line's time.
	// "" means DefaultTimeFormat. Records with a zero time have none.
	TimeFormat string

	// OmitTime leaves the time off every line.
	OmitTime bool

	// AddSource adds the caller's file:line, as slog.HandlerOptions does.
	AddSource bool
}

// TerminalHandler is a slog.Handler that writes one readable line per
// record, for a person at a terminal:
//
//	15:04:05.000 INFO  message key=value group.key="two words"
//
// Keys and string values are quoted when they are empty or hold spaces,
// quotes, '=', backslashes or control characters; control characters are always
// escaped, and in the message a backslash is doubled. A nil pointer whose
// method panics is written as <nil>, as log/slog does. Each record
// is one Write to the writer, and handlers made from one another by
// WithAttrs and WithGroup share a mutex around it, so they are safe for
// concurrent use.
type TerminalHandler struct {
	w     io.Writer
	mu    *sync.Mutex
	opt   TerminalOptions
	color bool
	pre   []byte // attrs from WithAttrs, formatted, each with a leading space
	group string // groups from WithGroup, each followed by "."
}

// NewTerminalHandler returns a TerminalHandler writing to w (usually
// os.Stderr).
//
// With ColorAuto and w an *os.File that is a terminal, it turns on
// escape-sequence processing in the Windows console (term.EnableVT)
// before asking term.DetectColor.
func NewTerminalHandler(w io.Writer, opt *TerminalOptions) *TerminalHandler {
	h := &TerminalHandler{w: w, mu: new(sync.Mutex)}
	if opt != nil {
		h.opt = *opt
	}
	if h.opt.Level == nil {
		h.opt.Level = slog.LevelInfo
	}
	if h.opt.TimeFormat == "" {
		h.opt.TimeFormat = DefaultTimeFormat
	}
	switch h.opt.Color {
	case ColorAlways:
		h.color = true
	case ColorAuto:
		if f, ok := w.(*os.File); ok {
			if term.IsTerminal(f) {
				term.EnableVT(f) // no-op except on Windows
			}
			h.color = term.DetectColor(f) >= term.Color16
		}
	}
	return h
}

// Enabled reports whether level is at or above TerminalOptions.Level.
func (h *TerminalHandler) Enabled(_ context.Context, level slog.Level) bool {
	return level >= h.opt.Level.Level()
}

// SGR sequences used.
const (
	sgrReset  = "\x1b[0m"
	sgrFaint  = "\x1b[2m"
	sgrRed    = "\x1b[31m"
	sgrGreen  = "\x1b[32m"
	sgrYellow = "\x1b[33m"
	sgrBlue   = "\x1b[34m"
	sgrBold   = "\x1b[1m"
)

// Handle writes r as one line.
func (h *TerminalHandler) Handle(_ context.Context, r slog.Record) error {
	b := make([]byte, 0, 256)
	if !h.opt.OmitTime && !r.Time.IsZero() {
		b = h.paint(b, sgrFaint, r.Time.AppendFormat(nil, h.opt.TimeFormat))
		b = append(b, ' ')
	}
	b = h.level(b, r.Level)
	b = append(b, ' ')
	if h.opt.AddSource && r.PC != 0 {
		fs := runtime.CallersFrames([]uintptr{r.PC})
		f, _ := fs.Next()
		if f.File != "" {
			src := escape(nil, f.File+":"+strconv.Itoa(f.Line), false)
			b = h.paint(b, sgrFaint, src)
			b = append(b, ' ')
		}
	}
	if h.color && r.Level >= slog.LevelError {
		b = append(b, sgrBold...)
		b = escape(b, r.Message, true)
		b = append(b, sgrReset...)
	} else {
		b = escape(b, r.Message, true)
	}
	b = append(b, h.pre...)
	r.Attrs(func(a slog.Attr) bool {
		b = h.attr(b, h.group, a)
		return true
	})
	b = append(b, '\n')
	h.mu.Lock()
	defer h.mu.Unlock()
	_, err := h.w.Write(b)
	return err
}

// level appends the level name padded to 5 columns, coloured.
func (h *TerminalHandler) level(b []byte, l slog.Level) []byte {
	name := l.String()
	sgr := sgrRed
	switch {
	case l < slog.LevelInfo:
		sgr = sgrBlue
	case l < slog.LevelWarn:
		sgr = sgrGreen
	case l < slog.LevelError:
		sgr = sgrYellow
	}
	b = h.paint(b, sgr, []byte(name))
	for i := len(name); i < 5; i++ {
		b = append(b, ' ')
	}
	return b
}

func (h *TerminalHandler) paint(b []byte, sgr string, s []byte) []byte {
	if !h.color {
		return append(b, s...)
	}
	b = append(b, sgr...)
	b = append(b, s...)
	return append(b, sgrReset...)
}

// attr appends " prefix.key=value" for a, or each attr of a group.
func (h *TerminalHandler) attr(b []byte, prefix string, a slog.Attr) []byte {
	a.Value = a.Value.Resolve()
	if a.Equal(slog.Attr{}) {
		return b
	}
	if a.Value.Kind() == slog.KindGroup {
		attrs := a.Value.Group()
		if len(attrs) == 0 {
			return b
		}
		if a.Key != "" {
			prefix += a.Key + "."
		}
		for _, ga := range attrs {
			b = h.attr(b, prefix, ga)
		}
		return b
	}
	b = append(b, ' ')
	key := quote(nil, prefix+a.Key)
	if h.color {
		b = append(b, sgrFaint...)
		b = append(b, key...)
		b = append(b, '=')
		b = append(b, sgrReset...)
	} else {
		b = append(b, key...)
		b = append(b, '=')
	}
	isErr := false
	if a.Value.Kind() == slog.KindAny {
		_, isErr = a.Value.Any().(error)
	}
	v := value(nil, a.Value)
	if isErr {
		return h.paint(b, sgrRed, v)
	}
	return append(b, v...)
}

// value appends v's text, quoted where needed.
func value(b []byte, v slog.Value) []byte {
	switch v.Kind() {
	case slog.KindString:
		return quote(b, v.String())
	case slog.KindInt64:
		return strconv.AppendInt(b, v.Int64(), 10)
	case slog.KindUint64:
		return strconv.AppendUint(b, v.Uint64(), 10)
	case slog.KindFloat64:
		return strconv.AppendFloat(b, v.Float64(), 'g', -1, 64)
	case slog.KindBool:
		return strconv.AppendBool(b, v.Bool())
	case slog.KindDuration:
		return append(b, v.Duration().String()...)
	case slog.KindTime:
		return quote(b, v.Time().Format(time.RFC3339Nano))
	}
	return anyValue(b, v.Any())
}

// anyValue appends x's text. A nil pointer whose Error, MarshalText or
// String method panics is written as <nil>, as log/slog does.
func anyValue(b []byte, x any) (out []byte) {
	defer func() {
		if r := recover(); r != nil {
			if rv := reflect.ValueOf(x); rv.Kind() == reflect.Pointer && rv.IsNil() {
				out = append(b, "<nil>"...)
				return
			}
			panic(r)
		}
	}()
	switch x := x.(type) {
	case nil:
		return append(b, "<nil>"...)
	case error:
		return quote(b, x.Error())
	case encoding.TextMarshaler:
		t, err := x.MarshalText()
		if err != nil {
			return quote(b, "!ERROR:"+err.Error())
		}
		return quote(b, string(t))
	case []byte:
		return quote(b, string(x))
	default:
		return quote(b, fmt.Sprint(x))
	}
}

// quote appends s, in Go quotes if it is empty or holds a space, '"',
// '=', a control character or invalid UTF-8.
func quote(b []byte, s string) []byte {
	if s == "" || needsQuote(s) {
		return strconv.AppendQuote(b, s)
	}
	return append(b, s...)
}

func needsQuote(s string) bool {
	for i, r := range s {
		if r == utf8.RuneError {
			if _, n := utf8.DecodeRuneInString(s[i:]); n == 1 {
				return true
			}
		}
		if r == ' ' || r == '"' || r == '=' || r == '\\' || !unicode.IsPrint(r) {
			return true
		}
	}
	return false
}

// escape appends s with control characters, other unprintable runes and
// invalid UTF-8 written as Go escapes, and nothing else changed except,
// when backslash is set, each backslash doubled so that a literal \x1b stays
// distinct from an escaped ESC. (Source paths keep theirs: Windows paths.)
func escape(b []byte, s string, backslash bool) []byte {
	for i := 0; i < len(s); {
		r, n := utf8.DecodeRuneInString(s[i:])
		switch {
		case r == utf8.RuneError && n == 1:
			b = append(b, `\x`...)
			b = append(b, "0123456789abcdef"[s[i]>>4], "0123456789abcdef"[s[i]&15])
		case r == '\\' && backslash:
			b = append(b, `\\`...)
		case r == ' ' || unicode.IsPrint(r):
			b = append(b, s[i:i+n]...)
		default:
			q := strconv.QuoteRune(r)
			b = append(b, q[1:len(q)-1]...)
		}
		i += n
	}
	return b
}

// WithAttrs returns a handler that adds attrs to every record.
func (h *TerminalHandler) WithAttrs(attrs []slog.Attr) slog.Handler {
	if len(attrs) == 0 {
		return h
	}
	h2 := *h
	h2.pre = slices.Clip(h.pre)
	for _, a := range attrs {
		h2.pre = h2.attr(h2.pre, h.group, a)
	}
	return &h2
}

// WithGroup returns a handler that puts later attrs in the group name,
// written as name.key.
func (h *TerminalHandler) WithGroup(name string) slog.Handler {
	if name == "" {
		return h
	}
	h2 := *h
	h2.group += name + "."
	return &h2
}
