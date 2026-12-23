package mailmsg

import (
	"bytes"
	"encoding/base64"
	"encoding/json"
	"net/mail"
	"os"
	"os/exec"
	"path/filepath"
	"reflect"
	"strings"
	"testing"
	"time"
)

// pythonFor returns the Python to run interop scripts with, or skips:
// the test runs only with RADLIB_MAILMSG_PYTHON=1 (CI's Linux runner
// sets it). RADLIB_PYTHON names the interpreter; the default is python3.
func pythonFor(t *testing.T) string {
	t.Helper()
	if os.Getenv("RADLIB_MAILMSG_PYTHON") != "1" {
		t.Skip("set RADLIB_MAILMSG_PYTHON=1 to read the output with Python's email package")
	}
	py := os.Getenv("RADLIB_PYTHON")
	if py == "" {
		py = "python3"
	}
	p, err := exec.LookPath(py)
	if err != nil {
		t.Skipf("no %s: %v", py, err)
	}
	return p
}

type pyAddr struct {
	Name string `json:"name"`
	Addr string `json:"addr"`
}

type pyPart struct {
	Type        string `json:"type"`
	Disposition string `json:"disposition"`
	Filename    string `json:"filename"`
	CID         string `json:"cid"`
	Body        string `json:"body"`
}

type pyMessage struct {
	Subject *string  `json:"subject"`
	From    []pyAddr `json:"from"`
	To      []pyAddr `json:"to"`
	Cc      []pyAddr `json:"cc"`
	Bcc     *string  `json:"bcc"`
	Fields  []string `json:"fields"`
	Defects []string `json:"defects"`
	Parts   []pyPart `json:"parts"`

	// SplitsWords is set when this Python adds a space between the
	// encoded words of a display name (see splits_words in reademl.py).
	SplitsWords bool `json:"splits_words"`
}

// TestPythonInterop writes messages and reads them back with Python's
// email package (policy.default), an independent MIME reader: decoded
// subject, names, addresses, file names and part bodies must match, with
// no defects reported but the two expected kinds named below.
func TestPythonInterop(t *testing.T) {
	py := pythonFor(t)
	png := bytes.Repeat([]byte{0x89, 'P', 'N', 'G', 0, 0xff}, 50)
	long := strings.Repeat("Lorem ipsum dolor sit amet, ", 8)
	date := time.Date(2026, 12, 20, 9, 30, 0, 0, time.UTC)
	msgs := []*Message{
		{
			From:    addr("Zoë Tester", "zoe@exämple.com"),
			To:      []*mail.Address{addr(`Bob "the" Builder`, "bob@example.com"), addr("", "c@b.example")},
			Cc:      []*mail.Address{addr("测试 用户", "cc@example.com"), addr(strings.Repeat("Long Name ", 12), "l@example.com"), addr("Smith, John (QA)", "j@example.com")},
			Bcc:     []*mail.Address{addr("Secret", "hidden@example.com")},
			Subject: "Grüße 👋 你好 #18 " + long,
			Date:    date,
			Text:    "café ✓\nline two\n",
			HTML:    "<p><b>Bold</b> " + long + `<img src="cid:dot@example.com"></p>`,
			Inline:  []*Part{{Filename: "dot.png", ContentID: "dot@example.com", Data: png}},
			Attachments: []*Part{
				{Filename: "Résumé 2026.txt", Data: []byte("café ✓")},
				{Filename: strings.Repeat("ünïcödé ", 12) + ".bin", ContentType: "application/x-thing", Data: png},
				{Filename: `quote " and \ back.txt`, ContentType: "text/plain", Data: []byte("q")},
				{Filename: strings.Repeat("a", 90) + ".txt", ContentType: "text/plain", Data: []byte("long ascii")},
			},
		},
		{
			From:    addr("", "a@example.com"),
			To:      []*mail.Address{addr("José", "josé@example.com")},
			Subject: "=?utf-8?q?looks_encoded?= and " + strings.Repeat("x", 100),
			Date:    date,
			HTML:    "<p>only html</p>",
		},
	}
	dir := t.TempDir()
	var paths []string
	var raws [][]byte
	for i, m := range msgs {
		raw := write(t, m)
		p := filepath.Join(dir, "m"+string(rune('0'+i))+".eml")
		if err := os.WriteFile(p, raw, 0o600); err != nil {
			t.Fatal(err)
		}
		paths = append(paths, p)
		raws = append(raws, raw)
	}
	script, err := filepath.Abs(filepath.Join("..", "..", "internal", "interop", "reademl.py"))
	if err != nil {
		t.Fatal(err)
	}
	out, err := exec.Command(py, append([]string{"-I", script}, paths...)...).Output()
	if err != nil {
		t.Fatalf("reademl.py: %v\n%s", err, out)
	}
	lines := strings.Split(strings.TrimSpace(string(out)), "\n")
	if len(lines) != len(msgs) {
		t.Fatalf("got %d results for %d messages:\n%s", len(lines), len(msgs), out)
	}
	for i, m := range msgs {
		var got pyMessage
		if err := json.Unmarshal([]byte(lines[i]), &got); err != nil {
			t.Fatal(err)
		}
		// Two kinds of defect are expected. Python's parser has no RFC
		// 6532 support, so a raw UTF-8 local part is a defect to it. And
		// the Content-Type name parameter of a non-ASCII file name holds
		// RFC 2047 words on purpose (for Outlook), which RFC 2047 does
		// not allow inside a quoted string; Python still decodes it.
		var defects []string
		for _, d := range got.Defects {
			utf8Addr := m.NeedsSMTPUTF8() && (strings.Contains(d, "NonASCIILocalPartDefect") || strings.Contains(d, "UndecodableBytesDefect"))
			nameWord := strings.HasPrefix(d, "Content-Type: InvalidHeaderDefect: ") &&
				(strings.HasSuffix(d, "encoded word inside quoted string") || strings.HasSuffix(d, "missing trailing whitespace after encoded-word"))
			if !utf8Addr && !nameWord {
				defects = append(defects, d)
			}
		}
		if len(defects) > 0 {
			t.Errorf("message %d: Python reports defects %v\n%s", i, defects, raws[i])
		}
		if got.Bcc != nil {
			t.Errorf("message %d: Bcc field %q", i, *got.Bcc)
		}
		if got.Subject == nil || *got.Subject != m.Subject {
			t.Errorf("message %d: subject %v, want %q", i, got.Subject, m.Subject)
		}
		splits := got.SplitsWords
		if splits && i == 0 {
			t.Log("this Python splits display names at encoded words; names compared without spaces")
		}
		check := func(field string, got []pyAddr, want []*mail.Address) {
			if len(got) != len(want) {
				t.Errorf("message %d: %s %v, want %d addresses", i, field, got, len(want))
				return
			}
			for j, w := range want {
				c, err := checkAddress(w)
				if err != nil {
					t.Fatal(err)
				}
				gotName, wantName := got[j].Name, w.Name
				if splits {
					// Only the spaces are in doubt: the rest must match.
					gotName, wantName = strings.ReplaceAll(gotName, " ", ""), strings.ReplaceAll(wantName, " ", "")
				}
				if gotName != wantName || got[j].Addr != c.spec {
					t.Errorf("message %d: %s[%d] = %+v, want %q <%s>", i, field, j, got[j], w.Name, c.spec)
				}
			}
		}
		check("From", got.From, []*mail.Address{m.From})
		check("To", got.To, m.To)
		if len(m.Cc) > 0 {
			check("Cc", got.Cc, m.Cc)
		}
		var want []pyPart
		if m.Text != "" {
			want = append(want, pyPart{Type: "text/plain", Body: lfB64(m.Text)})
		}
		if m.HTML != "" {
			want = append(want, pyPart{Type: "text/html", Body: lfB64(m.HTML)})
		}
		for _, p := range m.Inline {
			want = append(want, pyPart{Type: "image/png", Disposition: "inline", Filename: p.Filename,
				CID: "<" + p.ContentID + ">", Body: base64.StdEncoding.EncodeToString(p.Data)})
		}
		for _, p := range m.Attachments {
			typ := p.ContentType
			if typ == "" {
				typ = "text/plain"
			}
			want = append(want, pyPart{Type: typ, Disposition: "attachment", Filename: p.Filename,
				Body: base64.StdEncoding.EncodeToString(p.Data)})
		}
		if !reflect.DeepEqual(got.Parts, want) {
			t.Errorf("message %d: parts\n%+v\nwant\n%+v", i, got.Parts, want)
		}
	}
}

// lfB64 is s's text as Python's parser returns it: line ends as LF.
func lfB64(s string) string {
	return base64.StdEncoding.EncodeToString([]byte(strings.ReplaceAll(crlf(s), "\r\n", "\n")))
}
