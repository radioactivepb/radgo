package ftp

import (
	"bufio"
	"bytes"
	"context"
	"errors"
	"fmt"
	"io"
	"net"
	"net/url"
	"strconv"
	"strings"
	"sync"
	"testing"
	"time"
)

// fakeServer is a minimal in-process FTP server on 127.0.0.1.
type fakeServer struct {
	ln    net.Listener
	files map[string][]byte
	mu    sync.Mutex
	log   []string
	wg    sync.WaitGroup
}

func newFakeServer(t *testing.T, files map[string][]byte) *fakeServer {
	t.Helper()
	ln, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	fs := &fakeServer{ln: ln, files: files}
	fs.wg.Add(1)
	go func() {
		defer fs.wg.Done()
		for {
			c, err := ln.Accept()
			if err != nil {
				return
			}
			fs.wg.Add(1)
			go func() {
				defer fs.wg.Done()
				fs.serve(c)
			}()
		}
	}()
	t.Cleanup(func() { ln.Close(); fs.wg.Wait() })
	return fs
}

func (fs *fakeServer) url(path string) *url.URL {
	u, _ := url.Parse("ftp://" + fs.ln.Addr().String() + path)
	return u
}

func (fs *fakeServer) commands() []string {
	fs.mu.Lock()
	defer fs.mu.Unlock()
	return append([]string(nil), fs.log...)
}

func (fs *fakeServer) serve(c net.Conn) {
	defer c.Close()
	br := bufio.NewReader(c)
	say := func(f string, a ...any) { fmt.Fprintf(c, f+"\r\n", a...) }
	say("220 fake ready")
	var dl net.Listener
	var rest int64
	defer func() {
		if dl != nil {
			dl.Close()
		}
	}()
	accept := func() net.Conn {
		if dl == nil {
			return nil
		}
		dc, err := dl.Accept()
		dl.Close()
		dl = nil
		if err != nil {
			return nil
		}
		return dc
	}
	for {
		line, err := br.ReadString('\n')
		if err != nil {
			return
		}
		line = strings.TrimRight(line, "\r\n")
		verb, arg, _ := strings.Cut(line, " ")
		verb = strings.ToUpper(verb)
		fs.mu.Lock()
		fs.log = append(fs.log, line)
		fs.mu.Unlock()
		switch verb {
		case "USER":
			say("331 password please")
		case "PASS":
			if arg == "secret" || arg == "ftp@example.com" {
				say("230 welcome")
			} else {
				say("530 bad password")
			}
		case "PWD":
			say(`257 "/"`)
		case "TYPE", "CWD":
			say("200 ok")
		case "EPSV", "PASV":
			var err error
			dl, err = net.Listen("tcp", "127.0.0.1:0")
			if err != nil {
				say("425 no")
				continue
			}
			p := dl.Addr().(*net.TCPAddr).Port
			if verb == "EPSV" {
				say("229 Entering Extended Passive Mode (|||%d|)", p)
			} else {
				say("227 Entering Passive Mode (127,0,0,1,%d,%d)", p>>8, p&255)
			}
		case "SIZE":
			if d, ok := fs.files[arg]; ok {
				say("213 %d", len(d))
			} else {
				say("550 no such file")
			}
		case "REST":
			rest, _ = strconv.ParseInt(arg, 10, 64)
			say("350 restarting")
		case "RETR":
			d, ok := fs.files[arg]
			if !ok {
				say("550 no such file")
				continue
			}
			dc := accept()
			if dc == nil {
				say("425 no data connection")
				continue
			}
			say("150 opening")
			dc.Write(d[min(rest, int64(len(d))):])
			dc.Close()
			rest = 0
			say("226 done")
		case "LIST", "NLST":
			dc := accept()
			if dc == nil {
				say("425 no data connection")
				continue
			}
			say("150 opening")
			for name, d := range fs.files {
				if verb == "LIST" {
					fmt.Fprintf(dc, "-rw-r--r-- 1 u g %d Jan 01 00:00 %s\r\n", len(d), name)
				} else {
					fmt.Fprintf(dc, "%s\r\n", name)
				}
			}
			dc.Close()
			say("226 done")
		case "STOR", "APPE":
			dc := accept()
			if dc == nil {
				say("425 no data connection")
				continue
			}
			say("150 ok to send")
			data, _ := io.ReadAll(dc)
			dc.Close()
			fs.mu.Lock()
			if verb == "APPE" {
				fs.files[arg] = append(fs.files[arg], data...)
			} else {
				fs.files[arg] = data
			}
			fs.mu.Unlock()
			say("226 stored")
		case "QUIT":
			say("221 bye")
			return
		default:
			say("502 not implemented")
		}
	}
}

func (fs *fakeServer) file(name string) []byte {
	fs.mu.Lock()
	defer fs.mu.Unlock()
	return fs.files[name]
}

func TestDownload(t *testing.T) {
	for _, tc := range []struct {
		name     string
		noEPSV   bool
		wantVerb string
	}{{"EPSV", false, "EPSV"}, {"PASV", true, "PASV"}} {
		t.Run(tc.name, func(t *testing.T) {
			want := []byte("hello, ftp world\nline two\n")
			fs := newFakeServer(t, map[string][]byte{"hello.txt": want})
			var out bytes.Buffer
			var info []string
			s := &Session{URL: fs.url("/hello.txt"), User: "bob", Pass: "secret", Output: &out,
				DisableEPSV: tc.noEPSV, OnInfo: func(m string) { info = append(info, m) }}
			if err := s.Run(); err != nil {
				t.Fatal(err)
			}
			if !bytes.Equal(out.Bytes(), want) {
				t.Fatalf("got %q want %q", out.Bytes(), want)
			}
			if s.Written != int64(len(want)) {
				t.Errorf("Written = %d", s.Written)
			}
			cmds := strings.Join(fs.commands(), "|")
			if !strings.Contains(cmds, tc.wantVerb) || !strings.Contains(cmds, "USER bob") || !strings.Contains(cmds, "RETR hello.txt") {
				t.Errorf("unexpected commands %s", cmds)
			}
			if len(info) == 0 {
				t.Error("no OnInfo messages")
			}
		})
	}
}

func TestSentMasksPassword(t *testing.T) {
	fs := newFakeServer(t, map[string][]byte{"a": []byte("x")})
	var sent []string
	s := &Session{URL: fs.url("/a"), User: "bob", Pass: "secret", OnSent: func(l string) { sent = append(sent, l) }}
	if err := s.Run(); err != nil {
		t.Fatal(err)
	}
	masked := false
	for _, l := range sent {
		if strings.Contains(l, "secret") {
			t.Fatalf("password leaked: %q", l)
		}
		masked = masked || l == "PASS ****"
	}
	if !masked {
		t.Fatalf("no masked PASS line in %q", sent)
	}
}

func TestList(t *testing.T) {
	fs := newFakeServer(t, map[string][]byte{"a.txt": []byte("12345")})
	var out bytes.Buffer
	s := &Session{URL: fs.url("/"), Output: &out}
	if err := s.Run(); err != nil {
		t.Fatal(err)
	}
	got := out.String()
	if !strings.Contains(got, "a.txt") || strings.Contains(got, "\r") {
		t.Fatalf("listing %q (want a.txt, CRLF converted to LF)", got)
	}
	out.Reset()
	s = &Session{URL: fs.url("/"), Output: &out, ListOnly: true}
	if err := s.Run(); err != nil {
		t.Fatal(err)
	}
	if out.String() != "a.txt\n" {
		t.Fatalf("NLST %q", out.String())
	}
}

func TestStore(t *testing.T) {
	fs := newFakeServer(t, map[string][]byte{})
	body := "uploaded\ncontent\n"
	s := &Session{URL: fs.url("/up.txt"), Upload: strings.NewReader(body), UploadSize: int64(len(body))}
	if err := s.Run(); err != nil {
		t.Fatal(err)
	}
	if string(fs.file("up.txt")) != body {
		t.Fatalf("server has %q", fs.file("up.txt"))
	}
	if s.Uploaded != int64(len(body)) {
		t.Errorf("Uploaded = %d", s.Uploaded)
	}
	// CRLF conversion
	s = &Session{URL: fs.url("/crlf.txt"), Upload: strings.NewReader("a\nb\r\nc"), CRLF: true}
	if err := s.Run(); err != nil {
		t.Fatal(err)
	}
	if got := string(fs.file("crlf.txt")); got != "a\r\nb\r\nc" {
		t.Fatalf("crlf upload %q", got)
	}
}

func TestResumeAndRange(t *testing.T) {
	fs := newFakeServer(t, map[string][]byte{"f": []byte("0123456789")})
	var out bytes.Buffer
	s := &Session{URL: fs.url("/f"), Output: &out, ResumeFrom: 4}
	if err := s.Run(); err != nil {
		t.Fatal(err)
	}
	if out.String() != "456789" {
		t.Fatalf("resume got %q", out.String())
	}
	out.Reset()
	s = &Session{URL: fs.url("/f"), Output: &out, ResumeFrom: 10}
	if err := s.Run(); err != nil || out.Len() != 0 {
		t.Fatalf("complete file: %v %q", err, out.String())
	}
	s = &Session{URL: fs.url("/f"), Output: &out, ResumeFrom: 11}
	var e *Error
	if err := s.Run(); !errors.As(err, &e) || e.Code != 36 {
		t.Fatalf("beyond end: %v", err)
	}
}

func TestRange(t *testing.T) {
	fs := newFakeServer(t, map[string][]byte{"f": []byte("0123456789")})
	var out bytes.Buffer
	s := &Session{URL: fs.url("/f"), Output: &out, Range: "2-5"}
	if err := s.Run(); err != nil {
		t.Fatal(err)
	}
	if out.String() != "2345" {
		t.Fatalf("range got %q", out.String())
	}
}

// A Session is reusable: ";type=d" must not stick, and neither must the
// default dialer (which would make the next Run look proxied).
func TestReuse(t *testing.T) {
	fs := newFakeServer(t, map[string][]byte{"f": []byte("data")})
	var out bytes.Buffer
	s := &Session{URL: fs.url("/;type=d"), Output: &out}
	if err := s.Run(); err != nil {
		t.Fatal(err)
	}
	if out.String() != "f\n" || s.ListOnly || s.Dial != nil {
		t.Fatalf("type=d: out %q ListOnly %v Dial set %v", out.String(), s.ListOnly, s.Dial != nil)
	}
	out.Reset()
	s.URL = fs.url("/f")
	if err := s.Run(); err != nil || out.String() != "data" {
		t.Fatalf("second run: %v %q", err, out.String())
	}
}

func TestNoCWDAbsolute(t *testing.T) {
	fs := newFakeServer(t, map[string][]byte{"/abs/f": []byte("data")})
	var out bytes.Buffer
	s := &Session{URL: fs.url("//abs/f"), Output: &out, FTPMethod: "nocwd"}
	if err := s.Run(); err != nil || out.String() != "data" {
		t.Fatalf("%v %q (commands %q)", err, out.String(), fs.commands())
	}
}

// hostileServer answers every connection with what script writes.
func hostileServer(t *testing.T, script func(c net.Conn)) *url.URL {
	t.Helper()
	ln, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	done := make(chan struct{})
	go func() {
		defer close(done)
		c, err := ln.Accept()
		if err != nil {
			return
		}
		defer c.Close()
		go io.Copy(io.Discard, c)
		script(c)
	}()
	t.Cleanup(func() { ln.Close(); <-done })
	u, _ := url.Parse("ftp://" + ln.Addr().String() + "/f")
	return u
}

func TestHostileReplies(t *testing.T) {
	var e *Error
	// continuation lines without end
	u := hostileServer(t, func(c net.Conn) {
		line := []byte("220-" + strings.Repeat("x", 1000) + "\r\n")
		for {
			if _, err := c.Write(line); err != nil {
				return
			}
		}
	})
	if err := (&Session{URL: u}).Run(); !errors.As(err, &e) || e.Code != 56 {
		t.Fatalf("endless reply: %v", err)
	}
	// a line without end
	u = hostileServer(t, func(c net.Conn) {
		chunk := bytes.Repeat([]byte("2"), 64<<10)
		for {
			if _, err := c.Write(chunk); err != nil {
				return
			}
		}
	})
	if err := (&Session{URL: u}).Run(); !errors.As(err, &e) || e.Code != 56 {
		t.Fatalf("endless line: %v", err)
	}
	// junk in the passive replies
	for _, reply := range []string{"229 (", "229 ()", "229 )(", "229 (|||", "229 (\xff\xff)", "227 ", "227 1,2,3", "227 (1,2,3,4,999,1)", "227 (1,2,3,4,5,99999999999999999999)"} {
		for _, noEPSV := range []bool{false, true} {
			u = hostileServer(t, func(c net.Conn) {
				for _, l := range []string{"220 hi", "230 in", "257 /", reply, reply} {
					io.WriteString(c, l+"\r\n")
				}
			})
			if err := (&Session{URL: u, DisableEPSV: noEPSV}).Run(); err == nil {
				t.Fatalf("reply %q accepted", reply)
			}
		}
	}
}

func TestCancel(t *testing.T) {
	// the server greets and then goes silent
	release := make(chan struct{})
	defer close(release)
	u := hostileServer(t, func(c net.Conn) {
		io.WriteString(c, "220 hi\r\n")
		<-release
	})
	ctx, cancel := context.WithCancel(context.Background())
	time.AfterFunc(100*time.Millisecond, cancel)
	start := time.Now()
	err := (&Session{URL: u, Context: ctx}).Run()
	if !errors.Is(err, context.Canceled) || time.Since(start) > 2*time.Second {
		t.Fatalf("err = %v after %v", err, time.Since(start))
	}
}

func TestBlankMethod(t *testing.T) {
	fs := newFakeServer(t, map[string][]byte{})
	if err := (&Session{URL: fs.url("/"), Method: " "}).Run(); err == nil {
		t.Fatal("blank Method accepted")
	}
}

func TestCRLFReaderSmallReads(t *testing.T) {
	got, err := io.ReadAll(iotest1{&crlfReader{r: strings.NewReader("a\n\nb\n")}})
	if err != nil || string(got) != "a\r\n\r\nb\r\n" {
		t.Fatalf("%q %v", got, err)
	}
}

// iotest1 reads one byte at a time.
type iotest1 struct{ r io.Reader }

func (o iotest1) Read(p []byte) (int, error) { return o.r.Read(p[:1]) }

func TestHead(t *testing.T) {
	fs := newFakeServer(t, map[string][]byte{"f": []byte("0123456789")})
	var out bytes.Buffer
	s := &Session{URL: fs.url("/f"), Output: &out, Head: true}
	if err := s.Run(); err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(out.String(), "Content-Length: 10\r\n") {
		t.Fatalf("head output %q", out.String())
	}
}

func TestErrors(t *testing.T) {
	fs := newFakeServer(t, map[string][]byte{"big": make([]byte, 100)})
	var e *Error
	s := &Session{URL: fs.url("/missing")}
	err := s.Run()
	if !errors.As(err, &e) || e.Code != 78 || !strings.HasPrefix(err.Error(), "ftp: ") {
		t.Fatalf("missing file: %v", err)
	}
	s = &Session{URL: fs.url("/big"), MaxFilesize: 10}
	if err := s.Run(); !errors.Is(err, ErrTooLarge) {
		t.Fatalf("too large: %v", err)
	}
	s = &Session{URL: fs.url("/big"), User: "bob", Pass: "wrong"}
	if err := s.Run(); !errors.As(err, &e) || e.Code != 67 {
		t.Fatalf("login: %v", err)
	}
	s = &Session{URL: fs.url("/a%0d%0aDELE%20x")}
	if err := s.Run(); !errors.As(err, &e) || e.Code != 3 {
		t.Fatalf("control chars: %v", err)
	}
}

func TestLFReader(t *testing.T) {
	got, err := io.ReadAll(newLFReader(strings.NewReader("a\r\nb\rc\n")))
	if err != nil || string(got) != "a\nb\nc\n" {
		t.Fatalf("%q %v", got, err)
	}
}

func ExampleSession() {
	u, _ := url.Parse("ftp://ftp.example.com/pub/README")
	var buf bytes.Buffer
	s := &Session{URL: u, Output: &buf}
	if err := s.Run(); err != nil {
		fmt.Println("error:", err)
		return
	}
	fmt.Printf("downloaded %d bytes\n", s.Written)
}
