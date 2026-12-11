package sse

import (
	"bufio"
	"compress/gzip"
	"context"
	"encoding/base64"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"net/http/httptest"
	"os"
	"reflect"
	"regexp"
	"strings"
	"sync/atomic"
	"testing"
	"time"
)

func decodeAll(t testing.TB, in string) []Event {
	d := NewDecoder(strings.NewReader(in))
	var out []Event
	for {
		ev, err := d.Next()
		if err == io.EOF {
			return out
		}
		if err != nil {
			t.Fatal(err)
		}
		out = append(out, ev)
	}
}

func TestSpecExamples(t *testing.T) {
	// Examples from the HTML Standard, section 9.2.6.
	cases := []struct {
		in   string
		want []Event
	}{
		{"data: YHOO\ndata: +2\ndata: 10\n\n", []Event{{Type: "message", Data: "YHOO\n+2\n10"}}},
		{": test stream\n\ndata: first event\nid: 1\n\ndata:second event\nid\n\ndata:  third event\n",
			[]Event{{Type: "message", Data: "first event", ID: "1"}, {Type: "message", Data: "second event"}}},
		{"data\n\ndata\ndata\n\ndata:", []Event{{Type: "message"}, {Type: "message", Data: "\n"}}},
		{"data:test\n\ndata: test\n\n", []Event{{Type: "message", Data: "test"}, {Type: "message", Data: "test"}}},
		{"\xef\xbb\xbfdata: a\r\ndata: b\r\rdata: c\n\n", []Event{{Type: "message", Data: "a\nb"}, {Type: "message", Data: "c"}}},
		{"event: add\ndata: 73857293\n\nevent: remove\ndata: 2153\n\n", []Event{{Type: "add", Data: "73857293"}, {Type: "remove", Data: "2153"}}},
		{"retry: 1500\ndata: x\n\n", []Event{{Type: "message", Data: "x", Retry: 1500 * time.Millisecond}}},
		{"id: a\x00b\ndata: x\n\n", []Event{{Type: "message", Data: "x"}}},
		{"data: \xe2\x82A\n\n", []Event{{Type: "message", Data: "\ufffdA"}}},
	}
	for _, c := range cases {
		if got := decodeAll(t, c.in); !reflect.DeepEqual(got, c.want) {
			t.Errorf("%q:\n got %+v\nwant %+v", c.in, got, c.want)
		}
	}
}

type oracleEvent struct{ Type, Data, ID string }

// TestUndici compares against Node's EventSource (undici) on random
// streams; see testdata/undici.js.
func TestUndici(t *testing.T) {
	f, err := os.Open("testdata/undici.jsonl.gz")
	if err != nil {
		t.Fatal(err)
	}
	defer f.Close()
	zr, err := gzip.NewReader(f)
	if err != nil {
		t.Fatal(err)
	}
	sc := bufio.NewScanner(zr)
	sc.Buffer(nil, 1<<20)
	n, skipped := 0, 0
	for sc.Scan() {
		var rec struct {
			In     string
			Events []oracleEvent
		}
		if err := json.Unmarshal(sc.Bytes(), &rec); err != nil {
			t.Fatal(err)
		}
		in, _ := base64.StdEncoding.DecodeString(rec.In)
		var got []oracleEvent
		for _, ev := range decodeAll(t, string(in)) {
			// The oracle listens for these types only.
			if ev.Type == "message" || ev.Type == "foo" || ev.Type == "bar" {
				got = append(got, oracleEvent{ev.Type, ev.Data, ev.ID})
			}
		}
		if len(got) == 0 && len(rec.Events) == 0 {
			n++
			continue
		}
		if !reflect.DeepEqual(got, rec.Events) && emptyID.Match(in) && sameButIDs(got, rec.Events) {
			// undici ignores "id" lines with an empty value; the spec (and
			// its own example 2) says they reset the last event ID.
			skipped++
			n++
			continue
		}
		if !reflect.DeepEqual(got, rec.Events) {
			t.Errorf("%q:\n got %q\nwant %q", in, got, rec.Events)
		}
		n++
	}
	if n < 1000 {
		t.Fatalf("only %d cases", n)
	}
	t.Logf("%d cases, %d skipped for undici's empty-id bug", n, skipped)
}

var emptyID = regexp.MustCompile(`(^|[\r\n])id:? ?([\r\n]|$)`)

func sameButIDs(a, b []oracleEvent) bool {
	if len(a) != len(b) {
		return false
	}
	for i := range a {
		if a[i].Type != b[i].Type || a[i].Data != b[i].Data {
			return false
		}
	}
	return true
}

func TestRoundTrip(t *testing.T) {
	evs := []Event{
		{Data: "plain"},
		{Type: "update", ID: "42", Data: "line1\nline2\r\nline3\rline4"},
		{Data: " leading space"},
		{Data: ""},
		{Data: "x", Retry: 2500 * time.Millisecond},
	}
	var b []byte
	for _, ev := range evs {
		var err error
		if b, err = AppendEvent(b, ev); err != nil {
			t.Fatal(err)
		}
	}
	got := decodeAll(t, string(b))
	want := []Event{
		{Type: "message", Data: "plain"},
		{Type: "update", ID: "42", Data: "line1\nline2\nline3\nline4"},
		{Type: "message", ID: "42", Data: " leading space"},
		{Type: "message", ID: "42", Data: ""},
		{Type: "message", ID: "42", Data: "x", Retry: 2500 * time.Millisecond},
	}
	if !reflect.DeepEqual(got, want) {
		t.Fatalf("got %+v\nwant %+v", got, want)
	}
	if _, err := AppendEvent(nil, Event{ID: "a\nb"}); err != ErrInvalidField {
		t.Fatal("ID with newline accepted")
	}
}

func TestLineLimit(t *testing.T) {
	d := NewDecoder(strings.NewReader("data: " + strings.Repeat("x", 100) + "\n\n"))
	d.SetMaxLineLength(50)
	if _, err := d.Next(); err != ErrLineTooLong {
		t.Fatal(err)
	}
}

func TestClientReconnect(t *testing.T) {
	var conns atomic.Int32
	var lastIDs []string
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		n := conns.Add(1)
		lastIDs = append(lastIDs, r.Header.Get("Last-Event-ID"))
		if n == 3 {
			w.WriteHeader(http.StatusNoContent)
			return
		}
		sw, err := NewWriter(w)
		if err != nil {
			t.Error(err)
			return
		}
		sw.Comment("hi")
		sw.Send(Event{ID: fmt.Sprint(n), Data: fmt.Sprint("event ", n), Retry: 10 * time.Millisecond})
	}))
	defer srv.Close()
	var got []string
	var reconnects int
	c := &Client{OnReconnect: func(err error, d time.Duration) {
		reconnects++
		if d != 10*time.Millisecond {
			t.Errorf("delay %v", d)
		}
	}}
	err := c.Stream(context.Background(), srv.URL, func(ev Event) error {
		got = append(got, ev.Data)
		return nil
	})
	var re *ResponseError
	if !errors.As(err, &re) || re.StatusCode != 204 {
		t.Fatalf("err = %v", err)
	}
	if !reflect.DeepEqual(got, []string{"event 1", "event 2"}) || reconnects != 2 {
		t.Fatalf("got %q, %d reconnects", got, reconnects)
	}
	if !reflect.DeepEqual(lastIDs, []string{"", "1", "2"}) {
		t.Fatalf("Last-Event-ID %q", lastIDs)
	}
	if c.LastEventID != "2" {
		t.Fatalf("LastEventID %q", c.LastEventID)
	}
}

func TestClientStops(t *testing.T) {
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "text/html")
		io.WriteString(w, "nope")
	}))
	defer srv.Close()
	err := (&Client{}).Stream(context.Background(), srv.URL, func(Event) error { return nil })
	var re *ResponseError
	if !errors.As(err, &re) || re.ContentType != "text/html" {
		t.Fatalf("err = %v", err)
	}

	srv2 := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		sw, _ := NewWriter(w)
		for i := 0; ; i++ {
			if sw.Send(Event{Data: "x"}) != nil {
				return
			}
			time.Sleep(time.Millisecond)
		}
	}))
	defer srv2.Close()
	stop := errors.New("stop")
	err = (&Client{}).Stream(context.Background(), srv2.URL, func(Event) error { return stop })
	if err != stop {
		t.Fatalf("err = %v", err)
	}
	ctx, cancel := context.WithTimeout(context.Background(), 50*time.Millisecond)
	defer cancel()
	err = (&Client{}).Stream(ctx, srv2.URL, func(Event) error { return nil })
	if !errors.Is(err, context.DeadlineExceeded) {
		t.Fatalf("err = %v", err)
	}
}

func FuzzDecoder(f *testing.F) {
	f.Add([]byte("data: x\n\nid: 1\nevent: e\nretry: 99999999999999999999999\ndata\n\n"))
	f.Fuzz(func(t *testing.T, b []byte) {
		d := NewDecoder(strings.NewReader(string(b)))
		for {
			ev, err := d.Next()
			if err != nil {
				return
			}
			// Re-encoding must reproduce the event.
			enc, err := AppendEvent(nil, ev)
			if err != nil {
				continue // IDs or types with CR cannot occur, but NUL in type can be sent
			}
			got := decodeAll(t, string(enc))
			if len(got) != 1 || got[0].Data != ev.Data || got[0].Type != ev.Type || got[0].ID != ev.ID {
				t.Fatalf("round trip %+v -> %q -> %+v", ev, enc, got)
			}
		}
	})
}

// TestLineLimitZeroMeansDefault is issue #103: SetMaxLineLength with zero
// means DefaultMaxLineLength, not "refuse every line".
func TestLineLimitZeroMeansDefault(t *testing.T) {
	if DefaultMaxLineLength != 1<<20 {
		t.Fatalf("DefaultMaxLineLength = %d, want 1 MiB", DefaultMaxLineLength)
	}
	d := NewDecoder(strings.NewReader("data: hello\n\n"))
	d.SetMaxLineLength(0)
	ev, err := d.Next()
	if err != nil || ev.Data != "hello" {
		t.Errorf("SetMaxLineLength(0): %+v, %v", ev, err)
	}
	// The default still applies.
	d = NewDecoder(strings.NewReader("data: " + strings.Repeat("x", DefaultMaxLineLength) + "\n\n"))
	d.SetMaxLineLength(0)
	if _, err := d.Next(); err != ErrLineTooLong {
		t.Errorf("SetMaxLineLength(0), line over the default: %v", err)
	}
}

// TestLineLimitNegativeUnlimited is issue #108 (DECISIONS.md, 2026-12-09):
// a negative line limit means no limit, for both Decoder.SetMaxLineLength
// and Client.MaxLineLength.
func TestLineLimitNegativeUnlimited(t *testing.T) {
	long := strings.Repeat("x", DefaultMaxLineLength+10)
	d := NewDecoder(strings.NewReader("data: " + long + "\n\n"))
	d.SetMaxLineLength(-1)
	if ev, err := d.Next(); err != nil || ev.Data != long {
		t.Errorf("SetMaxLineLength(-1), line over the default: %d bytes, %v", len(ev.Data), err)
	}

	var conns atomic.Int32
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if conns.Add(1) > 1 {
			w.WriteHeader(http.StatusNoContent)
			return
		}
		sw, err := NewWriter(w)
		if err != nil {
			t.Error(err)
			return
		}
		sw.Send(Event{Data: long, Retry: time.Millisecond})
	}))
	defer srv.Close()
	for _, tc := range []struct {
		max  int
		want bool // the long event arrives
	}{{0, false}, {-1, true}} {
		conns.Store(0)
		var got bool
		c := &Client{MaxLineLength: tc.max}
		err := c.Stream(context.Background(), srv.URL, func(ev Event) error {
			got = got || ev.Data == long
			return nil
		})
		var re *ResponseError
		if !errors.As(err, &re) || re.StatusCode != 204 {
			t.Errorf("Client.MaxLineLength %d: %v", tc.max, err)
		}
		if got != tc.want {
			t.Errorf("Client.MaxLineLength %d: long event received = %v, want %v", tc.max, got, tc.want)
		}
	}
}
