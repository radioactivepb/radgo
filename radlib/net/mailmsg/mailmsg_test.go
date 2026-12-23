package mailmsg

import (
	"bytes"
	"encoding/base64"
	"errors"
	"fmt"
	"io"
	"mime"
	"mime/multipart"
	"mime/quotedprintable"
	"net/mail"
	"net/textproto"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"
)

// fixedBoundaries makes boundaries "b1", "b2"... for the rest of the
// test.
func fixedBoundaries(t *testing.T) {
	old := newBoundary
	n := 0
	newBoundary = func() string { n++; return fmt.Sprintf("b%d", n) }
	t.Cleanup(func() { newBoundary = old })
}

// leaf is one decoded part of a parsed message.
type leaf struct {
	mediaType string
	params    map[string]string
	disp      string
	filename  string
	cid       string
	body      string
}

// parse reads raw with the standard library and returns the header and
// the leaves in order, depth first.
func parse(t *testing.T, raw []byte) (mail.Header, []leaf) {
	t.Helper()
	checkLines(t, raw)
	msg, err := mail.ReadMessage(bytes.NewReader(raw))
	if err != nil {
		t.Fatalf("ReadMessage: %v\n%s", err, raw)
	}
	var leaves []leaf
	walk(t, textproto.MIMEHeader(msg.Header), msg.Body, &leaves)
	return msg.Header, leaves
}

func walk(t *testing.T, h textproto.MIMEHeader, body io.Reader, out *[]leaf) {
	t.Helper()
	mt, params, err := mime.ParseMediaType(h.Get("Content-Type"))
	if err != nil {
		t.Fatalf("Content-Type %q: %v", h.Get("Content-Type"), err)
	}
	if strings.HasPrefix(mt, "multipart/") {
		r := multipart.NewReader(body, params["boundary"])
		for {
			p, err := r.NextRawPart()
			if err == io.EOF {
				return
			}
			if err != nil {
				t.Fatalf("NextRawPart: %v", err)
			}
			walk(t, p.Header, p, out)
		}
	}
	var dec io.Reader
	switch cte := h.Get("Content-Transfer-Encoding"); cte {
	case "7bit", "":
		dec = body
	case "quoted-printable":
		dec = quotedprintable.NewReader(body)
	case "base64":
		dec = base64.NewDecoder(base64.StdEncoding, body)
	default:
		t.Fatalf("unexpected encoding %q", cte)
	}
	b, err := io.ReadAll(dec)
	if err != nil {
		t.Fatalf("decoding %s: %v", mt, err)
	}
	l := leaf{mediaType: mt, params: params, body: string(b), cid: h.Get("Content-Id")}
	if d := h.Get("Content-Disposition"); d != "" {
		disp, dp, err := mime.ParseMediaType(d)
		if err != nil {
			t.Fatalf("Content-Disposition %q: %v", d, err)
		}
		l.disp, l.filename = disp, dp["filename"]
	}
	*out = append(*out, l)
}

// checkLines checks CRLF line ends only and no line over 998 characters.
func checkLines(t *testing.T, raw []byte) {
	t.Helper()
	for i, c := range raw {
		if c == '\n' && (i == 0 || raw[i-1] != '\r') {
			t.Fatalf("bare LF at %d", i)
		}
		if c == '\r' && (i+1 == len(raw) || raw[i+1] != '\n') {
			t.Fatalf("bare CR at %d", i)
		}
	}
	for _, l := range strings.Split(string(raw), "\r\n") {
		if len(l) > maxLine {
			t.Fatalf("line of %d characters: %.80q", len(l), l)
		}
	}
}

func write(t *testing.T, m *Message) []byte {
	t.Helper()
	var b bytes.Buffer
	n, err := m.WriteTo(&b)
	if err != nil {
		t.Fatalf("WriteTo: %v", err)
	}
	if n != int64(b.Len()) {
		t.Fatalf("WriteTo returned %d, wrote %d", n, b.Len())
	}
	return b.Bytes()
}

var dec = new(mime.WordDecoder)

func decodeHeader(t *testing.T, s string) string {
	t.Helper()
	d, err := dec.DecodeHeader(s)
	if err != nil {
		t.Fatalf("DecodeHeader(%q): %v", s, err)
	}
	return d
}

func addr(name, a string) *mail.Address { return &mail.Address{Name: name, Address: a} }

func TestTextOnlyGolden(t *testing.T) {
	m := &Message{
		From:      addr("Ann", "ann@example.com"),
		To:        []*mail.Address{addr("", "bob@example.com")},
		Subject:   "Hello",
		Date:      time.Date(2026, 12, 20, 9, 30, 0, 0, time.FixedZone("CST", -6*3600)),
		MessageID: "1@example.com",
		Text:      "Hi Bob.\nBye.\n",
	}
	want := "Date: Sun, 20 Dec 2026 09:30:00 -0600\r\n" +
		"From: \"Ann\" <ann@example.com>\r\n" +
		"To: <bob@example.com>\r\n" +
		"Message-ID: <1@example.com>\r\n" +
		"Subject: Hello\r\n" +
		"MIME-Version: 1.0\r\n" +
		"Content-Type: text/plain; charset=utf-8\r\n" +
		"Content-Transfer-Encoding: 7bit\r\n" +
		"\r\n" +
		"Hi Bob.\r\nBye.\r\n"
	if got := string(write(t, m)); got != want {
		t.Errorf("got\n%s\nwant\n%s", got, want)
	}
}

func TestStructureGolden(t *testing.T) {
	fixedBoundaries(t)
	m := &Message{
		From:      addr("", "a@example.com"),
		To:        []*mail.Address{addr("", "b@example.com")},
		Date:      time.Date(2026, 12, 20, 9, 30, 0, 0, time.UTC),
		MessageID: "1@example.com",
		Text:      "t",
		HTML:      "<img src=cid:i@x>",
		Inline:    []*Part{{ContentID: "i@x", ContentType: "image/png", Data: []byte{1, 2, 3}}},
		Attachments: []*Part{{Filename: "a.txt", ContentType: "text/plain; charset=utf-8",
			Data: []byte("abc")}},
	}
	want := "Date: Sun, 20 Dec 2026 09:30:00 +0000\r\n" +
		"From: <a@example.com>\r\n" +
		"To: <b@example.com>\r\n" +
		"Message-ID: <1@example.com>\r\n" +
		"MIME-Version: 1.0\r\n" +
		"Content-Type: multipart/mixed; boundary=b1\r\n" +
		"\r\n" +
		"--b1\r\n" +
		"Content-Type: multipart/alternative; boundary=b2\r\n" +
		"\r\n" +
		"--b2\r\n" +
		"Content-Type: text/plain; charset=utf-8\r\n" +
		"Content-Transfer-Encoding: 7bit\r\n" +
		"\r\n" +
		"t\r\n" +
		"--b2\r\n" +
		"Content-Type: multipart/related; boundary=b3\r\n" +
		"\r\n" +
		"--b3\r\n" +
		"Content-Type: text/html; charset=utf-8\r\n" +
		"Content-Transfer-Encoding: 7bit\r\n" +
		"\r\n" +
		"<img src=cid:i@x>\r\n" +
		"--b3\r\n" +
		"Content-Type: image/png\r\n" +
		"Content-Transfer-Encoding: base64\r\n" +
		"Content-Disposition: inline\r\n" +
		"Content-ID: <i@x>\r\n" +
		"\r\n" +
		"AQID\r\n" +
		"\r\n" +
		"--b3--\r\n" +
		"\r\n" +
		"--b2--\r\n" +
		"\r\n" +
		"--b1\r\n" +
		"Content-Type: text/plain; charset=utf-8; name=\"a.txt\"\r\n" +
		"Content-Transfer-Encoding: base64\r\n" +
		"Content-Disposition: attachment; filename=\"a.txt\"\r\n" +
		"\r\n" +
		"YWJj\r\n" +
		"\r\n" +
		"--b1--\r\n"
	if got := string(write(t, m)); got != want {
		t.Errorf("got\n%s\nwant\n%s", got, want)
	}
}

func TestRoundTrip(t *testing.T) {
	png := bytes.Repeat([]byte{0x89, 'P', 'N', 'G', 0, 0xff}, 50)
	long := strings.Repeat("Lorem ipsum dolor sit amet, ", 20)
	m := &Message{
		From:       addr("Zoë Tester", "zoe@exämple.com"),
		Sender:     addr("Robot, the \"sender\"", "robot@example.com"),
		ReplyTo:    []*mail.Address{addr("", "reply@example.com")},
		To:         []*mail.Address{addr("Bob \"the\" Builder", "bob@example.com"), addr("", "c@b.example")},
		Cc:         []*mail.Address{addr("测试 用户", "cc@example.com"), addr(strings.Repeat("Long Name ", 12), "l@example.com")},
		Bcc:        []*mail.Address{addr("Secret", "hidden@example.com")},
		Subject:    "Grüße 👋 你好 #18 " + long,
		Date:       time.Date(2026, 12, 20, 9, 30, 0, 0, time.UTC),
		InReplyTo:  []string{"parent@example.com"},
		References: []string{"root@example.com", "parent@example.com"},
		Header: textproto.MIMEHeader{
			"List-Unsubscribe": {"<https://example.com/unsubscribe?id=" + strings.Repeat("x", 100) + ">"},
			"X-Note":           {"naïve value"},
			"X-Two":            {"one", "two"},
		},
		Text: "café ✓\nline two\r\nline three\rend",
		HTML: "<p><b>Bold</b> " + long + "<img src=\"cid:dot@example.com\"></p>",
		Inline: []*Part{{
			Filename: "dot.png", ContentID: "dot@example.com", Data: png,
		}},
		Attachments: []*Part{
			{Filename: "Résumé 2026.txt", Data: []byte("café ✓")},
			{Filename: strings.Repeat("ünïcödé ", 20) + ".bin", ContentType: "application/x-thing",
				Open: func() (io.ReadCloser, error) { return io.NopCloser(bytes.NewReader(png)), nil }},
			{Filename: "plain.dat"},
		},
	}
	raw := write(t, m)
	h, leaves := parse(t, raw)

	if strings.Contains(string(raw), "hidden@") || strings.Contains(string(raw), "Secret") || h.Get("Bcc") != "" {
		t.Error("Bcc written to the message")
	}
	if got := decodeHeader(t, h.Get("Subject")); got != m.Subject {
		t.Errorf("Subject = %q", got)
	}
	from, err := h.AddressList("From")
	if err != nil || len(from) != 1 || from[0].Name != "Zoë Tester" || from[0].Address != "zoe@xn--exmple-cua.com" {
		t.Errorf("From = %v, %v", from, err)
	}
	sender, err := h.AddressList("Sender")
	if err != nil || sender[0].Name != m.Sender.Name {
		t.Errorf("Sender = %v, %v", sender, err)
	}
	to, err := h.AddressList("To")
	if err != nil || len(to) != 2 || to[0].Name != `Bob "the" Builder` || to[1].Address != "c@b.example" {
		t.Errorf("To = %v, %v", to, err)
	}
	cc, err := h.AddressList("Cc")
	if err != nil || len(cc) != 2 || cc[0].Name != "测试 用户" || cc[1].Name != m.Cc[1].Name {
		t.Errorf("Cc = %v, %v", cc, err)
	}
	if got := h.Get("In-Reply-To"); got != "<parent@example.com>" {
		t.Errorf("In-Reply-To = %q", got)
	}
	if got := h.Get("References"); got != "<root@example.com> <parent@example.com>" {
		t.Errorf("References = %q", got)
	}
	if got := h.Get("List-Unsubscribe"); got != m.Header.Get("List-Unsubscribe") {
		t.Errorf("List-Unsubscribe = %q", got)
	}
	if got := decodeHeader(t, h.Get("X-Note")); got != "naïve value" {
		t.Errorf("X-Note = %q", got)
	}
	if got := h["X-Two"]; len(got) != 2 || got[0] != "one" || got[1] != "two" {
		t.Errorf("X-Two = %q", got)
	}
	if id := h.Get("Message-Id"); !strings.HasSuffix(id, "@xn--exmple-cua.com>") {
		t.Errorf("Message-ID = %q", id)
	}
	if _, err := h.Date(); err != nil {
		t.Errorf("Date: %v", err)
	}
	// Header lines fold at 78 where possible.
	head, _, _ := strings.Cut(string(raw), "\r\n\r\n")
	for _, l := range strings.Split(head, "\r\n") {
		if len(l) > lineWidth && !strings.HasPrefix(l, "List-Unsubscribe: <https://example.com/unsub") {
			t.Errorf("header line of %d characters: %q", len(l), l)
		}
	}

	want := []leaf{
		{mediaType: "text/plain", body: "café ✓\r\nline two\r\nline three\r\nend"},
		{mediaType: "text/html", body: crlf(m.HTML)},
		{mediaType: "image/png", disp: "inline", filename: "dot.png", cid: "<dot@example.com>", body: string(png)},
		{mediaType: "text/plain", disp: "attachment", filename: "Résumé 2026.txt", body: "café ✓"},
		{mediaType: "application/x-thing", disp: "attachment", filename: m.Attachments[1].Filename, body: string(png)},
		{mediaType: "application/octet-stream", disp: "attachment", filename: "plain.dat"},
	}
	if len(leaves) != len(want) {
		t.Fatalf("got %d leaves, want %d", len(leaves), len(want))
	}
	for i, w := range want {
		g := leaves[i]
		if g.mediaType != w.mediaType || g.disp != w.disp || g.filename != w.filename || g.cid != w.cid || g.body != w.body {
			t.Errorf("leaf %d = %+v\nwant %+v", i, g, w)
		}
	}
	if n := decodeHeader(t, leaves[3].params["name"]); n != "Résumé 2026.txt" {
		t.Errorf("name parameter decodes to %q", n)
	}

	// Writing again gives an equal message, and m is unchanged.
	raw2 := write(t, m)
	h2, leaves2 := parse(t, raw2)
	if h2.Get("Subject") != h.Get("Subject") || len(leaves2) != len(leaves) {
		t.Error("second write differs")
	}
	if m.MessageID != "" || !m.Date.Equal(time.Date(2026, 12, 20, 9, 30, 0, 0, time.UTC)) {
		t.Error("WriteTo changed the Message")
	}
}

func TestBodyEncoding(t *testing.T) {
	for _, tc := range []struct {
		text, cte string
	}{
		{"plain ascii", "7bit"},
		{"", "7bit"},
		{"caf\u00e9", "quoted-printable"},
		{"nul\x00byte", "quoted-printable"},
		{strings.Repeat("x", 998), "7bit"},
		{strings.Repeat("x", 999), "quoted-printable"},
		{"\n.\n", "7bit"},
	} {
		m := &Message{From: addr("", "a@b.example"), To: []*mail.Address{addr("", "c@d.example")}, Text: tc.text}
		raw := write(t, m)
		h, leaves := parse(t, raw)
		if got := h.Get("Content-Transfer-Encoding"); got != tc.cte {
			t.Errorf("%.20q: encoding %q, want %q", tc.text, got, tc.cte)
		}
		if leaves[0].body != crlf(tc.text) {
			t.Errorf("%.20q: body %.40q", tc.text, leaves[0].body)
		}
	}
}

func TestHTMLOnly(t *testing.T) {
	m := &Message{From: addr("", "a@b.example"), To: []*mail.Address{addr("", "c@d.example")}, HTML: "<p>x</p>"}
	h, leaves := parse(t, write(t, m))
	if mt, _, _ := mime.ParseMediaType(h.Get("Content-Type")); mt != "text/html" || len(leaves) != 1 {
		t.Errorf("Content-Type %q, %d leaves", h.Get("Content-Type"), len(leaves))
	}
}

func TestFolding(t *testing.T) {
	base := func() *Message {
		return &Message{From: addr("", "a@b.example"), To: []*mail.Address{addr("", "c@d.example")}}
	}
	// A long ASCII subject folds at spaces and reads back the same.
	m := base()
	m.Subject = strings.TrimSpace(strings.Repeat("word ", 60))
	raw := write(t, m)
	h, _ := parse(t, raw)
	if h.Get("Subject") != m.Subject || strings.Contains(string(raw), "=?") {
		t.Errorf("Subject = %q", h.Get("Subject"))
	}
	// A word too long for a line is encoded, so it can be split.
	m.Subject = "see " + strings.Repeat("y", 200)
	raw = write(t, m)
	h, _ = parse(t, raw)
	if got := decodeHeader(t, h.Get("Subject")); got != m.Subject || !strings.Contains(string(raw), "=?utf-8?") {
		t.Errorf("Subject = %q", got)
	}
	// Text that looks encoded is encoded, so it reads back as written.
	m.Subject = "=?utf-8?q?not_encoded?="
	h, _ = parse(t, write(t, m))
	if got := decodeHeader(t, h.Get("Subject")); got != m.Subject {
		t.Errorf("Subject = %q", got)
	}
	// Double spaces survive (no fold next to them).
	m.Subject = strings.Repeat("ab  cd ", 30)
	h, _ = parse(t, write(t, m))
	if got := h.Get("Subject"); got != strings.TrimSpace(m.Subject) {
		t.Errorf("Subject = %q", got)
	}
	// Words joined by double spaces or tabs cannot be folded apart: a
	// long run of them is encoded instead of making a long line.
	for _, sep := range []string{"  ", "\t"} {
		m.Subject = strings.Repeat("ab"+sep, 400)
		raw = write(t, m)
		h, _ = parse(t, raw)
		if got := decodeHeader(t, h.Get("Subject")); got != strings.TrimRight(m.Subject, " \t") && got != m.Subject {
			t.Errorf("Subject %q", got)
		}
		head, _, _ := strings.Cut(string(raw), "\r\n\r\n")
		for _, l := range strings.Split(head, "\r\n") {
			if len(l) > lineWidth {
				t.Errorf("Subject line of %d characters", len(l))
			}
		}
	}
	// An extra field that looks encoded is encoded; a URL with only one
	// of the markers is left alone.
	m = base()
	m.Header = textproto.MIMEHeader{"X-From": {"=?utf-8?b?c3VwcG9ydEBiYW5rLmV4YW1wbGU=?="},
		"List-Unsubscribe": {"<https://example.com/u?a=?1>"}}
	h, _ = parse(t, write(t, m))
	if got := decodeHeader(t, h.Get("X-From")); got != m.Header.Get("X-From") {
		t.Errorf("X-From reads as %q", got)
	}
	if got := h.Get("List-Unsubscribe"); got != "<https://example.com/u?a=?1>" {
		t.Errorf("List-Unsubscribe = %q", got)
	}
	// A file name that looks encoded goes in RFC 2231 form, so readers
	// do not decode it.
	m = base()
	m.Attachments = []*Part{{Filename: "=?utf-8?q?invoice=E2=80=AEfdp.exe?=", Data: []byte("x")}}
	raw = write(t, m)
	if strings.Contains(string(raw), `filename="=?`) {
		t.Errorf("encoded-looking file name written quoted:\n%s", raw)
	}
	if _, leaves := parse(t, raw); leaves[1].filename != m.Attachments[0].Filename {
		t.Errorf("file name reads as %q", leaves[1].filename)
	}
	// An extra field with a word over 998 characters cannot be written.
	m = base()
	m.Header = textproto.MIMEHeader{"X-Long": {strings.Repeat("z", 1000)}}
	if _, err := m.WriteTo(io.Discard); !errors.Is(err, ErrInvalidHeader) {
		t.Errorf("long extra field: %v", err)
	}
}

// TestEncodedLineWidth checks every header line at many text lengths:
// RFC 2047 section 2 allows 76 characters on a line that holds an
// encoded word, the comma after an address included.
func TestEncodedLineWidth(t *testing.T) {
	for n := 1; n <= 160; n++ {
		s := string([]rune(strings.Repeat("né ", 60))[:n]) + "é"
		m := &Message{
			From:        addr("ü"+strings.Repeat("a", n%60), strings.Repeat("a", 1+n%60)+"@example.com"),
			To:          []*mail.Address{addr(s, strings.Repeat("b", 1+n%31)+"@example.com"), addr("ö", "c@example.com"), addr(s, "d@example.com")},
			Subject:     s,
			Text:        "x",
			Attachments: []*Part{{Filename: s + ".txt", Data: []byte("x")}},
		}
		words := 0
		for _, l := range strings.Split(string(write(t, m)), "\r\n") {
			if !strings.Contains(l, "=?utf-8?") {
				continue
			}
			words++
			if len(l) > 76 {
				t.Errorf("length %d: line of %d characters: %q", n, len(l), l)
			}
		}
		if words < 5 {
			t.Errorf("length %d: %d lines with encoded words", n, words)
		}
	}
}

// TestLineWidthWithSeparator: the ";" after a parameter and the "," after
// an address count too; a line that was full without them came to 79
// characters (#102).
func TestLineWidthWithSeparator(t *testing.T) {
	for n := 1; n <= 80; n++ {
		s := strings.Repeat("a", n)
		m := &Message{
			From: addr("", "me@example.com"),
			To:   []*mail.Address{addr("", s[:min(n, 59)]+"@example.com"), addr(s, "b@example.com"), addr("", "c@example.com")},
			Text: "x",
			Attachments: []*Part{{
				ContentType: "application/x-" + s[:min(n, 49)] + "; a=" + s[:min(n, 72)] + `; b="` + s[:min(n, 70)] + `"; c=d`,
				Filename:    s[:min(n, 60)] + ".txt",
				Data:        []byte("x"),
			}},
		}
		raw := write(t, m)
		for _, l := range strings.Split(string(raw), "\r\n") {
			if len(l) > lineWidth {
				t.Errorf("length %d: line of %d characters: %q", n, len(l), l)
			}
		}
		if _, leaves := parse(t, raw); leaves[1].filename != m.Attachments[0].Filename {
			t.Errorf("length %d: file name %q", n, leaves[1].filename)
		}
	}
}

// TestFoldAfterShortLine: a folded line may be shorter than the field name
// and still has to be folded before a long atom (#133).
func TestFoldAfterShortLine(t *testing.T) {
	full := strings.Repeat("d", lineWidth-1)
	m := &Message{
		From:    addr("", "me@example.com"),
		To:      []*mail.Address{addr("", "you@example.com")},
		Subject: "b " + full + " c " + full,
		Text:    "x",
		Header: map[string][]string{
			"X-A-Rather-Long-Field-Name": {"b " + full + " a few words " + full},
		},
		Attachments: []*Part{{
			ContentType: "application/x-" + strings.Repeat("a", 45) + "; a=vvvvv",
			Filename:    strings.Repeat("é", 18), // one encoded word
			Data:        []byte("x"),
		}},
	}
	raw := write(t, m)
	for _, l := range strings.Split(string(raw), "\r\n") {
		if len(l) > lineWidth {
			t.Errorf("line of %d characters, limit %d: %q", len(l), lineWidth, l)
		}
	}
	h, leaves := parse(t, raw)
	if h.Get("Subject") != m.Subject || leaves[1].filename != m.Attachments[0].Filename {
		t.Errorf("read back subject %q, file name %q", h.Get("Subject"), leaves[1].filename)
	}
}

func TestInvalid(t *testing.T) {
	base := func() *Message {
		return &Message{From: addr("", "a@b.example"), To: []*mail.Address{addr("", "c@d.example")}}
	}
	for _, tc := range []struct {
		name string
		mod  func(m *Message)
		want error
	}{
		{"no from", func(m *Message) { m.From = nil }, ErrInvalidAddress},
		{"no recipients", func(m *Message) { m.To = nil }, ErrNoRecipients},
		{"nil to", func(m *Message) { m.To = []*mail.Address{nil} }, ErrInvalidAddress},
		{"CRLF in name", func(m *Message) { m.From.Name = "x\r\nBcc: e@vil.example" }, ErrInvalidAddress},
		{"LF in address", func(m *Message) { m.To[0].Address = "c@d.example\nBcc: e@vil.example" }, ErrInvalidAddress},
		{"bracket in address", func(m *Message) { m.To[0].Address = "c@d.example>, <e@vil.example" }, ErrInvalidAddress},
		{"comma in address", func(m *Message) { m.To[0].Address = "a@b.example,c@d.example" }, ErrInvalidAddress},
		{"semicolon in address", func(m *Message) { m.To[0].Address = "a@b.example;c@d.example" }, ErrInvalidAddress},
		{"long local part", func(m *Message) { m.To[0].Address = strings.Repeat("x", 65) + "@example.com" }, ErrInvalidAddress},
		{"long address", func(m *Message) { m.To[0].Address = "x@" + strings.Repeat("d.", 130) + "com" }, ErrInvalidAddress},
		{"RTL override in address", func(m *Message) { m.To[0].Address = "admin\u202etxt.exe@example.com" }, ErrInvalidAddress},
		{"NBSP in address", func(m *Message) { m.To[0].Address = "a\u00a0b@example.com" }, ErrInvalidAddress},
		{"NEL in address", func(m *Message) { m.To[0].Address = "a\u0085b@example.com" }, ErrInvalidAddress},
		{"quote in address", func(m *Message) { m.To[0].Address = `"c@d.example>"@vil.example` }, ErrInvalidAddress},
		{"backslash in address", func(m *Message) { m.To[0].Address = `c\@vil.example` }, ErrInvalidAddress},
		{"no at", func(m *Message) { m.To[0].Address = "nobody" }, ErrInvalidAddress},
		{"space", func(m *Message) { m.To[0].Address = "a b@c.example" }, ErrInvalidAddress},
		{"NUL", func(m *Message) { m.To[0].Address = "a\x00@c.example" }, ErrInvalidAddress},
		{"bad IDNA", func(m *Message) { m.To[0].Address = "a@x\u200d.example" }, ErrInvalidAddress},
		{"bad UTF-8 name", func(m *Message) { m.From.Name = "\xff" }, ErrInvalidAddress},
		{"CRLF in subject", func(m *Message) { m.Subject = "hi\r\nBcc: e@vil.example" }, ErrInvalidHeader},
		{"bare CR in subject", func(m *Message) { m.Subject = "hi\rthere" }, ErrInvalidHeader},
		{"bad UTF-8 subject", func(m *Message) { m.Subject = "\xc3" }, ErrInvalidHeader},
		{"CRLF in extra value", func(m *Message) {
			m.Header = textproto.MIMEHeader{"X-A": {"v\r\nBcc: e@vil.example"}}
		}, ErrInvalidHeader},
		{"colon in extra name", func(m *Message) { m.Header = textproto.MIMEHeader{"X:A": {"v"}} }, ErrInvalidHeader},
		{"space in extra name", func(m *Message) { m.Header = textproto.MIMEHeader{"X A": {"v"}} }, ErrInvalidHeader},
		{"empty extra name", func(m *Message) { m.Header = textproto.MIMEHeader{"": {"v"}} }, ErrInvalidHeader},
		{"reserved Bcc", func(m *Message) { m.Header = textproto.MIMEHeader{"bcc": {"e@vil.example"}} }, ErrInvalidHeader},
		{"reserved Content-Type", func(m *Message) {
			m.Header = textproto.MIMEHeader{"Content-Type": {"text/html"}}
		}, ErrInvalidHeader},
		{"reserved Message-ID", func(m *Message) { m.Header = textproto.MIMEHeader{"Message-ID": {"<x@y>"}} }, ErrInvalidHeader},
		{"bad message ID", func(m *Message) { m.MessageID = "x>\r\nBcc: e@vil.example" }, ErrInvalidHeader},
		{"message ID without at", func(m *Message) { m.MessageID = "abc" }, ErrInvalidHeader},
		{"bad reference", func(m *Message) { m.References = []string{"a b@c"} }, ErrInvalidHeader},
		{"inline without HTML", func(m *Message) { m.Inline = []*Part{{ContentID: "a@b"}} }, ErrMissingContentID},
		{"inline without ID", func(m *Message) { m.HTML = "x"; m.Inline = []*Part{{}} }, ErrMissingContentID},
		{"bad content ID", func(m *Message) { m.HTML = "x"; m.Inline = []*Part{{ContentID: "a@b>"}} }, ErrInvalidHeader},
		{"multipart part", func(m *Message) { m.Attachments = []*Part{{ContentType: "multipart/mixed"}} }, ErrUnsupportedType},
		{"message part", func(m *Message) { m.Attachments = []*Part{{ContentType: "message/rfc822"}} }, ErrUnsupportedType},
		{"bad content type", func(m *Message) { m.Attachments = []*Part{{ContentType: "text/plain;\r\nX: y"}} }, ErrInvalidHeader},
		{"CRLF in file name", func(m *Message) {
			m.Attachments = []*Part{{Filename: "a\r\nContent-Type: text/html"}}
		}, ErrInvalidHeader},
		{"reserved part field", func(m *Message) {
			m.Attachments = []*Part{{Header: textproto.MIMEHeader{"Content-Disposition": {"inline"}}}}
		}, ErrInvalidHeader},
		{"nil part", func(m *Message) { m.Attachments = []*Part{nil} }, ErrInvalidHeader},
		{"RLO in file name", func(m *Message) { m.Attachments = []*Part{{Filename: "invoice\u202efdp.exe"}} }, ErrInvalidHeader},
		{"isolate in file name", func(m *Message) { m.Attachments = []*Part{{Filename: "a\u2067b.txt"}} }, ErrInvalidHeader},
		{"NEL in file name", func(m *Message) { m.Attachments = []*Part{{Filename: "a\u0085b.txt"}} }, ErrInvalidHeader},
		{"CSI in subject", func(m *Message) { m.Subject = "a\u009b2Jb" }, ErrInvalidHeader},
		{"line separator in name", func(m *Message) { m.From.Name = "a\u2028b" }, ErrInvalidAddress},
		{"RLO in name", func(m *Message) { m.From.Name = "support@bank.example\u202e" }, ErrInvalidAddress},
		{"RLO in subject", func(m *Message) { m.Subject = "invoice \u202efdp.exe" }, ErrInvalidHeader},
		{"RLE in subject", func(m *Message) { m.Subject = "Pay \u202b100 USD to Bob\u202c" }, ErrInvalidHeader},
		{"RLO in extra field", func(m *Message) { m.Header = textproto.MIMEHeader{"Organization": {"Acme \u202ecod.knaB"}} }, ErrInvalidHeader},
		{"encoded name parameter", func(m *Message) {
			m.Attachments = []*Part{{ContentType: `application/octet-stream; name="=?utf-8?q?invoice=E2=80=AEfdp.exe?="`}}
		}, ErrInvalidHeader},
	} {
		m := base()
		tc.mod(m)
		var b bytes.Buffer
		_, err := m.WriteTo(&b)
		if !errors.Is(err, tc.want) {
			t.Errorf("%s: got %v, want %v", tc.name, err, tc.want)
		}
		if b.Len() != 0 {
			t.Errorf("%s: wrote %d bytes before failing", tc.name, b.Len())
		}
	}
}

func TestEnvelope(t *testing.T) {
	m := &Message{
		From: addr("", "from@example.com"),
		To:   []*mail.Address{addr("", "a@example.com"), addr("", "b@bücher.example")},
		Cc:   []*mail.Address{addr("", "a@EXAMPLE.com"), addr("", "A@example.com")},
		Bcc:  []*mail.Address{addr("", "hidden@example.com"), addr("", "b@bücher.example")},
	}
	from, to, err := m.Envelope()
	if err != nil {
		t.Fatal(err)
	}
	want := []string{"a@example.com", "b@xn--bcher-kva.example", "A@example.com", "hidden@example.com"}
	if from != "from@example.com" || strings.Join(to, ",") != strings.Join(want, ",") {
		t.Errorf("Envelope = %q, %q", from, to)
	}
	m.Sender = addr("", "sender@example.com")
	if from, _, _ := m.Envelope(); from != "sender@example.com" {
		t.Errorf("from with Sender = %q", from)
	}
	m.To = append(m.To, addr("", `"odd.."@example.com`))
	if _, _, err := m.Envelope(); !errors.Is(err, ErrInvalidAddress) {
		t.Errorf("quoted input: %v", err)
	}
	m.To[len(m.To)-1] = addr("", `odd..dots@example.com`)
	if _, to, err := m.Envelope(); err != nil || to[2] != `"odd..dots"@example.com` {
		t.Errorf("quoting: %q, %v", to, err)
	}
	if _, _, err := (&Message{From: m.From}).Envelope(); !errors.Is(err, ErrNoRecipients) {
		t.Errorf("no recipients: %v", err)
	}
}

func TestNeedsSMTPUTF8(t *testing.T) {
	m := &Message{From: addr("Zoë", "zoe@exämple.com"), To: []*mail.Address{addr("", "a@b.example")}}
	if m.NeedsSMTPUTF8() {
		t.Error("ASCII local parts need SMTPUTF8")
	}
	m.Bcc = []*mail.Address{addr("", "josé@example.com")}
	if !m.NeedsSMTPUTF8() {
		t.Error("UTF-8 local part does not need SMTPUTF8")
	}
	_, to, err := m.Envelope()
	if err != nil || to[1] != "josé@example.com" {
		t.Errorf("Envelope = %q, %v", to, err)
	}
	m.Bcc = nil
	m.To = append(m.To, addr("", "josé@example.com"))
	raw := write(t, m)
	h, _ := parse(t, raw)
	if l, err := h.AddressList("To"); err != nil || l[1].Address != "josé@example.com" {
		t.Errorf("To = %v, %v", l, err)
	}
}

func TestPartErrors(t *testing.T) {
	boom := errors.New("boom")
	m := &Message{From: addr("", "a@b.example"), To: []*mail.Address{addr("", "c@d.example")}}
	m.Attachments = []*Part{{Filename: "x", Open: func() (io.ReadCloser, error) { return nil, boom }}}
	if _, err := m.WriteTo(io.Discard); !errors.Is(err, boom) || !strings.Contains(err.Error(), `"x"`) {
		t.Errorf("Open error: %v", err)
	}
	m.Attachments[0].Open = func() (io.ReadCloser, error) {
		return io.NopCloser(io.MultiReader(strings.NewReader("abc"), errReader{boom})), nil
	}
	if _, err := m.WriteTo(io.Discard); !errors.Is(err, boom) {
		t.Errorf("Read error: %v", err)
	}
	closed := false
	m.Attachments[0].Open = func() (io.ReadCloser, error) {
		return closer{strings.NewReader("abc"), &closed, boom}, nil
	}
	if _, err := m.WriteTo(io.Discard); !errors.Is(err, boom) || !closed {
		t.Errorf("Close error: %v (closed %v)", err, closed)
	}
	m.Attachments[0].Open = func() (io.ReadCloser, error) {
		return closer{strings.NewReader("abc"), &closed, nil}, nil
	}
	if _, err := m.WriteTo(errWriter{boom}); !errors.Is(err, boom) {
		t.Errorf("write error: %v", err)
	}
}

type errReader struct{ err error }

func (e errReader) Read([]byte) (int, error) { return 0, e.err }

type errWriter struct{ err error }

func (e errWriter) Write([]byte) (int, error) { return 0, e.err }

type closer struct {
	io.Reader
	closed *bool
	err    error
}

func (c closer) Close() error { *c.closed = true; return c.err }

func TestAttachFile(t *testing.T) {
	dir := t.TempDir()
	path := filepath.Join(dir, "report.txt")
	if err := os.WriteFile(path, []byte("crash report\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	p, err := AttachFile(path)
	if err != nil {
		t.Fatal(err)
	}
	m := &Message{From: addr("", "a@b.example"), To: []*mail.Address{addr("", "c@d.example")}, Attachments: []*Part{p}}
	_, leaves := parse(t, write(t, m))
	if len(leaves) != 2 || leaves[1].filename != "report.txt" || leaves[1].body != "crash report\n" || leaves[1].mediaType != "text/plain" {
		t.Errorf("leaves = %+v", leaves)
	}
	if _, err := AttachFile(dir); err == nil {
		t.Error("AttachFile of a directory succeeded")
	}
	if _, err := AttachFile(filepath.Join(dir, "missing")); !errors.Is(err, os.ErrNotExist) {
		t.Errorf("missing file: %v", err)
	}
}

func TestGenerateID(t *testing.T) {
	a, err := GenerateID("exämple.com")
	if err != nil || !strings.HasSuffix(a, "@xn--exmple-cua.com") || len(a) != 32+1+len("xn--exmple-cua.com") {
		t.Errorf("GenerateID = %q, %v", a, err)
	}
	b, _ := GenerateID("")
	if !strings.HasSuffix(b, "@localhost") || a[:32] == b[:32] {
		t.Errorf("GenerateID(\"\") = %q", b)
	}
	if _, err := GenerateID("a b"); err == nil {
		t.Error("GenerateID with a space succeeded")
	}
}

func TestEncodeWordLimits(t *testing.T) {
	for _, s := range []string{"ééééééééééééééééééééééééééééééééééééééééé", "你好你好你好你好你好你好你好你好你好你好你好你好你好你好", "a b c d"} {
		for _, b := range []bool{false, true} {
			for n := minWord; n <= maxWord; n++ {
				rest := s
				var out strings.Builder
				for rest != "" {
					var w string
					w, rest = encodeWord(rest, n, b)
					if len(w) > n && len([]rune(s)) > 1 {
						t.Fatalf("word %q longer than %d", w, n)
					}
					out.WriteString(w)
				}
				if got := decodeHeader(t, out.String()); got != s {
					t.Errorf("round trip %q -> %q", s, got)
				}
			}
		}
	}
}

func TestUnsupportedTypeMatchesErrUnsupported(t *testing.T) {
	if !errors.Is(ErrUnsupportedType, errors.ErrUnsupported) {
		t.Error("ErrUnsupportedType does not match errors.ErrUnsupported")
	}
}
