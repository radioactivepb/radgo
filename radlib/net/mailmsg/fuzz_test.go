package mailmsg

import (
	"bytes"
	"errors"
	"mime"
	"net/mail"
	"net/textproto"
	"sort"
	"strings"
	"testing"
	"time"
)

// FuzzWriteTo builds messages from fuzzed subjects, names, addresses,
// file names and bodies. Each must either fail cleanly, writing nothing,
// or read back with the standard library to the same values, with CRLF
// line ends only, no line over 998 characters and exactly the header
// fields the Message asked for (no injected field).
func FuzzWriteTo(f *testing.F) {
	f.Add("Grüße 👋 你好 #18", "Zoë Tester", "zoe", "exämple.com", "Résumé 2026.txt", "café ✓\n", "X-Note", "naïve")
	f.Add("hi\r\nBcc: e@vil.example", "x\r\nTo: y", "a\nb", "c.example", "a\r\nb", "\r\n.\r\n", "X:Y", "v")
	f.Add(strings.Repeat("long ", 40), strings.Repeat("N", 90), "o..d", "d.example", strings.Repeat("é", 80), ".", "X-A", strings.Repeat("w", 100))
	f.Add("=?utf-8?q?x?=", "=?utf-8?q?x?=", "a", "b.example", "=?utf-8?q?x?=", "", "", "")
	f.Fuzz(func(t *testing.T, subject, name, local, domain, filename, text, hname, hvalue string) {
		m := &Message{
			From:      &mail.Address{Name: name, Address: local + "@" + domain},
			To:        []*mail.Address{{Address: "to@example.com"}},
			Bcc:       []*mail.Address{{Address: "bcc@example.com"}},
			Subject:   subject,
			Date:      time.Date(2026, 12, 20, 0, 0, 0, 0, time.UTC),
			MessageID: "id@example.com",
			Text:      text,
		}
		if filename != "" {
			m.Attachments = []*Part{{Filename: filename, ContentType: "application/octet-stream", Data: []byte(text)}}
		}
		if hname != "" {
			m.Header = textproto.MIMEHeader{hname: {hvalue}}
		}
		var b bytes.Buffer
		_, err := m.WriteTo(&b)
		if err != nil {
			if !errors.Is(err, ErrInvalidAddress) && !errors.Is(err, ErrInvalidHeader) {
				t.Fatalf("unexpected error %v", err)
			}
			if b.Len() != 0 {
				t.Fatalf("wrote %d bytes before %v", b.Len(), err)
			}
			return
		}
		raw := b.Bytes()
		h, leaves := parse(t, raw)
		if bytes.Contains(raw, []byte("bcc@")) {
			t.Fatal("Bcc address in the message")
		}

		// Exactly the expected fields, so nothing was injected.
		want := []string{"Date", "From", "To", "Message-Id", "Mime-Version", "Content-Type"}
		if subject != "" {
			want = append(want, "Subject")
		}
		if hname != "" {
			want = append(want, textproto.CanonicalMIMEHeaderKey(hname))
		}
		if filename == "" {
			want = append(want, "Content-Transfer-Encoding")
		}
		var got []string
		for k, v := range h {
			for range v {
				got = append(got, k)
			}
		}
		sort.Strings(want)
		sort.Strings(got)
		if strings.Join(got, ",") != strings.Join(want, ",") {
			t.Fatalf("fields %q, want %q\n%s", got, want, raw)
		}

		if subject != "" {
			if s := decodeHeader(t, h.Get("Subject")); !sameText(s, subject) {
				t.Fatalf("Subject %q, want %q", s, subject)
			}
		}
		if hname != "" {
			if s := decodeHeader(t, h.Get(hname)); !sameText(s, hvalue) {
				t.Fatalf("%s %q, want %q", hname, s, hvalue)
			}
		}
		from, err := h.AddressList("From")
		if err != nil || len(from) != 1 {
			t.Fatalf("From %q: %v", h.Get("From"), err)
		}
		if !sameText(from[0].Name, name) {
			t.Fatalf("name %q, want %q", from[0].Name, name)
		}
		if l := strings.ToLower(from[0].Address); !strings.HasPrefix(l, strings.ToLower(local)+"@") {
			t.Fatalf("address %q, want local part %q", from[0].Address, local)
		}
		if leaves[0].body != crlf(text) {
			t.Fatalf("body %q, want %q", leaves[0].body, crlf(text))
		}
		if filename != "" {
			if len(leaves) != 2 || leaves[1].filename != filename || leaves[1].body != text {
				t.Fatalf("attachment %+v, want name %q", leaves, filename)
			}
			if n, err := new(mime.WordDecoder).DecodeHeader(leaves[1].params["name"]); err != nil || !sameText(n, filename) {
				t.Fatalf("name parameter %q (%q), want %q", n, leaves[1].params["name"], filename)
			}
		}
	})
}

// sameText reports whether got reads as want. Readers trim a field's
// value and join folded lines with one space, so only text written as
// plain ASCII may differ, and only in white space.
func sameText(got, want string) bool {
	return got == want || strings.Join(strings.Fields(got), " ") == strings.Join(strings.Fields(want), " ")
}
