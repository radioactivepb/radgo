package sftp_test

import (
	"bytes"
	"crypto/rand"
	"errors"
	"io"
	"net"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"git.radon.win/radon/radgo/radlib/net/sftp"
	"git.radon.win/radon/radgo/radlib/net/ssh"
)

// keyDir is the directory internal/interop/sshd.py wrote its keys to.
var keyDir = os.Getenv("SSH_TEST_KEYS")

func dial(t *testing.T, user string, auth ...ssh.AuthMethod) (*ssh.Client, error) {
	t.Helper()
	conn, err := net.DialTimeout("tcp", os.Getenv("SSH_TEST_ADDR"), 5*time.Second)
	if err != nil {
		t.Fatal(err)
	}
	conn.SetDeadline(time.Now().Add(90 * time.Second))
	var hostPubs [][]byte
	for _, n := range []string{"host_ed", "host_rsa", "host_ec"} {
		b, _ := os.ReadFile(keyDir + "/" + n + ".pub")
		k, err := ssh.ParseAuthorizedKey(string(b))
		if err != nil {
			t.Fatal(err)
		}
		hostPubs = append(hostPubs, k.Marshal())
	}
	cfg := &ssh.ClientConfig{User: user, Auth: auth, HostKeyCallback: func(h string, _ net.Addr, k ssh.PublicKey) error {
		for _, p := range hostPubs {
			if bytes.Equal(p, k.Marshal()) {
				return nil
			}
		}
		return errors.New("unknown host key")
	}}
	c, err := ssh.NewClient(conn, "localhost", cfg)
	if err != nil {
		conn.Close()
	}
	return c, err
}

func run(t *testing.T, c *ssh.Client, cmd string, stdin []byte) (out, errOut []byte, status int) {
	t.Helper()
	ch, err := c.OpenSession()
	if err != nil {
		t.Fatal(err)
	}
	if err := ch.Exec(cmd); err != nil {
		t.Fatal(err)
	}
	done := make(chan struct{})
	go func() {
		defer close(done)
		errOut, _ = io.ReadAll(ch.Stderr())
	}()
	go func() {
		if stdin != nil {
			if _, err := ch.Write(stdin); err != nil {
				t.Error(err)
			}
		}
		ch.CloseWrite()
	}()
	out, err = io.ReadAll(ch)
	if err != nil {
		t.Fatal(err)
	}
	<-done
	status, err = ch.Wait()
	if err != nil {
		t.Fatal(err)
	}
	ch.Close()
	return
}

// TestInterop runs the ssh and sftp clients against a real server: every
// private key format, the three authentication methods, large transfers in
// both directions and the SFTP operations. Start internal/interop/sshd.py
// and set SSH_TEST_ADDR and SSH_TEST_KEYS; see internal/interop/README.md.
func TestInterop(t *testing.T) {
	if os.Getenv("SSH_TEST_ADDR") == "" || keyDir == "" {
		t.Skip("SSH_TEST_ADDR and SSH_TEST_KEYS not set")
	}
	// Every key format and type.
	files, _ := filepath.Glob(keyDir + "/u_*")
	n := 0
	for _, f := range files {
		if strings.HasSuffix(f, ".pub") {
			continue
		}
		data, _ := os.ReadFile(f)
		var pass []byte
		enc := strings.HasSuffix(f, "enc")
		if enc {
			if _, err := ssh.ParsePrivateKey(data, nil); !errors.Is(err, ssh.ErrPassphraseRequired) {
				t.Errorf("%s: no passphrase: %v", f, err)
			}
			if _, err := ssh.ParsePrivateKey(data, []byte("wrong")); err == nil {
				t.Errorf("%s: wrong passphrase accepted", f)
			}
			pass = []byte("secret")
		}
		s, err := ssh.ParsePrivateKey(data, pass)
		if err != nil {
			t.Errorf("%s: %v", f, err)
			continue
		}
		user := strings.SplitN(filepath.Base(f), ".", 2)[0]
		c, err := dial(t, user, ssh.PublicKeys(s))
		if err != nil {
			t.Errorf("%s: %v", f, err)
			continue
		}
		out, _, st := run(t, c, "echo hi "+user, nil)
		if string(out) != "hi "+user+"\n" || st != 0 {
			t.Errorf("%s: echo: %q %d", f, out, st)
		}
		c.Close()
		n++
	}
	t.Logf("%d key files ok", n)

	// A key the server does not know, then the right password.
	other, _ := os.ReadFile(keyDir + "/u_ed")
	so, _ := ssh.ParsePrivateKey(other, nil)
	if _, err := dial(t, "pw", ssh.PublicKeys(so), ssh.Password("nope")); err == nil {
		t.Error("wrong password accepted")
	} else {
		var ae *ssh.AuthError
		if !errors.As(err, &ae) {
			t.Errorf("wrong password: %v", err)
		}
	}
	if c, err := dial(t, "kbd", ssh.KeyboardInteractive(func(name, instr string, prompts []string, echo []bool) ([]string, error) {
		if len(prompts) != 1 || prompts[0] != "Code: " {
			t.Errorf("prompts %q", prompts)
		}
		return []string{"1234"}, nil
	})); err != nil {
		t.Errorf("kbd: %v", err)
	} else {
		c.Close()
	}
	c, err := dial(t, "pw", ssh.PublicKeys(so), ssh.Password("hunter2"))
	if err != nil {
		t.Fatal(err)
	}
	defer c.Close()
	t.Logf("%+v", c.Info())

	// Large output, exit status, stderr.
	const N = 20_000_000
	out, eo, st := run(t, c, "big 20000000", nil)
	if len(out) != N || st != 7 || string(eo) != "done\n" {
		t.Fatalf("big: %d bytes, status %d, stderr %q", len(out), st, eo)
	}
	for i := 0; i < N; i += 997 {
		if out[i] != byte(i) {
			t.Fatalf("big: byte %d = %d", i, out[i])
		}
	}
	// Large input echoed back.
	in := bytes.Repeat([]byte("0123456789abcdef\n"), 200000)
	out, _, st = run(t, c, "cat", in)
	if !bytes.Equal(out, in) || st != 0 {
		t.Fatalf("cat: %d bytes back of %d, status %d", len(out), len(in), st)
	}
	_, eo, st = run(t, c, "nope", nil)
	if st != 127 || string(eo) != "unknown\n" {
		t.Fatalf("nope: %d %q", st, eo)
	}

	// SFTP.
	ch, err := c.OpenSession()
	if err != nil {
		t.Fatal(err)
	}
	if err := ch.Subsystem("sftp"); err != nil {
		t.Fatal(err)
	}
	sc, err := sftp.NewClient(ch)
	if err != nil {
		t.Fatal(err)
	}
	defer sc.Close()
	t.Logf("sftp version %d ext %v", sc.Version, sc.Ext)
	sc.Remove("/dir/b.bin")
	sc.Remove("/dir/a.bin")
	sc.Rmdir("/dir")
	if err := sc.Mkdir("/dir", 0o755); err != nil {
		t.Fatal(err)
	}
	data := make([]byte, 9_000_001)
	rand.Read(data)
	h, err := sc.Open("/dir/a.bin", sftp.FlagWrite|sftp.FlagCreate|sftp.FlagTrunc, &sftp.Attrs{Flags: sftp.AttrPermissions, Perm: 0o640})
	if err != nil {
		t.Fatal(err)
	}
	if n, err := sc.Upload(h, 0, bytes.NewReader(data)); err != nil || n != int64(len(data)) {
		t.Fatalf("upload: %d %v", n, err)
	}
	if a, err := sc.Fstat(h); err != nil || a.Size != uint64(len(data)) {
		t.Fatalf("fstat: %+v %v", a, err)
	}
	if err := sc.CloseHandle(h); err != nil {
		t.Fatal(err)
	}
	disk, _ := os.ReadFile(keyDir + "/root/dir/a.bin")
	if !bytes.Equal(disk, data) {
		t.Fatalf("uploaded file differs on disk (%d bytes)", len(disk))
	}
	a, err := sc.Stat("/dir/a.bin")
	if err != nil || a.Size != uint64(len(data)) || !a.IsRegular() || a.IsDir() || a.Perm&0o777 != 0o640 {
		t.Fatalf("stat: %+v %v", a, err)
	}
	if a, err := sc.Stat("/dir"); err != nil || !a.IsDir() {
		t.Fatalf("stat dir: %+v %v", a, err)
	}
	if err := sc.Rename("/dir/a.bin", "/dir/b.bin"); err != nil {
		t.Fatal(err)
	}
	var se *sftp.StatusError
	if _, err := sc.Stat("/dir/a.bin"); !errors.As(err, &se) || se.Code != sftp.StatusNoSuchFile {
		t.Fatalf("stat missing: %v", err)
	}
	h, err = sc.Open("/dir/b.bin", sftp.FlagRead, nil)
	if err != nil {
		t.Fatal(err)
	}
	var got bytes.Buffer
	if n, err := sc.Download(h, 0, -1, &got); err != nil || n != int64(len(data)) || !bytes.Equal(got.Bytes(), data) {
		t.Fatalf("download: %d %v", n, err)
	}
	got.Reset()
	if n, err := sc.Download(h, 1000, 123457, &got); err != nil || n != 123457 || !bytes.Equal(got.Bytes(), data[1000:1000+123457]) {
		t.Fatalf("ranged download: %d %v", n, err)
	}
	if b, err := sc.ReadAt(h, uint64(len(data))-5, 100); err != nil || !bytes.Equal(b, data[len(data)-5:]) {
		t.Fatalf("ReadAt tail: %d %v", len(b), err)
	}
	sc.CloseHandle(h)
	dh, err := sc.OpenDir("/dir")
	if err != nil {
		t.Fatal(err)
	}
	var names []string
	for {
		es, err := sc.ReadDir(dh)
		for _, e := range es {
			if e.Name != "." && e.Name != ".." {
				names = append(names, e.Name)
			}
		}
		if err != nil || len(es) == 0 {
			break
		}
	}
	sc.CloseHandle(dh)
	if len(names) != 1 || names[0] != "b.bin" {
		t.Fatalf("readdir: %q", names)
	}
	if p, err := sc.RealPath("/dir/../dir/./b.bin"); err != nil || p != "/dir/b.bin" {
		t.Fatalf("realpath: %q %v", p, err)
	}
	if err := sc.Remove("/dir/b.bin"); err != nil {
		t.Fatal(err)
	}
	if err := sc.Rmdir("/dir"); err != nil {
		t.Fatal(err)
	}
}
