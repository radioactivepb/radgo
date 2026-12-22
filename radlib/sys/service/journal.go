package service

import (
	"context"
	"encoding/binary"
	"fmt"
	"log/slog"
	"reflect"
	"runtime"
	"sort"
	"strconv"
	"strings"
	"time"
)

// journalHandler is a slog.Handler that formats records in the journald
// native protocol and gives each entry to send.
type journalHandler struct {
	send     func([]byte) error
	level    slog.Leveler
	ident    string
	maxEntry int
	prefix   string         // group prefix, e.g. "MYAPP_"
	attrs    []journalField // from WithAttrs
}

type journalField struct{ name, value string }

func newJournalHandler(ident string, level slog.Leveler, send func([]byte) error) *journalHandler {
	return &journalHandler{send: send, level: level, ident: ident, maxEntry: DefaultMaxLogEntry}
}

func (h *journalHandler) Enabled(_ context.Context, l slog.Level) bool {
	return l >= h.level.Level()
}

func (h *journalHandler) WithAttrs(as []slog.Attr) slog.Handler {
	if len(as) == 0 {
		return h
	}
	h2 := *h
	h2.attrs = append([]journalField(nil), h.attrs...)
	for _, a := range as {
		h2.attrs = appendAttr(h2.attrs, h.prefix, a)
	}
	return &h2
}

func (h *journalHandler) WithGroup(name string) slog.Handler {
	if name == "" {
		return h
	}
	h2 := *h
	h2.prefix = h.prefix + name + "_"
	return &h2
}

func (h *journalHandler) Handle(_ context.Context, r slog.Record) error {
	fields := make([]journalField, 0, 6+len(h.attrs)+r.NumAttrs())
	fields = append(fields,
		journalField{"PRIORITY", strconv.Itoa(journalPriority(r.Level))},
		journalField{"SYSLOG_IDENTIFIER", h.ident},
	)
	if r.PC != 0 {
		f, _ := runtime.CallersFrames([]uintptr{r.PC}).Next()
		if f.File != "" {
			fields = append(fields,
				journalField{"CODE_FILE", f.File},
				journalField{"CODE_LINE", strconv.Itoa(f.Line)},
				journalField{"CODE_FUNC", f.Function})
		}
	}
	fields = append(fields, h.attrs...)
	r.Attrs(func(a slog.Attr) bool {
		fields = appendAttr(fields, h.prefix, a)
		return true
	})
	return h.send(encodeJournal(r.Message, fields, h.maxEntry))
}

// journalPriority maps a slog level to a syslog priority.
func journalPriority(l slog.Level) int {
	switch {
	case l >= slog.LevelError+4:
		return 2 // crit
	case l >= slog.LevelError:
		return 3 // err
	case l >= slog.LevelWarn:
		return 4 // warning
	case l >= slog.LevelInfo+2:
		return 5 // notice
	case l >= slog.LevelInfo:
		return 6 // info
	}
	return 7 // debug
}

// appendAttr flattens a into fields under prefix.
func appendAttr(fields []journalField, prefix string, a slog.Attr) []journalField {
	v := a.Value.Resolve()
	if v.Kind() == slog.KindGroup {
		g := v.Group()
		if len(g) == 0 {
			return fields
		}
		p := prefix
		if a.Key != "" {
			p += a.Key + "_"
		}
		for _, ga := range g {
			fields = appendAttr(fields, p, ga)
		}
		return fields
	}
	if a.Key == "" {
		return fields
	}
	return append(fields, journalField{journalKey(prefix + a.Key), journalValue(v)})
}

// journalValue formats v. A nil pointer gives "<nil>", and a panic in the
// value's Error or String method gives "!PANIC: ..." as slog's own
// handlers do, so a bad attribute never takes the service down.
func journalValue(v slog.Value) (s string) {
	defer func() {
		if r := recover(); r != nil {
			s = fmt.Sprintf("!PANIC: %v", r)
		}
	}()
	switch v.Kind() {
	case slog.KindTime:
		return v.Time().Format(time.RFC3339Nano)
	case slog.KindAny:
		a := v.Any()
		if rv := reflect.ValueOf(a); rv.Kind() == reflect.Pointer && rv.IsNil() {
			return "<nil>"
		}
		if err, ok := a.(error); ok {
			return err.Error()
		}
		return fmt.Sprintf("%+v", a)
	}
	return v.String()
}

// maxJournalKey is journald's limit on a field name.
const maxJournalKey = 64

// journalOwn are the fields the handler sets; attributes that map to one
// of them get the prefix ATTR_.
var journalOwn = map[string]bool{
	"MESSAGE": true, "PRIORITY": true, "SYSLOG_IDENTIFIER": true,
	"CODE_FILE": true, "CODE_LINE": true, "CODE_FUNC": true,
}

// journalKey maps an attribute key to a journald field name: upper case
// ASCII letters, digits and '_', at most 64 bytes, not starting with '_'
// or a digit, and not one of the handler's own fields.
func journalKey(k string) string {
	b := make([]byte, 0, len(k))
	for i := 0; i < len(k); i++ {
		c := k[i]
		switch {
		case c >= 'a' && c <= 'z':
			c -= 'a' - 'A'
		case c >= 'A' && c <= 'Z', c >= '0' && c <= '9':
		default:
			c = '_'
		}
		if c == '_' && len(b) == 0 {
			continue // journald keeps leading '_' for trusted fields
		}
		b = append(b, c)
	}
	s := string(b)
	switch {
	case s == "":
		s = "ATTR"
	case s[0] >= '0' && s[0] <= '9', journalOwn[s]:
		s = "ATTR_" + s
	}
	if len(s) > maxJournalKey {
		s = s[:maxJournalKey]
	}
	return s
}

const truncMark = " [truncated]"

// minJournalValue is the shortest limit encodeJournal puts on a value;
// when the fields do not fit even so, the last ones are left out.
const minJournalValue = 64

// journalFieldSize is the encoded size of a field without its value.
func journalFieldSize(name, value string) int {
	if strings.IndexByte(value, '\n') >= 0 {
		return len(name) + 1 + 8 + 1
	}
	return len(name) + 1 + 1
}

// encodeJournal writes MESSAGE=msg and fields in the native protocol,
// keeping the entry within max bytes. Beyond that, values over max/4 are
// cut, or shorter ones too when the fields together leave no room for
// the message or a quarter of the entry for its start; then the message
// is cut. When there are too many fields for that the last ones are left
// out and TRUNCATED=1 says so. fields is changed.
func encodeJournal(msg string, fields []journalField, max int) []byte {
	msgSize := journalFieldSize("MESSAGE", msg) + len(msg)
	total := msgSize
	for _, f := range fields {
		total += journalFieldSize(f.name, f.value) + len(f.value)
	}
	if total > max {
		fields = fitFields(fields, max/4, max-min(msgSize, max/4))
		total = msgSize
		for _, f := range fields {
			total += journalFieldSize(f.name, f.value) + len(f.value)
		}
		if total > max {
			room := max - (total - msgSize) - (len("MESSAGE") + 1 + 8 + 1) - len(truncMark)
			if room < 0 {
				room = 0
			}
			msg = cutUTF8(msg, room) + truncMark
		}
	}
	b := make([]byte, 0, min(total, max))
	b = appendJournalField(b, "MESSAGE", msg)
	for _, f := range fields {
		b = appendJournalField(b, f.name, f.value)
	}
	return b
}

// fitFields cuts the values of fields to one limit, at most limit, so
// that the fields take at most room bytes, and drops fields from the end
// when that is not enough.
func fitFields(fields []journalField, limit, room int) []journalField {
	names := 0
	for _, f := range fields {
		names += journalFieldSize(f.name, f.value)
	}
	size := func(limit int) int {
		n := names
		for _, f := range fields {
			n += min(len(f.value), limit)
		}
		return n
	}
	if size(limit) > room {
		// The largest limit that fits, or the smallest one.
		low := min(minJournalValue, limit)
		limit = low + sort.Search(limit-low, func(i int) bool { return size(low+i+1) > room })
	}
	if size(limit) > room {
		mark := journalField{"TRUNCATED", "1"}
		used := journalFieldSize(mark.name, mark.value) + len(mark.value)
		n := 0
		for ; n < len(fields); n++ {
			f := fields[n]
			used += journalFieldSize(f.name, f.value) + min(len(f.value), limit)
			if used > room {
				break
			}
		}
		fields = append(fields[:n], mark)
	}
	for i, f := range fields {
		if len(f.value) > limit {
			fields[i].value = cutUTF8(f.value, limit-len(truncMark)) + truncMark
		}
	}
	return fields
}

// appendJournalField writes "NAME=value\n", or for a value with a line
// break the binary form: NAME, '\n', the length as 64-bit little endian,
// the value, '\n'.
func appendJournalField(b []byte, name, value string) []byte {
	b = append(b, name...)
	if strings.IndexByte(value, '\n') < 0 {
		b = append(b, '=')
		b = append(b, value...)
		return append(b, '\n')
	}
	b = append(b, '\n')
	b = binary.LittleEndian.AppendUint64(b, uint64(len(value)))
	b = append(b, value...)
	return append(b, '\n')
}
