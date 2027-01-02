package ftp

import (
	"bufio"
	"bytes"
	"context"
	"crypto/ecdsa"
	"crypto/elliptic"
	"crypto/rand"
	"crypto/tls"
	"crypto/x509"
	"crypto/x509/pkix"
	"errors"
	"fmt"
	"io"
	"math/big"
	"net"
	"runtime"
	"slices"
	"sort"
	"strconv"
	"strings"
	"sync"
	"testing"
	"time"
)

// fakeServer is a small in-process FTP server on 127.0.0.1.
type fakeServer struct {
	t     *testing.T
	ln    net.Listener
	mu    sync.Mutex
	files map[string][]byte
	dirs  map[string]bool
	log   []string
	conns []net.Conn
	wg    sync.WaitGroup

	// settings, fixed before the first connection
	tls        *tls.Config // AUTH TLS (explicit), or implicit with implicit
	implicit   bool
	refuseEPSV bool
	pasvIP     string // address put in PASV replies; "" is 127,0,0,1
	needAcct   bool
	listCode   int    // reply to LIST/NLST instead of a listing, when set
	activeFrom string // local IP for active data connections; "" is any

	resumed []bool // per TLS data connection: did it resume a session
}

func newFakeServer(t *testing.T, files map[string][]byte, setup func(*fakeServer)) *fakeServer {
	t.Helper()
	ln, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	if files == nil {
		files = map[string][]byte{}
	}
	fs := &fakeServer{t: t, ln: ln, files: files, dirs: map[string]bool{"/": true}}
	if setup != nil {
		setup(fs)
	}
	fs.wg.Add(1)
	go func() {
		defer fs.wg.Done()
		for {
			c, err := ln.Accept()
			if err != nil {
				return
			}
			fs.mu.Lock()
			fs.conns = append(fs.conns, c)
			fs.mu.Unlock()
			fs.wg.Add(1)
			go func() {
				defer fs.wg.Done()
				fs.serve(c)
			}()
		}
	}()
	t.Cleanup(func() {
		ln.Close()
		fs.mu.Lock()
		for _, c := range fs.conns {
			c.Close()
		}
		fs.mu.Unlock()
		fs.wg.Wait()
	})
	return fs
}

func (fs *fakeServer) addr() string { return fs.ln.Addr().String() }

func (fs *fakeServer) commands() []string {
	fs.mu.Lock()
	defer fs.mu.Unlock()
	return append([]string(nil), fs.log...)
}

func (fs *fakeServer) file(name string) []byte {
	fs.mu.Lock()
	defer fs.mu.Unlock()
	return fs.files[name]
}

func (fs *fakeServer) track(c net.Conn) {
	fs.mu.Lock()
	fs.conns = append(fs.conns, c)
	fs.mu.Unlock()
}

func (fs *fakeServer) serve(c net.Conn) {
	defer c.Close()
	if fs.implicit {
		c = tls.Server(c, fs.tls)
	}
	br := bufio.NewReader(c)
	say := func(f string, a ...any) { fmt.Fprintf(c, f+"\r\n", a...) }
	say("220-fake\r\n220 ready")
	var (
		dl      net.Listener
		active  string
		rest    int64
		prot    bool
		cwd     = "/"
		rnfr    string
		user    string
		loginOK bool
	)
	defer func() {
		if dl != nil {
			dl.Close()
		}
	}()
	abs := func(p string) string {
		if strings.HasPrefix(p, "/") {
			return p
		}
		if cwd == "/" {
			return "/" + p
		}
		return cwd + "/" + p
	}
	// data opens the data connection after the 150 reply.
	data := func() net.Conn {
		var dc net.Conn
		var err error
		switch {
		case active != "":
			var d net.Dialer
			if fs.activeFrom != "" {
				d.LocalAddr = &net.TCPAddr{IP: net.ParseIP(fs.activeFrom)}
			}
			dc, err = d.Dial("tcp", active)
			active = ""
		case dl != nil:
			dc, err = dl.Accept()
			dl.Close()
			dl = nil
		default:
			return nil
		}
		if err != nil {
			return nil
		}
		fs.track(dc)
		if prot {
			tc := tls.Server(dc, fs.tls)
			if tc.Handshake() != nil {
				dc.Close()
				return nil
			}
			fs.mu.Lock()
			fs.resumed = append(fs.resumed, tc.ConnectionState().DidResume)
			fs.mu.Unlock()
			return tc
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
		if !loginOK && verb != "USER" && verb != "PASS" && verb != "ACCT" && verb != "AUTH" && verb != "QUIT" {
			say("530 log in first")
			continue
		}
		switch verb {
		case "AUTH":
			if fs.tls == nil || fs.implicit {
				say("502 no TLS")
				continue
			}
			say("234 go ahead")
			c = tls.Server(c, fs.tls)
			br = bufio.NewReader(c)
		case "PBSZ":
			say("200 PBSZ=0")
		case "PROT":
			prot = arg == "P"
			say("200 ok")
		case "USER":
			user = arg
			say("331 password please")
		case "PASS":
			switch {
			case !(user == "bob" && arg == "secret") && !(user == "anonymous" && arg == "anonymous@"):
				say("530 bad password")
			case fs.needAcct:
				say("332 need account")
			default:
				loginOK = true
				say("230 welcome")
			}
		case "ACCT":
			if arg == "dept" {
				loginOK = true
				say("230 welcome")
			} else {
				say("530 bad account")
			}
		case "PWD":
			say(`257 "%s" is current`, strings.ReplaceAll(cwd, `"`, `""`))
		case "CWD":
			if p := abs(arg); fs.isDir(p) {
				cwd = p
				say("250 ok")
			} else {
				say("550 no such directory")
			}
		case "MKD":
			fs.mu.Lock()
			fs.dirs[abs(arg)] = true
			fs.mu.Unlock()
			say(`257 "%s" created`, abs(arg))
		case "RMD":
			if fs.isDir(abs(arg)) {
				fs.mu.Lock()
				delete(fs.dirs, abs(arg))
				fs.mu.Unlock()
				say("250 removed")
			} else {
				say("550 no such directory")
			}
		case "DELE":
			fs.mu.Lock()
			_, ok := fs.files[abs(arg)]
			delete(fs.files, abs(arg))
			fs.mu.Unlock()
			if ok {
				say("250 deleted")
			} else {
				say("550 no such file")
			}
		case "RNFR":
			if fs.file(abs(arg)) != nil {
				rnfr = abs(arg)
				say("350 ready for RNTO")
			} else {
				say("550 no such file")
			}
		case "RNTO":
			fs.mu.Lock()
			fs.files[abs(arg)] = fs.files[rnfr]
			delete(fs.files, rnfr)
			fs.mu.Unlock()
			say("250 renamed")
		case "MDTM":
			if fs.file(abs(arg)) != nil {
				say("213 20240102030405.250")
			} else {
				say("550 no such file")
			}
		case "TYPE", "NOOP":
			say("200 ok")
		case "EPSV", "PASV":
			if verb == "EPSV" && fs.refuseEPSV {
				say("500 what")
				continue
			}
			if dl != nil {
				dl.Close()
			}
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
				ip := "127,0,0,1"
				if fs.pasvIP != "" {
					ip = fs.pasvIP
				}
				say("227 Entering Passive Mode (%s,%d,%d)", ip, p>>8, p&255)
			}
		case "EPRT":
			f := strings.Split(arg, "|")
			if len(f) != 5 {
				say("501 bad EPRT")
				continue
			}
			active = net.JoinHostPort(f[2], f[3])
			say("200 EPRT ok")
		case "SIZE":
			if d := fs.file(abs(arg)); d != nil {
				say("213 %d", len(d))
			} else {
				say("550 no such file")
			}
		case "REST":
			rest, _ = strconv.ParseInt(arg, 10, 64)
			say("350 restarting")
		case "RETR":
			d := fs.file(abs(arg))
			if d == nil {
				say("550 no such file")
				continue
			}
			say("150 opening")
			dc := data()
			if dc == nil {
				say("425 no data connection")
				continue
			}
			_, err := dc.Write(d[min(rest, int64(len(d))):])
			dc.Close()
			rest = 0
			if err != nil {
				say("426 aborted")
			} else {
				say("226 done")
			}
		case "LIST", "NLST":
			if fs.listCode != 0 {
				say("%d no files", fs.listCode)
				continue
			}
			say("150 opening")
			dc := data()
			if dc == nil {
				say("425 no data connection")
				continue
			}
			fs.mu.Lock()
			var names []string
			for name := range fs.files {
				names = append(names, name)
			}
			sort.Strings(names)
			for _, name := range names {
				if verb == "LIST" {
					fmt.Fprintf(dc, "-rw-r--r-- 1 u g %d Jan 01 00:00 %s\r\n", len(fs.files[name]), name[1:])
				} else {
					fmt.Fprintf(dc, "%s\r\n", name[1:])
				}
			}
			fs.mu.Unlock()
			dc.Close()
			say("226 done")
		case "STOR", "APPE":
			say("150 ok to send")
			dc := data()
			if dc == nil {
				say("425 no data connection")
				continue
			}
			b, _ := io.ReadAll(dc)
			dc.Close()
			fs.mu.Lock()
			if verb == "APPE" {
				fs.files[abs(arg)] = append(fs.files[abs(arg)], b...)
			} else {
				fs.files[abs(arg)] = b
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

func (fs *fakeServer) isDir(p string) bool {
	fs.mu.Lock()
	defer fs.mu.Unlock()
	return fs.dirs[p]
}

func dial(t *testing.T, addr string, opt *Options) *Conn {
	t.Helper()
	c, err := Dial(context.Background(), addr, opt)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { c.Close() })
	return c
}

var bob = &Options{User: "bob", Password: "secret"}

func retrieve(t *testing.T, c *Conn, path string, off int64) string {
	t.Helper()
	r, err := c.Retrieve(context.Background(), path, off)
	if err != nil {
		t.Fatal(err)
	}
	b, err := io.ReadAll(r)
	if err != nil {
		t.Fatal(err)
	}
	if err := r.Close(); err != nil {
		t.Fatal(err)
	}
	return string(b)
}

func TestRetrieve(t *testing.T) {
	fs := newFakeServer(t, map[string][]byte{"/hello.txt": []byte("hello\r\nworld\n")}, nil)
	c := dial(t, fs.addr(), bob)
	if got := retrieve(t, c, "hello.txt", 0); got != "hello\r\nworld\n" {
		t.Errorf("got %q", got)
	}
	if got := retrieve(t, c, "/hello.txt", 7); got != "world\n" {
		t.Errorf("from offset 7: %q", got)
	}
	cmds := strings.Join(fs.commands(), "\n")
	if !strings.Contains(cmds, "TYPE I") || !strings.Contains(cmds, "REST 7\nRETR /hello.txt") {
		t.Errorf("commands:\n%s", cmds)
	}
	if strings.Count(cmds, "TYPE I") != 1 {
		t.Errorf("TYPE I sent more than once:\n%s", cmds)
	}
}

func TestLogin(t *testing.T) {
	fs := newFakeServer(t, nil, nil)
	var sent []string
	c := dial(t, fs.addr(), &Options{User: "bob", Password: "secret", OnCommand: func(l string) { sent = append(sent, l) }})
	c.Close()
	if strings.Join(sent, ",") != "USER bob,PASS ****" {
		t.Errorf("OnCommand saw %q", sent)
	}
	_, err := Dial(context.Background(), fs.addr(), &Options{User: "bob", Password: "wrong"})
	var re *ReplyError
	if !errors.As(err, &re) || re.Code != 530 {
		t.Fatalf("bad password: %v", err)
	}
	if strings.Contains(err.Error(), "wrong") {
		t.Errorf("error shows the password: %v", err)
	}
	// anonymous
	c = dial(t, fs.addr(), nil)
	c.Close()
	cmds := fs.commands()
	if !strings.Contains(strings.Join(cmds, ","), "USER anonymous,PASS anonymous@") {
		t.Errorf("anonymous login: %q", cmds)
	}
}

func TestAccount(t *testing.T) {
	fs := newFakeServer(t, nil, func(fs *fakeServer) { fs.needAcct = true })
	var re *ReplyError
	if _, err := Dial(context.Background(), fs.addr(), bob); !errors.As(err, &re) || re.Code != 332 || re.Command != "PASS" {
		t.Fatalf("no account: %v", err)
	}
	var sent []string
	c := dial(t, fs.addr(), &Options{User: "bob", Password: "secret", Account: "dept", OnCommand: func(l string) { sent = append(sent, l) }})
	c.Close()
	if sent[len(sent)-1] != "ACCT ****" {
		t.Errorf("OnCommand saw %q", sent)
	}
}

func TestList(t *testing.T) {
	fs := newFakeServer(t, map[string][]byte{"/a": []byte("1"), "/b": []byte("22")}, nil)
	c := dial(t, fs.addr(), nil)
	lines, err := c.ListLines(context.Background(), "")
	if err != nil || len(lines) != 2 || !strings.HasSuffix(lines[1], " 2 Jan 01 00:00 b") {
		t.Fatalf("List = %q, %v", lines, err)
	}
	names, err := c.NameList(context.Background(), "/")
	if err != nil || strings.Join(names, ",") != "a,b" {
		t.Fatalf("NameList = %q, %v", names, err)
	}
	cmds := strings.Join(fs.commands(), "\n")
	if !strings.Contains(cmds, "TYPE A\nEPSV\nLIST\n") || !strings.Contains(cmds, "NLST /") {
		t.Errorf("commands:\n%s", cmds)
	}
	// a big listing over the limit, then the connection still works
	c2 := dial(t, fs.addr(), &Options{MaxListSize: 10})
	if _, err := c2.ListLines(context.Background(), ""); !errors.Is(err, ErrTooLarge) {
		t.Fatalf("over the limit: %v", err)
	}
	if names, err := c2.NameList(context.Background(), ""); err != nil || len(names) != 2 {
		t.Fatalf("after the limit: %q %v", names, err)
	}
}

func TestListEmpty450(t *testing.T) {
	fs := newFakeServer(t, nil, func(fs *fakeServer) { fs.listCode = 450 })
	c := dial(t, fs.addr(), nil)
	if l, err := c.NameList(context.Background(), ""); err != nil || len(l) != 0 {
		t.Fatalf("450: %q %v", l, err)
	}
	fs2 := newFakeServer(t, nil, func(fs *fakeServer) { fs.listCode = 550 })
	c = dial(t, fs2.addr(), nil)
	var re *ReplyError
	if _, err := c.ListLines(context.Background(), "x"); !errors.As(err, &re) || re.Code != 550 || re.Command != "LIST" {
		t.Fatalf("550: %v", err)
	}
}

func TestStoreAppend(t *testing.T) {
	fs := newFakeServer(t, nil, nil)
	c := dial(t, fs.addr(), bob)
	ctx := context.Background()
	body := strings.Repeat("0123456789", 10000)
	if err := c.Store(ctx, "up.txt", strings.NewReader(body)); err != nil {
		t.Fatal(err)
	}
	if err := c.Append(ctx, "up.txt", strings.NewReader("tail")); err != nil {
		t.Fatal(err)
	}
	if got := string(fs.file("/up.txt")); got != body+"tail" {
		t.Fatalf("stored %d bytes", len(got))
	}
	if n, err := c.Size(ctx, "up.txt"); err != nil || n != int64(len(body)+4) {
		t.Fatalf("Size = %d %v", n, err)
	}
}

type failingReader struct{ n int }

func (f *failingReader) Read(p []byte) (int, error) {
	if f.n > 0 {
		f.n--
		return copy(p, "data"), nil
	}
	return 0, errors.New("disk on fire")
}

func TestStoreSourceError(t *testing.T) {
	fs := newFakeServer(t, nil, nil)
	c := dial(t, fs.addr(), bob)
	err := c.Store(context.Background(), "x", &failingReader{n: 3})
	if err == nil || !strings.Contains(err.Error(), "disk on fire") {
		t.Fatalf("err = %v", err)
	}
	// the control connection is still usable
	if _, err := c.CurrentDir(context.Background()); err != nil {
		t.Fatalf("after a failed upload: %v", err)
	}
}

func TestFileOps(t *testing.T) {
	fs := newFakeServer(t, map[string][]byte{"/f": []byte("x")}, nil)
	c := dial(t, fs.addr(), bob)
	ctx := context.Background()
	if err := c.MakeDir(ctx, `q"d`); err != nil {
		t.Fatal(err)
	}
	if err := c.ChangeDir(ctx, `q"d`); err != nil {
		t.Fatal(err)
	}
	if d, err := c.CurrentDir(ctx); err != nil || d != `/q"d` {
		t.Fatalf("CurrentDir = %q %v", d, err)
	}
	if err := c.ChangeDir(ctx, "/"); err != nil {
		t.Fatal(err)
	}
	if err := c.Rename(ctx, "f", "g"); err != nil {
		t.Fatal(err)
	}
	if fs.file("/g") == nil || fs.file("/f") != nil {
		t.Fatal("rename did not happen")
	}
	if mt, err := c.ModTime(ctx, "g"); err != nil || !mt.Equal(time.Date(2024, 1, 2, 3, 4, 5, 250e6, time.UTC)) {
		t.Fatalf("ModTime = %v %v", mt, err)
	}
	if err := c.Delete(ctx, "g"); err != nil {
		t.Fatal(err)
	}
	if err := c.RemoveDir(ctx, `/q"d`); err != nil {
		t.Fatal(err)
	}
	var re *ReplyError
	if err := c.Delete(ctx, "g"); !errors.As(err, &re) || re.Code != 550 || re.Command != "DELE" || re.Temporary() {
		t.Fatalf("second delete: %v", err)
	}
	if err := c.Rename(ctx, "nope", "x"); !errors.As(err, &re) || re.Command != "RNFR" {
		t.Fatalf("rename missing: %v", err)
	}
	r, err := c.Cmd(ctx, "NOOP")
	if err != nil || r.Code != 200 {
		t.Fatalf("Cmd = %+v %v", r, err)
	}
	if err := c.Quit(ctx); err != nil {
		t.Fatalf("Quit: %v", err)
	}
	if _, err := c.CurrentDir(ctx); !errors.Is(err, ErrClosed) {
		t.Fatalf("after Quit: %v", err)
	}
	if err := c.Close(); !errors.Is(err, ErrClosed) {
		t.Fatalf("Close after Quit: %v", err)
	}
}

func TestRetrieveErrorsKeepConn(t *testing.T) {
	fs := newFakeServer(t, map[string][]byte{"/big": bytes.Repeat([]byte("x"), 8<<20)}, nil)
	c := dial(t, fs.addr(), bob)
	ctx := context.Background()
	var re *ReplyError
	if _, err := c.Retrieve(ctx, "missing", 0); !errors.As(err, &re) || re.Code != 550 {
		t.Fatalf("missing: %v", err)
	}
	r, err := c.Retrieve(ctx, "big", 0)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := c.Size(ctx, "big"); !errors.Is(err, ErrBusy) {
		t.Fatalf("during a transfer: %v", err)
	}
	if _, err := io.ReadFull(r, make([]byte, 100)); err != nil {
		t.Fatal(err)
	}
	if err := r.Close(); err != nil {
		t.Fatalf("early Close: %v", err)
	}
	if err := r.Close(); !errors.Is(err, ErrClosed) {
		t.Fatalf("second Close: %v", err)
	}
	if n, err := c.Size(ctx, "big"); err != nil || n != 8<<20 {
		t.Fatalf("after early close: %d %v", n, err)
	}
}

func TestEPSVRefused(t *testing.T) {
	fs := newFakeServer(t, map[string][]byte{"/f": []byte("data")}, func(fs *fakeServer) {
		fs.refuseEPSV = true
		fs.pasvIP = "10,255,255,1" // ignored: data goes to the control address
	})
	c := dial(t, fs.addr(), nil)
	for range 2 {
		if got := retrieve(t, c, "f", 0); got != "data" {
			t.Fatalf("got %q", got)
		}
	}
	if n := strings.Count(strings.Join(fs.commands(), "\n"), "EPSV"); n != 1 {
		t.Errorf("EPSV sent %d times, want once", n)
	}
	if !strings.Contains(strings.Join(fs.commands(), "\n"), "PASV") {
		t.Error("no PASV")
	}
}

func TestUsePASVAddress(t *testing.T) {
	fs := newFakeServer(t, map[string][]byte{"/f": []byte("data")}, func(fs *fakeServer) { fs.pasvIP = "127,0,0,2" })
	var dialed []string
	d := new(net.Dialer)
	c := dial(t, fs.addr(), &Options{DisableEPSV: true, UsePASVAddress: true,
		Dial: func(ctx context.Context, network, addr string) (net.Conn, error) {
			dialed = append(dialed, addr)
			if strings.HasPrefix(addr, "127.0.0.2:") {
				addr = "127.0.0.1" + addr[len("127.0.0.2"):]
			}
			return d.DialContext(ctx, network, addr)
		}})
	retrieve(t, c, "f", 0)
	if len(dialed) != 2 || !strings.HasPrefix(dialed[1], "127.0.0.2:") {
		t.Errorf("dialed %q", dialed)
	}
}

// With Dial set, data connections go to the host name in addr, so a
// proxy can reach the server.
func TestCustomDialDataHost(t *testing.T) {
	fs := newFakeServer(t, map[string][]byte{"/f": []byte("data")}, nil)
	_, port, _ := net.SplitHostPort(fs.addr())
	var dialed []string
	d := new(net.Dialer)
	opt := &Options{Dial: func(ctx context.Context, network, addr string) (net.Conn, error) {
		dialed = append(dialed, addr)
		h, p, _ := net.SplitHostPort(addr)
		if h != "ftp.test" {
			return nil, errors.New("unexpected host " + h)
		}
		return d.DialContext(ctx, network, net.JoinHostPort("127.0.0.1", p))
	}}
	c := dial(t, "ftp.test:"+port, opt)
	if got := retrieve(t, c, "f", 0); got != "data" {
		t.Fatalf("got %q", got)
	}
	if len(dialed) != 2 {
		t.Errorf("dialed %q", dialed)
	}
}

func TestActive(t *testing.T) {
	fs := newFakeServer(t, map[string][]byte{"/f": []byte("active data")}, nil)
	c := dial(t, fs.addr(), &Options{Active: true})
	if got := retrieve(t, c, "f", 0); got != "active data" {
		t.Fatalf("got %q", got)
	}
	if err := c.Store(context.Background(), "g", strings.NewReader("up")); err != nil {
		t.Fatal(err)
	}
	if string(fs.file("/g")) != "up" {
		t.Fatal("active upload lost")
	}
	if !strings.Contains(strings.Join(fs.commands(), "\n"), "EPRT |1|127.0.0.1|") {
		t.Errorf("commands: %q", fs.commands())
	}
}

// An active data connection from a host other than the server is refused.
func TestActiveWrongPeer(t *testing.T) {
	if runtime.GOOS != "linux" {
		t.Skip("needs 127.0.0.2 on the loopback interface")
	}
	if ln, err := net.Listen("tcp", "127.0.0.2:0"); err != nil {
		t.Skip("cannot use 127.0.0.2:", err)
	} else {
		ln.Close()
	}
	fs := newFakeServer(t, map[string][]byte{"/f": []byte("injected")}, func(fs *fakeServer) { fs.activeFrom = "127.0.0.2" })
	c := dial(t, fs.addr(), &Options{Active: true})
	if _, err := c.Retrieve(context.Background(), "f", 0); !errors.Is(err, ErrProtocol) {
		t.Fatalf("data connection from 127.0.0.2: %v, want ErrProtocol", err)
	}
}

// A server that cannot reach the client in active mode answers 425 on the
// control connection; Retrieve returns it instead of waiting to accept.
func TestActiveNoConnect(t *testing.T) {
	ctx := context.Background()
	for _, final := range []string{"425 cannot open data connection", "550 not now"} {
		addr := scripted(t, "220 hi\r\n", "230 in\r\n", "200 type\r\n", "200 eprt\r\n",
			"150 opening\r\n"+final+"\r\n", "200 noop\r\n")
		c := dial(t, addr, &Options{Active: true})
		_, err := c.Retrieve(ctx, "f", 0)
		var re *ReplyError
		if !errors.As(err, &re) || strconv.Itoa(re.Code) != final[:3] || re.Command != "RETR" {
			t.Fatalf("%s: Retrieve: %v", final, err)
		}
		// the final reply was read: the connection is still in step
		if r, err := c.Cmd(ctx, "NOOP"); err != nil || r.Code != 200 {
			t.Fatalf("%s: NOOP after the failed transfer: %v %v", final, r, err)
		}
	}
}

// Close from another goroutine ends a call that waits on a silent
// server, without waiting for it.
func TestCloseDuringCall(t *testing.T) {
	ctx := context.Background()
	// waiting for a reply
	sent := make(chan struct{})
	addr := scripted(t, "220 hi\r\n", "230 in\r\n") // then silence
	c := dial(t, addr, &Options{OnCommand: func(l string) {
		if l == "NOOP" {
			close(sent)
		}
	}})
	done := make(chan error, 1)
	go func() {
		_, err := c.Cmd(ctx, "NOOP")
		done <- err
	}()
	<-sent
	if err := c.Close(); err != nil {
		t.Fatalf("Close: %v", err)
	}
	if err := <-done; !errors.Is(err, ErrClosed) {
		t.Fatalf("Cmd: %v, want ErrClosed", err)
	}
	if err := c.Close(); !errors.Is(err, ErrClosed) {
		t.Fatalf("second Close: %v", err)
	}

	// waiting for an active data connection
	opening := make(chan struct{})
	addr = scripted(t, "220 hi\r\n", "230 in\r\n", "200 type\r\n", "200 eprt\r\n", "150 opening\r\n")
	c = dial(t, addr, &Options{Active: true, OnReply: func(l string) {
		if strings.HasPrefix(l, "150") {
			close(opening)
		}
	}})
	go func() {
		_, err := c.Retrieve(ctx, "f", 0)
		done <- err
	}()
	<-opening
	c.Close()
	if err := <-done; !errors.Is(err, ErrClosed) {
		t.Fatalf("Retrieve: %v, want ErrClosed", err)
	}
}

func testCert(t *testing.T) (*tls.Config, *x509.CertPool) {
	t.Helper()
	key, err := ecdsa.GenerateKey(elliptic.P256(), rand.Reader)
	if err != nil {
		t.Fatal(err)
	}
	tmpl := &x509.Certificate{
		SerialNumber: big.NewInt(1),
		Subject:      pkix.Name{CommonName: "ftp.test"},
		NotBefore:    time.Now().Add(-time.Hour),
		NotAfter:     time.Now().Add(24 * time.Hour),
		DNSNames:     []string{"ftp.test"},
		IPAddresses:  []net.IP{net.ParseIP("127.0.0.1")},
		KeyUsage:     x509.KeyUsageDigitalSignature,
		ExtKeyUsage:  []x509.ExtKeyUsage{x509.ExtKeyUsageServerAuth},
	}
	der, err := x509.CreateCertificate(rand.Reader, tmpl, tmpl, &key.PublicKey, key)
	if err != nil {
		t.Fatal(err)
	}
	cert, err := x509.ParseCertificate(der)
	if err != nil {
		t.Fatal(err)
	}
	pool := x509.NewCertPool()
	pool.AddCert(cert)
	return &tls.Config{Certificates: []tls.Certificate{{Certificate: [][]byte{der}, PrivateKey: key}}}, pool
}

func TestTLS(t *testing.T) {
	srvCfg, pool := testCert(t)
	for _, mode := range []TLSMode{ExplicitTLS, ImplicitTLS} {
		fs := newFakeServer(t, map[string][]byte{"/f": []byte("secret data")}, func(fs *fakeServer) {
			fs.tls = srvCfg
			fs.implicit = mode == ImplicitTLS
		})
		c := dial(t, fs.addr(), &Options{User: "bob", Password: "secret", TLS: mode, TLSConfig: &tls.Config{RootCAs: pool}})
		if got := retrieve(t, c, "f", 0); got != "secret data" {
			t.Fatalf("mode %d: got %q", mode, got)
		}
		if err := c.Store(context.Background(), "g", strings.NewReader("up")); err != nil {
			t.Fatalf("mode %d: %v", mode, err)
		}
		if names, err := c.NameList(context.Background(), ""); err != nil || len(names) != 2 {
			t.Fatalf("mode %d: NameList %q %v", mode, names, err)
		}
		cmds := strings.Join(fs.commands(), "\n")
		if !strings.Contains(cmds, "PBSZ 0\nPROT P") {
			t.Errorf("mode %d: commands\n%s", mode, cmds)
		}
		// data connections resume the control connection's session, as
		// servers with vsftpd's require_ssl_reuse need
		fs.mu.Lock()
		resumed := append([]bool(nil), fs.resumed...)
		fs.mu.Unlock()
		if len(resumed) != 3 || slices.Contains(resumed, false) {
			t.Errorf("mode %d: data connections resumed: %v", mode, resumed)
		}
		// a certificate that does not verify fails Dial
		if _, err := Dial(context.Background(), fs.addr(), &Options{TLS: mode}); err == nil {
			t.Errorf("mode %d: unverified certificate accepted", mode)
		}
	}
	// a server without AUTH TLS fails an explicit TLS Dial
	fs := newFakeServer(t, nil, nil)
	var re *ReplyError
	if _, err := Dial(context.Background(), fs.addr(), &Options{TLS: ExplicitTLS}); !errors.As(err, &re) || re.Command != "AUTH" {
		t.Fatalf("no AUTH TLS: %v", err)
	}
}

func TestInjection(t *testing.T) {
	fs := newFakeServer(t, map[string][]byte{"/f": []byte("x")}, nil)
	c := dial(t, fs.addr(), nil)
	ctx := context.Background()
	before := len(fs.commands())
	for _, p := range []string{"a\r\nDELE f", "a\nDELE f", "a\x00"} {
		if _, err := c.Retrieve(ctx, p, 0); !errors.Is(err, ErrInvalidArg) {
			t.Errorf("Retrieve(%q): %v", p, err)
		}
		if err := c.Delete(ctx, p); !errors.Is(err, ErrInvalidArg) {
			t.Errorf("Delete(%q): %v", p, err)
		}
		if err := c.Rename(ctx, "f", p); !errors.Is(err, ErrInvalidArg) {
			t.Errorf("Rename(%q): %v", p, err)
		}
		if _, err := c.Cmd(ctx, "NOOP "+p); !errors.Is(err, ErrInvalidArg) {
			t.Errorf("Cmd(%q): %v", p, err)
		}
	}
	if _, err := Dial(ctx, fs.addr(), &Options{User: "x\r\nDELE f"}); !errors.Is(err, ErrInvalidArg) {
		t.Errorf("user name: %v", err)
	}
	for _, l := range fs.commands()[before:] {
		if strings.Contains(l, "DELE") {
			t.Errorf("injected command reached the server: %q", l)
		}
	}
	if fs.file("/f") == nil {
		t.Fatal("file deleted")
	}
	// the connection is still usable
	if _, err := c.CurrentDir(ctx); err != nil {
		t.Fatal(err)
	}
}

// scripted runs a server that sends the lines in script, one per command
// received (the first one right away), then keeps reading.
func scripted(t *testing.T, script ...string) string {
	t.Helper()
	ln, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	done := make(chan struct{})
	t.Cleanup(func() { ln.Close(); <-done })
	go func() {
		defer close(done)
		c, err := ln.Accept()
		if err != nil {
			return
		}
		defer c.Close()
		br := bufio.NewReader(c)
		for i, l := range script {
			if i > 0 {
				if _, err := br.ReadString('\n'); err != nil {
					return
				}
			}
			io.WriteString(c, l)
		}
		io.Copy(io.Discard, br)
	}()
	return ln.Addr().String()
}

// streamer runs a server that writes chunk forever after accepting.
func streamer(t *testing.T, chunk []byte) string {
	t.Helper()
	ln, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	done := make(chan struct{})
	t.Cleanup(func() { ln.Close(); <-done })
	go func() {
		defer close(done)
		c, err := ln.Accept()
		if err != nil {
			return
		}
		defer c.Close()
		for {
			if _, err := c.Write(chunk); err != nil {
				return
			}
		}
	}()
	return ln.Addr().String()
}

func TestHostileReplies(t *testing.T) {
	ctx := context.Background()
	opt := &Options{MaxReplySize: 64 << 10}
	// continuation lines without end
	addr := streamer(t, []byte("220-"+strings.Repeat("x", 1000)+"\r\n"))
	if _, err := Dial(ctx, addr, opt); !errors.Is(err, ErrTooLarge) {
		t.Fatalf("endless reply: %v", err)
	}
	// many empty continuation lines also count
	addr = streamer(t, []byte("\r\n"))
	if _, err := Dial(ctx, addr, opt); err == nil {
		t.Fatalf("endless empty lines accepted")
	}
	// so do they in a reply that ends
	small := &Options{MaxReplySize: 1024}
	c, err := Dial(ctx, scripted(t, "220-x\r\n"+strings.Repeat("\r\n", 1000)+"220 ok\r\n", "230 in\r\n"), small)
	if err == nil {
		c.Close()
	}
	if !errors.Is(err, ErrTooLarge) {
		t.Fatalf("1000 empty lines: %v", err)
	}
	// a line without end
	addr = streamer(t, bytes.Repeat([]byte("2"), 4096))
	if _, err := Dial(ctx, addr, opt); !errors.Is(err, ErrTooLarge) {
		t.Fatalf("endless line: %v", err)
	}
	for _, greet := range []string{"hello\r\n", "22\r\n", "2200 x\r\n", "999 x\r\n", "220x\r\n"} {
		if _, err := Dial(ctx, scripted(t, greet), nil); !errors.Is(err, ErrProtocol) {
			t.Errorf("greeting %q: %v", greet, err)
		}
	}
	// junk in the passive replies
	for _, reply := range []string{"229 (", "229 ()", "229 )(", "229 (|||", "229 (|||0|)", "229 (|||70000|)", "229 (1||22|)", "229 (\xff\xff)",
		"227 ", "227 1,2,3", "227 (1,2,3,4,999,1)", "227 (1,2,3,4,5,99999999999999999999)", "227 (1,2,3,4,0,0)"} {
		addr := scripted(t, "220 hi\r\n", "230 in\r\n", "200 type\r\n", reply+"\r\n", reply+"\r\n")
		c, err := Dial(ctx, addr, &Options{DisableEPSV: reply[:3] == "227"})
		if err != nil {
			t.Fatal(err)
		}
		if _, err := c.Retrieve(ctx, "f", 0); !errors.Is(err, ErrProtocol) {
			t.Errorf("reply %q: %v", reply, err)
		}
		if _, err := c.CurrentDir(ctx); !errors.Is(err, ErrProtocol) {
			t.Errorf("reply %q: connection still used after a malformed reply: %v", reply, err)
		}
		c.Close()
	}
}

func TestCancel(t *testing.T) {
	ln, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	defer ln.Close()
	ctx, cancel := context.WithCancel(context.Background())
	go func() {
		c, err := ln.Accept()
		if err != nil {
			return
		}
		defer c.Close()
		cancel() // the client now waits for a greeting that never comes
		io.Copy(io.Discard, c)
	}()
	if _, err := Dial(ctx, ln.Addr().String(), nil); !errors.Is(err, context.Canceled) {
		t.Fatalf("err = %v, want context.Canceled", err)
	}
}

func TestCancelTransfer(t *testing.T) {
	fs := newFakeServer(t, map[string][]byte{"/big": bytes.Repeat([]byte("x"), 8<<20)}, nil)
	c := dial(t, fs.addr(), nil)
	ctx, cancel := context.WithCancel(context.Background())
	r, err := c.Retrieve(ctx, "big", 0)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := io.ReadFull(r, make([]byte, 10)); err != nil {
		t.Fatal(err)
	}
	cancel()
	_, err = io.Copy(io.Discard, r)
	if !errors.Is(err, context.Canceled) {
		t.Fatalf("read after cancel: %v", err)
	}
	r.Close()
	// a transfer cut by ctx leaves the connection unusable
	if _, err := c.CurrentDir(context.Background()); err == nil {
		t.Fatal("connection usable after a cancelled transfer")
	}
}

func TestSplitAddr(t *testing.T) {
	for in, want := range map[string]string{
		"h":         "h:21",
		"h:2121":    "h:2121",
		"[::1]":     "::1:21",
		"::1":       "::1:21",
		"[::1]:990": "::1:990",
	} {
		h, p, err := splitAddr(in, 21)
		if err != nil || h+":"+p != want {
			t.Errorf("splitAddr(%q) = %q %q %v", in, h, p, err)
		}
	}
	for _, in := range []string{"", "h:x", "h:0", "a:b:c"} {
		if _, _, err := splitAddr(in, 21); err == nil {
			t.Errorf("splitAddr(%q) accepted", in)
		}
	}
}

func TestParsers(t *testing.T) {
	if p := parseEPSV("Entering Extended Passive Mode (|||6446|)"); p != 6446 {
		t.Errorf("EPSV = %d", p)
	}
	if p := parseEPSV("ok (!!!21!)"); p != 21 {
		t.Errorf("EPSV other delimiter = %d", p)
	}
	if ip, p := parsePASV("Entering Passive Mode (192,168,1,2,4,1)"); ip != "192.168.1.2" || p != 1025 {
		t.Errorf("PASV = %s %d", ip, p)
	}
	if ip, p := parsePASV("=192,168,1,2,4,1"); ip != "192.168.1.2" || p != 1025 {
		t.Errorf("PASV without parentheses = %s %d", ip, p)
	}
	for in, want := range map[string]string{`"/"`: "/", `"/a ""b"""`: `/a "b"`, `"/x" is cwd`: "/x",
		`"/data/d"q" is your current location`: `/data/d"q`, // Pure-FTPd
		`"/home".`:                             "/home",
		`"/"is cwd`:                            "/",
		"\"/srv\"\tis the current directory":   "/srv",
	} {
		if got, err := parsePWD(in); err != nil || got != want {
			t.Errorf("parsePWD(%q) = %q %v", in, got, err)
		}
	}
	for _, in := range []string{"no quotes", `"open`} {
		if _, err := parsePWD(in); !errors.Is(err, ErrProtocol) {
			t.Errorf("parsePWD(%q) = %v", in, err)
		}
	}
	if tm, err := parseMDTM("19980101235959"); err != nil || !tm.Equal(time.Date(1998, 1, 1, 23, 59, 59, 0, time.UTC)) {
		t.Errorf("MDTM = %v %v", tm, err)
	}
	if _, err := parseMDTM("1998"); !errors.Is(err, ErrProtocol) {
		t.Errorf("short MDTM: %v", err)
	}
}

func TestReplyParsing(t *testing.T) {
	c := &Conn{maxReply: DefaultMaxReplySize}
	c.br = bufio.NewReader(strings.NewReader("211-Features:\r\n MDTM\r\n211-not the end\r\n211 End\r\n200\r\n"))
	r, err := c.readReply()
	if err != nil || r.Code != 211 || r.Text != "Features:\n MDTM\n211-not the end\nEnd" {
		t.Fatalf("multi-line = %+v %v", r, err)
	}
	if r, err = c.readReply(); err != nil || r.Code != 200 || r.Text != "" {
		t.Fatalf("bare code = %+v %v", r, err)
	}
}

// FuzzReply reads arbitrary server output as replies: errors, never
// panics, and never more than the bound.
func FuzzReply(f *testing.F) {
	f.Add([]byte("220-a\r\n b\r\n220 c\r\n"))
	f.Add([]byte("227 Entering Passive Mode (1,2,3,4,5,6)\r\n"))
	f.Add([]byte("229 (|||6446|)\r\n257 \"/a\"\"b\"\r\n213 20240102030405.250\r\n"))
	f.Fuzz(func(t *testing.T, data []byte) {
		c := &Conn{maxReply: 512}
		c.br = bufio.NewReader(bytes.NewReader(data))
		for range 64 {
			r, err := c.readReply()
			if err != nil {
				break
			}
			if len(r.Text) > 512+64*32 {
				t.Fatalf("reply of %d bytes over the bound", len(r.Text))
			}
			parseEPSV(r.Text)
			parsePASV(r.Text)
			parsePWD(r.Text)
			parseMDTM(r.Text)
		}
	})
}

// N8: a Read on a Retrieve reader after Conn.Close reports ErrClosed, not
// the network's "use of closed network connection".
func TestReaderReadAfterClose(t *testing.T) {
	fs := newFakeServer(t, map[string][]byte{"/f": bytes.Repeat([]byte("x"), 1<<20)}, nil)
	c := dial(t, fs.addr(), bob)
	r, err := c.Retrieve(context.Background(), "f", 0)
	if err != nil {
		t.Fatal(err)
	}
	c.Close()
	if _, err := io.ReadAll(r); !errors.Is(err, ErrClosed) {
		t.Fatalf("Read after Close: %v, want ErrClosed", err)
	}
	if err := r.Close(); !errors.Is(err, ErrClosed) {
		t.Fatalf("reader Close: %v", err)
	}
}
