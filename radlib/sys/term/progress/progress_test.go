package progress

import (
	"bytes"
	"strings"
	"sync"
	"testing"
	"time"
)

// clock is a fake time source.
type clock struct {
	mu sync.Mutex
	t  time.Time
}

func (c *clock) now() time.Time { c.mu.Lock(); defer c.mu.Unlock(); return c.t }
func (c *clock) add(d time.Duration) {
	c.mu.Lock()
	c.t = c.t.Add(d)
	c.mu.Unlock()
}

func plainDisplay(buf *bytes.Buffer) (*Display, *clock) {
	d := New(&Options{Out: buf, Mode: Plain, PlainInterval: 10 * time.Second})
	c := &clock{t: time.Date(2026, 1, 1, 0, 0, 0, 0, time.UTC)}
	d.now = c.now
	return d, c
}

func TestPlain(t *testing.T) {
	var buf bytes.Buffer
	d, c := plainDisplay(&buf)
	b := d.Bar("copy", 100, nil)
	b.Add(10) // first line at once
	for range 9 {
		c.add(time.Second)
		b.Add(5) // within PlainInterval: nothing
	}
	c.add(2 * time.Second)
	b.Add(5)
	b.Done()
	s := d.Spinner("scan")
	s.Add(3)
	s.Fail("disk \x1b[31mgone\x07")
	d.Close()
	got := buf.String()
	want := "copy: 10% 10/100\n" +
		"copy: 60% 60/100 4.0/s ETA 0:10\n" +
		"done copy 60/100 in 0:11\n" +
		"scan: 3\n" +
		"FAILED scan: disk gone\n"
	if got != want {
		t.Errorf("got:\n%s\nwant:\n%s", got, want)
	}
}

func TestPlainCloseUnfinished(t *testing.T) {
	var buf bytes.Buffer
	d, _ := plainDisplay(&buf)
	b := d.Bar("x", -1, &BarOptions{Unit: Bytes})
	b.Set(3<<20, -1)
	d.Close()
	b.Add(1) // ignored after Close
	if got := buf.String(); got != "x: 3.0 MiB\nx: 3.0 MiB\n" {
		t.Errorf("got %q", got)
	}
}

func TestFormat(t *testing.T) {
	d := &Display{now: time.Now}
	b := &Bar{d: d, label: "data", total: 1 << 30, done: 1 << 29, unit: Bytes, start: time.Now()}
	l := d.line(b, 60)
	if !strings.HasPrefix(l, "data [█") || !strings.Contains(l, " 50% 512.0 MiB/1.0 GiB") {
		t.Errorf("got %q", l)
	}
	if w := len([]rune(l)); w > 59 {
		t.Errorf("width %d", w)
	}
	d.ascii = true
	if l := d.line(b, 60); !strings.Contains(l, "[####") || !strings.Contains(l, "----]") {
		t.Errorf("ascii: %q", l)
	}
	b.text = oneLineSGR("\x1b[32mok\x1b]0;t\x07 \x1b[2J")
	if b.text != "\x1b[32mok \x1b[m" {
		t.Errorf("SetText filter: %q", b.text)
	}
	for _, tc := range []struct {
		n    int64
		want string
	}{{0, "0 B"}, {1023, "1023 B"}, {1536, "1.5 KiB"}, {5 << 40, "5.0 TiB"}} {
		if got := size(tc.n); got != tc.want {
			t.Errorf("size(%d) = %q", tc.n, got)
		}
	}
	if got := duration(3723 * time.Second); got != "1:02:03" {
		t.Errorf("duration %q", got)
	}
}

func TestConcurrent(t *testing.T) {
	var buf bytes.Buffer
	d := New(&Options{Out: &buf, Mode: Plain})
	var wg sync.WaitGroup
	for i := range 8 {
		wg.Add(1)
		go func() {
			defer wg.Done()
			b := d.Bar("w", 1000, nil)
			for range 1000 {
				b.Add(1)
			}
			if i%2 == 0 {
				b.Done()
			}
			d.Writer().Write([]byte("log\n"))
		}()
	}
	wg.Wait()
	d.Close()
}

func TestRateFastAndStalled(t *testing.T) {
	var buf bytes.Buffer
	d, c := plainDisplay(&buf)
	b := d.Bar("f", 1<<30, &BarOptions{Unit: Bytes})
	for range 3000 { // 300 updates a second for 10 s
		c.add(time.Second / 300)
		b.Add(32 << 10)
	}
	d.mu.Lock()
	r := rate(b, d.now())
	d.mu.Unlock()
	if r != "9.4 MiB/s" {
		t.Errorf("fast rate %q", r)
	}
	c.add(time.Minute) // stalled
	d.mu.Lock()
	r = rate(b, d.now())
	d.mu.Unlock()
	if r == "9.4 MiB/s" || r == "" {
		t.Errorf("stalled rate %q", r)
	}
	d.Close()
}

func TestASCIITail(t *testing.T) {
	d := &Display{now: time.Now, ascii: true}
	b := &Bar{d: d, label: strings.Repeat("x", 40), total: 10}
	if l := d.line(b, 30); !strings.Contains(l, "...") || strings.ContainsRune(l, '…') {
		t.Errorf("got %q", l)
	}
}

func TestSafeCut(t *testing.T) {
	for _, tc := range []struct {
		in   string
		want int
	}{
		{"abc", 3},
		{"abc\xc3", 3},
		{"abc\xe6\x97", 3},
		{"ab\x1b[3", 2},
		{"ab\x1b[31mcd", 9},
		{"ab\x1b", 2},
		{"ab\x1b]8;;https://example.com/" + strings.Repeat("p", 100), 2},
		{"ab\x1b]8;;u\x1b\\cd", 12},
		{"ab\x1b]0;t\x1b", 2},
		{"ab\x1b]0;t\x07cd", 10},
		{"\x1b[", 2}, // nothing safe: cut anyway
	} {
		if got := safeCut([]byte(tc.in)); got != tc.want {
			t.Errorf("safeCut(%q) = %d, want %d", tc.in, got, tc.want)
		}
	}
}
