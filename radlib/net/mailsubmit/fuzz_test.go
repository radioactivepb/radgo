package mailsubmit

import (
	"bufio"
	"bytes"
	"errors"
	"strings"
	"testing"
)

// FuzzReply feeds arbitrary bytes to the reply reader: it must not
// panic, must stay within its bound, and every reply it returns must be
// well formed.
func FuzzReply(f *testing.F) {
	f.Add([]byte("250-smtp.test\r\n250-PIPELINING\r\n250 SIZE 100\r\n"))
	f.Add([]byte("550-5.1.1 no\r\n550 5.1.1 user\r\n"))
	f.Add([]byte("250-a\r\n251 b\r\n"))
	f.Add([]byte("334 \r\n235\r\n"))
	f.Add([]byte("hello\n"))
	f.Fuzz(func(t *testing.T, data []byte) {
		for _, enhanced := range []bool{false, true} {
			c := &Client{br: bufio.NewReaderSize(bytes.NewReader(data), 16), maxReply: 256, enhanced: enhanced}
			for {
				r, err := c.readReply()
				if err != nil {
					if !errors.Is(err, ErrProtocol) && !errors.Is(err, ErrTooLarge) && !strings.Contains(err.Error(), "closed the connection") {
						t.Fatalf("unexpected error %v", err)
					}
					break
				}
				if r.Code < 200 || r.Code > 559 {
					t.Fatalf("code %d", r.Code)
				}
				// An invalid byte reads as U+FFFD, which takes three.
				if len(r.Text) > 3*256 {
					t.Fatalf("text of %d bytes over the bound", len(r.Text))
				}
				if r.Enhanced != "" && (!enhanced || int(r.Enhanced[0]-'0') != r.Code/100) {
					t.Fatalf("enhanced code %q for %d", r.Enhanced, r.Code)
				}
			}
		}
	})
}

// FuzzDotWriter checks that any message becomes data a server reads back
// as the message with CRLF line ends: no line is a lone "." before the
// end, and no bare CR or LF is left.
func FuzzDotWriter(f *testing.F) {
	f.Add([]byte("a\n.\nb"), 3)
	f.Add([]byte("\r\n.\r\n"), 1)
	f.Add([]byte("x\r\r\n.\r.\n"), 2)
	f.Fuzz(func(t *testing.T, in []byte, chunk int) {
		if chunk <= 0 || chunk > 64 {
			chunk = 7
		}
		var b bytes.Buffer
		d := &dotWriter{w: bufio.NewWriter(&b), bol: true}
		for p := in; len(p) > 0; {
			n := min(chunk, len(p))
			if _, err := d.Write(p[:n]); err != nil {
				if errors.Is(err, ErrLineTooLong) {
					return
				}
				t.Fatal(err)
			}
			p = p[n:]
		}
		if err := d.Close(); err != nil {
			t.Fatal(err)
		}
		out := b.String()
		if !strings.HasSuffix(out, "\r\n.\r\n") && out != ".\r\n" {
			t.Fatalf("no end of data: %q", out)
		}
		body := strings.TrimSuffix(out, ".\r\n")
		if strings.Contains(strings.ReplaceAll(body, "\r\n", ""), "\r") || strings.Contains(strings.ReplaceAll(body, "\r\n", ""), "\n") {
			t.Fatalf("bare CR or LF in %q", body)
		}
		// Read it back as a server would.
		var got strings.Builder
		for _, l := range strings.SplitAfter(body, "\r\n") {
			if l == ".\r\n" {
				t.Fatalf("lone dot before the end in %q", out)
			}
			got.WriteString(strings.TrimPrefix(l, "."))
		}
		want := strings.NewReplacer("\r\n", "\r\n", "\r", "\r\n", "\n", "\r\n").Replace(string(in))
		if want != "" && !strings.HasSuffix(want, "\r\n") {
			want += "\r\n"
		}
		if got.String() != want {
			t.Fatalf("read back %q, want %q", got.String(), want)
		}
	})
}
