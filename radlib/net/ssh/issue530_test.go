package ssh

import (
	"bufio"
	"bytes"
	"crypto/ecdh"
	"crypto/ed25519"
	"crypto/rand"
	"crypto/sha256"
	"errors"
	"fmt"
	"net"
	"sync"
	"testing"
)

// rekeyServer is the server end of a connection with real key exchanges
// (curve25519-sha256, ssh-ed25519, an AEAD cipher), enough to re-key a
// Client as often as a test wants. It accepts any user.
type rekeyServer struct {
	conn       net.Conn
	br         *bufio.Reader
	key        ed25519.PrivateKey
	vc, vs     []byte
	rc, wc     packetCipher
	rseq, wseq uint32
	sid        []byte
}

func (s *rekeyServer) read() ([]byte, error) {
	p, err := s.rc.readPacket(s.rseq, s.br)
	s.rseq++
	if err == nil && len(p) == 0 {
		err = errors.New("empty packet")
	}
	return p, err
}

// expect reads one packet, which must be of type typ.
func (s *rekeyServer) expect(typ byte) ([]byte, error) {
	p, err := s.read()
	if err != nil {
		return nil, fmt.Errorf("reading message %d: %w", typ, err)
	}
	if p[0] != typ {
		return nil, fmt.Errorf("got message %d, want %d", p[0], typ)
	}
	return p, nil
}

func (s *rekeyServer) write(p []byte) error {
	err := s.wc.writePacket(s.wseq, s.conn, p)
	s.wseq++
	return err
}

// start exchanges versions and runs the first key exchange and the
// authentication.
func (s *rekeyServer) start(enc string) error {
	s.rc, s.wc = plainCipher{}, plainCipher{}
	s.vs = []byte("SSH-2.0-rekeytest")
	if _, err := s.conn.Write(append(append([]byte(nil), s.vs...), '\r', '\n')); err != nil {
		return err
	}
	line, err := s.br.ReadSlice('\n')
	if err != nil {
		return err
	}
	s.vc = append([]byte(nil), bytes.TrimRight(line, "\r\n")...)
	if err := s.kex(enc); err != nil {
		return err
	}
	if _, err := s.expect(msgServiceRequest); err != nil {
		return err
	}
	if err := s.write(buf{msgServiceAccept}.str("ssh-userauth")); err != nil {
		return err
	}
	if _, err := s.expect(msgUserauthRequest); err != nil {
		return err
	}
	return s.write([]byte{msgUserauthSuccess})
}

// kex runs one key exchange that offers the cipher enc only: the first
// one, or a re-key.
func (s *rekeyServer) kex(enc string) error {
	ours := append(buf{msgKexInit}, make([]byte, 16)...) // the cookie
	ours = ours.names([]string{"curve25519-sha256"}).names([]string{"ssh-ed25519"}).
		names([]string{enc}).names([]string{enc}).
		names([]string{"hmac-sha2-256"}).names([]string{"hmac-sha2-256"}).
		names([]string{"none"}).names([]string{"none"}).
		names(nil).names(nil).bool(false).u32(0)
	if err := s.write(ours); err != nil {
		return err
	}
	theirs, err := s.expect(msgKexInit)
	if err != nil {
		return err
	}
	p, err := s.expect(msgKexDHInit)
	if err != nil {
		return err
	}
	r := &rd{b: p[1:]}
	qc := r.bytes()
	if r.err != nil {
		return errors.New("malformed KEXDH_INIT")
	}
	priv, err := ecdh.X25519().GenerateKey(rand.Reader)
	if err != nil {
		return err
	}
	pub, err := ecdh.X25519().NewPublicKey(qc)
	if err != nil {
		return err
	}
	shared, err := priv.ECDH(pub)
	if err != nil {
		return err
	}
	K := mpintFromBytes(shared)
	ks := buf(nil).str("ssh-ed25519").bytes(s.key.Public().(ed25519.PublicKey))
	qs := priv.PublicKey().Bytes()
	hh := sha256.New()
	hh.Write(buf(nil).bytes(s.vc).bytes(s.vs).bytes(theirs).bytes(ours).bytes(ks).bytes(qc).bytes(qs).bytes(K))
	H := hh.Sum(nil)
	if s.sid == nil {
		s.sid = H
	}
	sig := buf(nil).str("ssh-ed25519").bytes(ed25519.Sign(s.key, H))
	if err := s.write(buf{msgKexDHReply}.bytes(ks).bytes(qs).bytes(sig)); err != nil {
		return err
	}
	if err := s.write([]byte{msgNewKeys}); err != nil {
		return err
	}
	spec := ciphers[enc]
	derive := func(x byte, n int) []byte { return deriveKey(sha256.New, K, H, x, s.sid, n) }
	if s.wc, err = spec.make(derive('D', spec.keyLen), derive('B', spec.ivLen), nil, macSpec{}); err != nil {
		return err
	}
	if _, err := s.expect(msgNewKeys); err != nil {
		return err
	}
	s.rc, err = spec.make(derive('C', spec.keyLen), derive('A', spec.ivLen), nil, macSpec{})
	return err
}

// Issue #530: Client.Info read transport.info with no lock while a
// re-key, which runs on the Client's reader goroutine, wrote it: a data
// race on six strings (run with -race). A server re-keys any long
// session (OpenSSH after 1 GiB or one hour), and an application that
// shows the connection details calls Info while it does.
func TestIssue530InfoDuringRekey(t *testing.T) {
	ln, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Skipf("no TCP loopback: %v", err)
	}
	defer ln.Close()
	_, key, err := ed25519.GenerateKey(rand.Reader)
	if err != nil {
		t.Fatal(err)
	}
	const (
		chacha = "chacha20-poly1305@openssh.com"
		gcm    = "aes128-gcm@openssh.com"
		rekeys = 21 // odd: the last re-key leaves gcm
	)
	started := make(chan struct{})
	srvErr := make(chan error, 1)
	go func() {
		srvErr <- func() error {
			conn, err := ln.Accept()
			if err != nil {
				return err
			}
			defer conn.Close()
			s := &rekeyServer{conn: conn, br: bufio.NewReader(conn), key: key}
			if err := s.start(chacha); err != nil {
				return fmt.Errorf("handshake: %w", err)
			}
			<-started
			for i := 0; i < rekeys; i++ {
				if err := s.kex([]string{gcm, chacha}[i%2]); err != nil {
					return fmt.Errorf("re-key %d: %w", i+1, err)
				}
			}
			// The reply shows that the client has finished the last
			// re-key and that the new keys work in both directions.
			if err := s.write(buf{msgGlobalRequest}.str("ping@radlib.test").bool(true)); err != nil {
				return err
			}
			_, err = s.expect(msgRequestFailure)
			return err
		}()
	}()

	conn, err := net.Dial("tcp", ln.Addr().String())
	if err != nil {
		t.Fatal(err)
	}
	var hostKey PublicKey
	c, err := NewClient(conn, "rekey.test", &ClientConfig{User: "u",
		HostKeyCallback: func(_ string, _ net.Addr, k PublicKey) error { hostKey = k; return nil }})
	if err != nil {
		conn.Close()
		select {
		case serr := <-srvErr:
			t.Fatalf("NewClient: %v (server: %v)", err, serr)
		default:
			t.Fatalf("NewClient: %v", err)
		}
	}
	defer c.Close()
	first := c.Info()
	if want := (HandshakeInfo{Kex: "curve25519-sha256", HostKey: "ssh-ed25519", CipherCS: chacha, CipherSC: chacha,
		MACCS: "<implicit>", MACSC: "<implicit>", ServerVersion: "SSH-2.0-rekeytest"}); first != want {
		t.Fatalf("Info after the handshake: %+v, want %+v", first, want)
	}

	// Read Info and HostKey all the time the server re-keys, as an
	// application that shows the connection details does.
	stop := make(chan struct{})
	var wg sync.WaitGroup
	bad := make(chan HandshakeInfo, 1)
	for g := 0; g < 2; g++ {
		wg.Add(1)
		go func() {
			defer wg.Done()
			for {
				select {
				case <-stop:
					return
				default:
				}
				i := c.Info()
				// Every Info is that of one whole key exchange.
				if i.CipherCS != i.CipherSC || (i.CipherCS != chacha && i.CipherCS != gcm) || i.Kex != first.Kex {
					select {
					case bad <- i:
					default:
					}
					return
				}
				_ = c.HostKey()
			}
		}()
	}
	close(started)
	serr := recv(t, srvErr, "the server's re-keys")
	close(stop)
	wg.Wait()
	if serr != nil {
		t.Fatalf("server: %v", serr)
	}
	select {
	case i := <-bad:
		t.Errorf("Info during a re-key mixed two key exchanges: %+v", i)
	default:
	}
	if got := c.Info(); got.CipherCS != gcm || got.CipherSC != gcm || got.ServerVersion != first.ServerVersion {
		t.Errorf("Info after %d re-keys: %+v, want cipher %s", rekeys, got, gcm)
	}
	if hostKey == nil || !bytes.Equal(c.HostKey(), hostKey.Marshal()) {
		t.Error("HostKey is not the key the callback saw")
	}
}
