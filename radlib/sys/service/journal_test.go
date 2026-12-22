package service

import (
	"bytes"
	"context"
	"encoding/binary"
	"errors"
	"fmt"
	"log/slog"
	"strconv"
	"strings"
	"testing"
	"time"
)

// decodeJournal parses a native protocol entry into name, value pairs.
func decodeJournal(b []byte) ([][2]string, error) {
	var out [][2]string
	for len(b) > 0 {
		nl := bytes.IndexByte(b, '\n')
		if nl < 0 {
			return nil, errors.New("no line end")
		}
		line := b[:nl]
		if eq := bytes.IndexByte(line, '='); eq >= 0 {
			out = append(out, [2]string{string(line[:eq]), string(line[eq+1:])})
			b = b[nl+1:]
			continue
		}
		name := string(line)
		b = b[nl+1:]
		if len(b) < 8 {
			return nil, errors.New("short length")
		}
		n := binary.LittleEndian.Uint64(b)
		b = b[8:]
		if uint64(len(b)) < n+1 || b[n] != '\n' {
			return nil, errors.New("bad binary field")
		}
		out = append(out, [2]string{name, string(b[:n])})
		b = b[n+1:]
	}
	return out, nil
}

func fieldsOf(t *testing.T, b []byte) map[string]string {
	t.Helper()
	fs, err := decodeJournal(b)
	if err != nil {
		t.Fatalf("decode %q: %v", b, err)
	}
	m := map[string]string{}
	for _, f := range fs {
		if _, dup := m[f[0]]; dup {
			t.Errorf("field %s twice", f[0])
		}
		m[f[0]] = f[1]
	}
	return m
}

type userID int

func (u userID) LogValue() slog.Value { return slog.StringValue(fmt.Sprintf("u%d", int(u))) }

func TestJournalHandler(t *testing.T) {
	var got [][]byte
	h := newJournalHandler("org.example.SyncD", slog.LevelInfo, func(b []byte) error {
		got = append(got, append([]byte(nil), b...))
		return nil
	})
	l := slog.New(h)
	l.Debug("hidden")
	l.With("conn", 4).WithGroup("myapp").Info("two\nlines", "user_id", userID(7),
		slog.Group("req", "path", "/a", "ms", 12), slog.Group("empty"),
		slog.Group("", "inline", true), "", "skip", "message", "attr",
		"_hidden", 1, "9lives", 2, "when", time.Date(2026, 12, 20, 1, 2, 3, 0, time.UTC),
		"err", errors.New("bad"), "dur", time.Second)
	l.Error("failed")
	if len(got) != 2 {
		t.Fatalf("%d entries, want 2", len(got))
	}
	m := fieldsOf(t, got[0])
	want := map[string]string{
		"MESSAGE": "two\nlines", "PRIORITY": "6", "SYSLOG_IDENTIFIER": "org.example.SyncD",
		"CONN": "4", "MYAPP_USER_ID": "u7", "MYAPP_REQ_PATH": "/a", "MYAPP_REQ_MS": "12",
		"MYAPP_INLINE": "true", "MYAPP_MESSAGE": "attr", "MYAPP__HIDDEN": "1",
		"MYAPP_9LIVES": "2", "MYAPP_WHEN": "2026-12-20T01:02:03Z", "MYAPP_ERR": "bad",
		"MYAPP_DUR": "1s",
	}
	for k, v := range want {
		if m[k] != v {
			t.Errorf("%s = %q, want %q", k, m[k], v)
		}
	}
	if !strings.HasSuffix(m["CODE_FILE"], "journal_test.go") || m["CODE_LINE"] == "" || !strings.Contains(m["CODE_FUNC"], "TestJournalHandler") {
		t.Errorf("CODE_* = %q %q %q", m["CODE_FILE"], m["CODE_LINE"], m["CODE_FUNC"])
	}
	if m := fieldsOf(t, got[1]); m["PRIORITY"] != "3" || m["MESSAGE"] != "failed" || m["CONN"] != "" {
		t.Errorf("second entry %v", m)
	}
}

func TestJournalHandlerUnderscoreMessage(t *testing.T) {
	var got []byte
	h := newJournalHandler("x", slog.LevelInfo, func(b []byte) error { got = b; return nil })
	slog.New(h).Info("m", "message", 1, "_PID", 2, "priority", 3)
	m := fieldsOf(t, got)
	if m["MESSAGE"] != "m" || m["ATTR_MESSAGE"] != "1" || m["PID"] != "2" || m["ATTR_PRIORITY"] != "3" || m["PRIORITY"] != "6" {
		t.Errorf("fields %v", m)
	}
}

func TestJournalSendError(t *testing.T) {
	h := newJournalHandler("x", slog.LevelInfo, func(b []byte) error { return errors.New("down") })
	r := slog.NewRecord(time.Now(), slog.LevelInfo, "m", 0)
	if err := h.Handle(context.Background(), r); err == nil {
		t.Error("Handle hid the send error")
	}
}

func TestJournalPriority(t *testing.T) {
	for l, want := range map[slog.Level]int{
		slog.LevelDebug: 7, slog.LevelInfo: 6, slog.LevelInfo + 2: 5,
		slog.LevelWarn: 4, slog.LevelError: 3, slog.LevelError + 4: 2,
	} {
		if got := journalPriority(l); got != want {
			t.Errorf("journalPriority(%v) = %d, want %d", l, got, want)
		}
	}
}

func TestJournalKey(t *testing.T) {
	for in, want := range map[string]string{
		"user_id": "USER_ID", "a.b-c": "A_B_C", "__x": "X", "_": "ATTR", "": "ATTR",
		"7up": "ATTR_7UP", "message": "ATTR_MESSAGE", "Code_File": "ATTR_CODE_FILE",
		"é": "ATTR", strings.Repeat("k", 70): strings.Repeat("K", 64),
	} {
		if got := journalKey(in); got != want {
			t.Errorf("journalKey(%q) = %q, want %q", in, got, want)
		}
	}
}

func TestEncodeJournalLimit(t *testing.T) {
	big := strings.Repeat("x", 400)
	b := encodeJournal(strings.Repeat("é", 300), []journalField{{"A", big}, {"B", "small"}}, 300)
	if len(b) > 300 {
		t.Errorf("entry %d bytes, limit 300", len(b))
	}
	m := fieldsOf(t, b)
	if !strings.HasSuffix(m["MESSAGE"], truncMark) || !strings.HasSuffix(m["A"], truncMark) || m["B"] != "small" {
		t.Errorf("fields %q", m)
	}
	if !strings.HasPrefix(m["MESSAGE"], "é") {
		t.Error("message lost its start")
	}
	// Within the limit nothing changes.
	b = encodeJournal("hello", []journalField{{"A", big}}, DefaultMaxLogEntry)
	if m := fieldsOf(t, b); m["A"] != big || m["MESSAGE"] != "hello" {
		t.Error("short entry changed")
	}
}

func FuzzJournalEncoding(f *testing.F) {
	f.Add("msg", "key", "value")
	f.Add("a\nb", "_x.y", "line\nbreak")
	f.Add("", "", "")
	f.Add("m", "MESSAGE=", "=\n=")
	f.Fuzz(func(t *testing.T, msg, key, value string) {
		k := journalKey(key)
		if k == "" || len(k) > maxJournalKey || k[0] == '_' || (k[0] >= '0' && k[0] <= '9') || journalOwn[k] {
			t.Fatalf("journalKey(%q) = %q", key, k)
		}
		for i := 0; i < len(k); i++ {
			c := k[i]
			if !(c >= 'A' && c <= 'Z' || c >= '0' && c <= '9' || c == '_') {
				t.Fatalf("journalKey(%q) = %q", key, k)
			}
		}
		b := encodeJournal(msg, []journalField{{k, value}}, DefaultMaxLogEntry)
		fs, err := decodeJournal(b)
		if err != nil {
			t.Fatalf("decode: %v", err)
		}
		if len(fs) != 2 || fs[0] != [2]string{"MESSAGE", msg} || fs[1] != [2]string{k, value} {
			t.Fatalf("round trip gave %q", fs)
		}
	})
}

func TestNewLogHandlerFallback(t *testing.T) {
	t.Setenv("INVOCATION_ID", "")
	t.Setenv("JOURNAL_STREAM", "")
	var buf bytes.Buffer
	fb := slog.NewTextHandler(&buf, nil)
	if h := NewLogHandler("x", &LogOptions{Fallback: fb}); h != fb {
		t.Fatalf("NewLogHandler = %T, want the fallback", h)
	}
	h := NewLogHandler("x", &LogOptions{Level: slog.LevelWarn})
	if _, ok := h.(*slog.TextHandler); !ok {
		t.Fatalf("NewLogHandler = %T, want a TextHandler", h)
	}
	if h.Enabled(context.Background(), slog.LevelInfo) {
		t.Error("fallback ignores Level")
	}
}

type nilErr struct{ msg string }

func (e *nilErr) Error() string { return e.msg }

type panicky struct{}

func (panicky) String() string { panic("boom") }

type panicErr struct{}

func (panicErr) Error() string { panic("boom") }

func TestJournalBadValues(t *testing.T) {
	var got []byte
	h := newJournalHandler("x", slog.LevelInfo, func(b []byte) error { got = b; return nil })
	var e *nilErr
	slog.New(h).Info("m", "err", e, "p", panicky{}, "e2", panicErr{})
	m := fieldsOf(t, got)
	if m["ERR"] != "<nil>" || !strings.Contains(m["P"], "PANIC") || m["E2"] != "!PANIC: boom" {
		t.Errorf("fields %q", m)
	}
}

// TestEncodeJournalManyFields checks that an entry stays in its bound
// however many attributes it has and however long they are.
func TestEncodeJournalManyFields(t *testing.T) {
	own := journalField{"PRIORITY", "6"}
	for _, tc := range []struct {
		n, size int
		all     bool // every field is kept
	}{
		{5, 300 << 10, true}, {40, 200 << 10, true}, {4000, 1000, true}, {100000, 10, false}, {20000, 100, false},
	} {
		for _, val := range []string{"x", "\n"} {
			fields := []journalField{own}
			for i := range tc.n {
				fields = append(fields, journalField{"F" + strconv.Itoa(i), strings.Repeat(val, tc.size)})
			}
			b := encodeJournal("the message", fields, DefaultMaxLogEntry)
			if len(b) > DefaultMaxLogEntry || len(b) < DefaultMaxLogEntry*3/4 {
				t.Errorf("%d fields of %d bytes: entry %d bytes, limit %d", tc.n, tc.size, len(b), DefaultMaxLogEntry)
			}
			m := fieldsOf(t, b)
			if m["MESSAGE"] != "the message" || m["PRIORITY"] != "6" {
				t.Errorf("%d fields of %d bytes: message %q, priority %q", tc.n, tc.size, m["MESSAGE"], m["PRIORITY"])
			}
			if (m["TRUNCATED"] == "1") == tc.all || (len(m) == tc.n+2) != tc.all {
				t.Errorf("%d fields of %d bytes: %d kept, TRUNCATED=%q", tc.n, tc.size, len(m)-2, m["TRUNCATED"])
			}
		}
	}
	// Small limits hold too.
	for size := 128; size < 600; size += 7 {
		fields := []journalField{own, {"A", strings.Repeat("a\n", 200)}, {"B", strings.Repeat("é", 200)}, {"C", "c"}}
		if b := encodeJournal(strings.Repeat("m\n", 300), fields, size); len(b) > size {
			t.Errorf("limit %d: %d bytes", size, len(b))
		}
	}
}
