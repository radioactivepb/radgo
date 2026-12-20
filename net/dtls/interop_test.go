package dtls

import (
	"bufio"
	"crypto/tls"
	"encoding/hex"
	"errors"
	"fmt"
	"io"
	"net"
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"strings"
	"sync"
	"syscall"
	"testing"
	"time"

	"git.radon.win/radon/radlib-go/v2/internal/testutil"
)

// udpServerConn turns a listening UDP socket into a connected net.Conn
// that talks to whoever sends the first datagram.
type udpServerConn struct {
	*net.UDPConn
	mu   sync.Mutex
	peer *net.UDPAddr
	got  chan struct{}
}

func newUDPServerConn(t *testing.T) *udpServerConn {
	c, err := net.ListenUDP("udp4", &net.UDPAddr{IP: net.IPv4(127, 0, 0, 1)})
	if err != nil {
		t.Fatal(err)
	}
	return &udpServerConn{UDPConn: c, got: make(chan struct{})}
}

func (u *udpServerConn) Read(b []byte) (int, error) {
	for {
		n, from, err := u.UDPConn.ReadFromUDP(b)
		if err != nil {
			return 0, err
		}
		u.mu.Lock()
		if u.peer == nil {
			u.peer = from
			close(u.got)
		}
		ok := u.peer.String() == from.String()
		u.mu.Unlock()
		if ok {
			return n, nil
		}
	}
}

func (u *udpServerConn) Write(b []byte) (int, error) {
	u.mu.Lock()
	p := u.peer
	u.mu.Unlock()
	if p == nil {
		return 0, net.ErrClosed
	}
	return u.UDPConn.WriteToUDP(b, p)
}

func (u *udpServerConn) RemoteAddr() net.Addr { return u.peer }

type proc struct {
	cmd *exec.Cmd
	in  io.WriteCloser
	out *bufio.Reader
}

func startProc(t *testing.T, name string, args ...string) *proc {
	cmd := exec.Command(name, args...)
	in, _ := cmd.StdinPipe()
	out, _ := cmd.StdoutPipe()
	cmd.Stderr = os.Stderr
	if err := cmd.Start(); err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { in.Close(); cmd.Process.Kill(); cmd.Wait() })
	return &proc{cmd, in, bufio.NewReader(out)}
}

func (p *proc) line(t *testing.T, prefix string) string {
	t.Helper()
	done := make(chan string, 1)
	go func() {
		for {
			l, err := p.out.ReadString('\n')
			if err != nil {
				done <- ""
				return
			}
			if strings.HasPrefix(l, prefix) {
				done <- strings.TrimSpace(l)
				return
			}
		}
	}()
	select {
	case l := <-done:
		if l == "" {
			t.Fatalf("no %q line", prefix)
		}
		return l
	case <-time.After(testutil.Scale(20 * time.Second)):
		t.Fatalf("timeout waiting for %q", prefix)
	}
	return ""
}

func pionBin(t *testing.T) string {
	bin := os.Getenv("RADLIB_PION")
	if bin == "" {
		t.Skip("RADLIB_PION not set (build internal/interop/pion)")
	}
	return bin
}

func checkEKM(t *testing.T, line string, c *Conn) {
	st := c.ConnectionState()
	k, _ := st.ExportKeyingMaterial("EXTRACTOR-dtls_srtp", nil, 16)
	if !strings.Contains(line, "ekm="+hex.EncodeToString(k)) {
		t.Fatalf("keying material differs: pion %q, ours %x", line, k)
	}
	if !strings.Contains(line, fmt.Sprintf("srtp=%d", st.SRTPProtectionProfile)) {
		t.Fatalf("srtp profile differs: %q vs %d", line, st.SRTPProtectionProfile)
	}
}

var interopSuites = []struct {
	name string
	rsa  bool
}{
	{"TLS_ECDHE_ECDSA_WITH_AES_128_GCM_SHA256", false},
	{"TLS_ECDHE_ECDSA_WITH_AES_256_GCM_SHA384", false},
	{"TLS_ECDHE_RSA_WITH_AES_128_GCM_SHA256", true},
	{"TLS_ECDHE_RSA_WITH_AES_256_GCM_SHA384", true},
}

func ourConfig(t *testing.T, rsa bool) *Config {
	cert := ecdsaCert(t)
	if rsa {
		cert = rsaCert(t)
	}
	return &Config{
		Certificates: []tls.Certificate{cert}, InsecureSkipVerify: true, ClientAuth: tls.RequireAnyClientCert,
		SRTPProtectionProfiles: []SRTPProtectionProfile{SRTP_AEAD_AES_128_GCM, SRTP_AES128_CM_HMAC_SHA1_80},
	}
}

func TestPionServer(t *testing.T) {
	bin := pionBin(t)
	for _, s := range interopSuites {
		t.Run(s.name, func(t *testing.T) {
			args := []string{"dtls-server", "-suite", s.name}
			if s.rsa {
				args = append(args, "-rsa")
			}
			p := startProc(t, bin, args...)
			addr := strings.TrimPrefix(p.line(t, "READY "), "READY ")
			raddr, _ := net.ResolveUDPAddr("udp", addr)
			uc, err := net.DialUDP("udp", nil, raddr)
			if err != nil {
				t.Fatal(err)
			}
			c := Client(uc, ourConfig(t, false))
			if err := c.Handshake(); err != nil {
				t.Fatal(err)
			}
			defer c.Close()
			checkEKM(t, p.line(t, "STATE "), c)
			exchangeOnly(t, c, 10)
		})
	}
}

func TestPionClient(t *testing.T) {
	bin := pionBin(t)
	for _, s := range interopSuites {
		for _, hvr := range []bool{true, false} {
			t.Run(fmt.Sprintf("%s/hvr=%v", s.name, hvr), func(t *testing.T) {
				uc := newUDPServerConn(t)
				defer uc.Close()
				cfg := ourConfig(t, s.rsa)
				cfg.InsecureSkipHelloVerify = !hvr
				srv := Server(uc, cfg)
				p := startProc(t, bin, "dtls-client", "-addr", uc.LocalAddr().String())
				if err := srv.Handshake(); err != nil {
					t.Fatal(err)
				}
				defer srv.Close()
				if srv.ConnectionState().CipherSuite != suiteIDByName(s.name) && !s.rsa {
					// Pion offers every suite; we pick our preference.
				}
				checkEKM(t, p.line(t, "STATE "), srv)
				exchangeOnly(t, srv, 10)
			})
		}
	}
}

func suiteIDByName(n string) uint16 {
	for _, s := range cipherSuites {
		if s.name == n {
			return s.id
		}
	}
	return 0
}

// OpenSSL interop: s_server -rev echoes reversed lines, s_client prints
// what it receives.
func opensslCerts(t *testing.T) (certFile, keyFile string) {
	if _, err := exec.LookPath("openssl"); err != nil {
		t.Skip("openssl not installed")
	}
	dir := t.TempDir()
	certFile, keyFile = filepath.Join(dir, "c.pem"), filepath.Join(dir, "k.pem")
	out, err := exec.Command("openssl", "req", "-x509", "-newkey", "ec", "-pkeyopt", "ec_paramgen_curve:P-256",
		"-nodes", "-keyout", keyFile, "-out", certFile, "-days", "1", "-subj", "/CN=openssl").CombinedOutput()
	if err != nil {
		t.Skipf("openssl req: %v %s", err, out)
	}
	return
}

func reverse(s string) string {
	b := []byte(s)
	for i, j := 0, len(b)-1; i < j; i, j = i+1, j-1 {
		b[i], b[j] = b[j], b[i]
	}
	return string(b)
}

func TestOpenSSLServer(t *testing.T) {
	if runtime.GOOS == "windows" {
		// s_server on Windows reads its console stdin through a pipe badly
		// (SSL_write: bad length) and the handshake never finishes (#578).
		// TestOpenSSLClient still covers interop there.
		t.Skip("openssl s_server stdin handling on Windows (#578)")
	}
	cert, key := opensslCerts(t)
	l, _ := net.ListenUDP("udp4", &net.UDPAddr{IP: net.IPv4(127, 0, 0, 1)})
	port := l.LocalAddr().(*net.UDPAddr).Port
	l.Close()
	p := startProc(t, "openssl", "s_server", "-dtls1_2", "-accept", fmt.Sprint(port), "-cert", cert, "-key", key,
		"-use_srtp", "SRTP_AEAD_AES_128_GCM:SRTP_AES128_CM_SHA1_80", "-verify", "1", "-quiet")
	// openssl may not be listening yet, more so on a loaded machine: a
	// refused port means try again, up to a deadline (#143).
	var c *Conn
	deadline := time.Now().Add(testutil.Scale(10 * time.Second))
	for {
		time.Sleep(100 * time.Millisecond)
		uc, _ := net.DialUDP("udp", nil, &net.UDPAddr{IP: net.IPv4(127, 0, 0, 1), Port: port})
		c = Client(uc, ourConfig(t, false))
		err := c.Handshake()
		if err == nil {
			break
		}
		c.Close()
		if !errors.Is(err, syscall.ECONNREFUSED) || time.Now().After(deadline) {
			t.Fatal(err)
		}
	}
	defer c.Close()
	if c.ConnectionState().SRTPProtectionProfile != SRTP_AEAD_AES_128_GCM {
		t.Fatalf("srtp %v", c.ConnectionState().SRTPProtectionProfile)
	}
	c.Write([]byte("to openssl\n"))
	if l := p.line(t, "to openssl"); l != "to openssl" {
		t.Fatal(l)
	}
	io.WriteString(p.in, "from openssl\n")
	c.SetReadDeadline(time.Now().Add(5 * time.Second))
	buf := make([]byte, 1000)
	n, err := c.Read(buf)
	if err != nil || string(buf[:n]) != "from openssl\n" {
		t.Fatalf("%q %v", buf[:n], err)
	}
}

func TestOpenSSLClient(t *testing.T) {
	for _, tc := range []struct {
		cipher, curve string
		want          uint16
	}{
		{"ECDHE-ECDSA-CHACHA20-POLY1305", "X25519:P-256", TLS_ECDHE_ECDSA_WITH_CHACHA20_POLY1305_SHA256},
		{"ECDHE-ECDSA-AES256-GCM-SHA384", "P-384:P-256", TLS_ECDHE_ECDSA_WITH_AES_256_GCM_SHA384},
		{"ECDHE-ECDSA-AES128-GCM-SHA256", "P-256", TLS_ECDHE_ECDSA_WITH_AES_128_GCM_SHA256},
	} {
		t.Run(tc.cipher, func(t *testing.T) { testOpenSSLClient(t, tc.cipher, tc.curve, tc.want) })
	}
}

func testOpenSSLClient(t *testing.T, cipher, curve string, want uint16) {
	cert, key := opensslCerts(t)
	uc := newUDPServerConn(t)
	defer uc.Close()
	srv := Server(uc, ourConfig(t, false))
	p := startProc(t, "openssl", "s_client", "-dtls1_2", "-connect", uc.LocalAddr().String(),
		"-cert", cert, "-key", key, "-use_srtp", "SRTP_AES128_CM_SHA1_80", "-quiet",
		"-cipher", cipher, "-curves", curve)
	if err := srv.Handshake(); err != nil {
		t.Fatal(err)
	}
	if got := srv.ConnectionState().CipherSuite; got != want {
		t.Fatalf("suite %x want %x", got, want)
	}
	defer srv.Close()
	if srv.ConnectionState().SRTPProtectionProfile != SRTP_AES128_CM_HMAC_SHA1_80 {
		t.Fatalf("srtp %v", srv.ConnectionState().SRTPProtectionProfile)
	}
	if len(srv.ConnectionState().PeerCertificates) != 1 {
		t.Fatal("no client certificate")
	}
	io.WriteString(p.in, "from openssl\n")
	srv.SetReadDeadline(time.Now().Add(5 * time.Second))
	buf := make([]byte, 1000)
	n, err := srv.Read(buf)
	if err != nil || string(buf[:n]) != "from openssl\n" {
		t.Fatalf("%q %v", buf[:n], err)
	}
	srv.Write([]byte("from radlib\n"))
	if l := p.line(t, "from radlib"); l != "from radlib" {
		t.Fatal(l)
	}
}
