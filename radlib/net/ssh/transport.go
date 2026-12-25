package ssh

import (
	"bufio"
	"bytes"
	"crypto/ecdh"
	"crypto/rand"
	"crypto/sha1"
	"crypto/sha256"
	"crypto/sha512"
	"errors"
	"fmt"
	"hash"
	"io"
	"math/big"
	"net"
	"strings"
	"sync"
)

// DisconnectError is a disconnect message from the server.
type DisconnectError struct {
	Reason  uint32
	Message string
}

// Error returns the error message.
func (e *DisconnectError) Error() string {
	return fmt.Sprintf("ssh: disconnected by server (reason %d): %s", e.Reason, e.Message)
}

// HandshakeInfo describes the negotiated algorithms.
type HandshakeInfo struct {
	Kex, HostKey, CipherCS, CipherSC, MACCS, MACSC string
	ServerVersion                                  string
}

type transport struct {
	conn            net.Conn
	br              *bufio.Reader
	wmu             sync.Mutex
	rseq            uint32
	wseq            uint32
	rpkts, wpkts    uint32 // packets under the current keys, see maxPackets
	rc, wc          packetCipher
	sid             []byte
	vc, vs          []byte
	cfg             *ClientConfig
	host            string
	remote          net.Addr
	strict          bool
	hostKey         []byte   // set by the first key exchange, never changed
	sigAlgs         []string // server-sig-algs from EXT_INFO
	kexDone         int
	strictViolation bool

	// info is written by every key exchange, and a re-key runs on the
	// Client's reader goroutine while the application may call
	// Client.Info, so infoMu guards it. Read it with handshakeInfo.
	infoMu sync.Mutex
	info   HandshakeInfo

	// werr is the first write error. A failed write may have sent part
	// of a packet and has used up a sequence number, so the stream is out
	// of sync: every later write returns werr without writing. werrMu is
	// separate from wmu so the reader can check werr while a writer
	// holds wmu.
	werrMu sync.Mutex
	werr   error
}

// handshakeInfo returns a copy of the algorithms of the latest key
// exchange.
func (t *transport) handshakeInfo() HandshakeInfo {
	t.infoMu.Lock()
	defer t.infoMu.Unlock()
	return t.info
}

// maxPackets is how many packets one set of keys may protect. The sequence
// number is the nonce of chacha20-poly1305 and goes into every MAC, so it
// must not come round again under the same keys (RFC 4344 section 3.1).
// Servers re-key long before; like OpenSSH, end the connection with one that
// does not.
const maxPackets = 1<<32 - 1

var errPacketLimit = errors.New("ssh: too many packets without a key exchange")

func (t *transport) readRaw() ([]byte, error) {
	if t.rpkts == maxPackets {
		return nil, errPacketLimit
	}
	p, err := t.rc.readPacket(t.rseq, t.br)
	t.rseq++
	t.rpkts++
	if err != nil {
		return nil, err
	}
	if len(p) == 0 {
		return nil, errors.New("ssh: empty packet")
	}
	return p, nil
}

// writeLocked writes one packet. wmu is held. After the first write
// error it writes nothing more: it records the error, closes the
// connection (which ends the Client's reader, and so fails the Client and
// wakes every waiter, see Client.loop) and returns that error from then on.
func (t *transport) writeLocked(p []byte) error {
	if err := t.writeErr(); err != nil {
		return err
	}
	err := errPacketLimit
	if t.wpkts < maxPackets {
		err = t.wc.writePacket(t.wseq, t.conn, p)
		t.wseq++
		t.wpkts++
	}
	if err != nil {
		t.werrMu.Lock()
		if t.werr == nil {
			t.werr = err
		}
		t.werrMu.Unlock()
		t.conn.Close()
	}
	return err
}

// writeErr returns the first write error, or nil.
func (t *transport) writeErr() error {
	t.werrMu.Lock()
	defer t.werrMu.Unlock()
	return t.werr
}

func (t *transport) write(p []byte) error {
	t.wmu.Lock()
	defer t.wmu.Unlock()
	return t.writeLocked(p)
}

// readPacket returns the next connection- or auth-layer message, handling
// transport messages (including server-initiated re-keying) itself.
func (t *transport) readPacket() ([]byte, error) {
	for {
		p, err := t.readRaw()
		if err != nil {
			return nil, err
		}
		switch p[0] {
		case msgIgnore, msgDebug, msgUnimplemented:
			continue
		case msgDisconnect:
			r := &rd{b: p[1:]}
			code := r.u32()
			return nil, &DisconnectError{Reason: code, Message: r.str()}
		case msgExtInfo:
			r := &rd{b: p[1:]}
			n := r.u32()
			for i := uint32(0); i < n && r.err == nil; i++ {
				name, val := r.str(), r.str()
				if name == "server-sig-algs" {
					t.sigAlgs = strings.Split(val, ",")
				}
			}
			continue
		case msgKexInit:
			t.wmu.Lock()
			err := t.kex(p)
			t.wmu.Unlock()
			if err != nil {
				return nil, err
			}
			continue
		}
		return p, nil
	}
}

func (t *transport) versionExchange() error {
	t.vc = []byte(t.cfg.ClientVersion)
	if len(t.vc) == 0 {
		t.vc = []byte("SSH-2.0-radlib")
	}
	if _, err := t.conn.Write(append(append([]byte(nil), t.vc...), '\r', '\n')); err != nil {
		return err
	}
	for i := 0; i < 64; i++ {
		line, err := t.br.ReadSlice('\n')
		if err != nil {
			if err == bufio.ErrBufferFull {
				return errors.New("ssh: overlong version line")
			}
			if err == io.EOF {
				return errors.New("ssh: connection closed before the server's version")
			}
			return err
		}
		line = bytes.TrimRight(line, "\r\n")
		if bytes.HasPrefix(line, []byte("SSH-")) {
			if !bytes.HasPrefix(line, []byte("SSH-2.0-")) && !bytes.HasPrefix(line, []byte("SSH-1.99-")) {
				return fmt.Errorf("ssh: unsupported protocol version %q", line)
			}
			t.vs = append([]byte(nil), line...)
			t.infoMu.Lock()
			t.info.ServerVersion = string(line)
			t.infoMu.Unlock()
			return nil
		}
	}
	return errors.New("ssh: no version line from server")
}

var defaultKex = []string{"curve25519-sha256", "curve25519-sha256@libssh.org",
	"ecdh-sha2-nistp256", "ecdh-sha2-nistp384", "ecdh-sha2-nistp521",
	"diffie-hellman-group16-sha512", "diffie-hellman-group14-sha256", "diffie-hellman-group14-sha1"}

// DefaultHostKeyAlgorithms returns the default host key preference, the
// most preferred first: what an empty ClientConfig.HostKeyAlgorithms means. The
// slice is the caller's own.
func DefaultHostKeyAlgorithms() []string {
	return []string{"ssh-ed25519", "ecdsa-sha2-nistp256", "ecdsa-sha2-nistp384",
		"ecdsa-sha2-nistp521", "rsa-sha2-512", "rsa-sha2-256"}
}

func (t *transport) kexInitMsg() []byte {
	kex := append([]string(nil), defaultKex...)
	if t.kexDone == 0 {
		kex = append(kex, "ext-info-c", "kex-strict-c-v00@openssh.com")
	}
	hk := t.cfg.HostKeyAlgorithms
	if len(hk) == 0 {
		hk = DefaultHostKeyAlgorithms()
	}
	cookie := make([]byte, 16)
	rand.Read(cookie)
	b := buf{msgKexInit}
	b = append(b, cookie...)
	b = b.names(kex).names(hk).names(defaultCiphers).names(defaultCiphers).
		names(defaultMACs).names(defaultMACs).names([]string{"none"}).names([]string{"none"}).
		names(nil).names(nil).bool(false).u32(0)
	return b
}

func pick(ours, theirs []string) string {
	for _, a := range ours {
		for _, b := range theirs {
			if a == b {
				return a
			}
		}
	}
	return ""
}

func contains(l []string, s string) bool {
	for _, x := range l {
		if x == s {
			return true
		}
	}
	return false
}

// handshake runs the first key exchange.
func (t *transport) handshake() error {
	t.rc, t.wc = plainCipher{}, plainCipher{}
	if err := t.versionExchange(); err != nil {
		return err
	}
	t.wmu.Lock()
	defer t.wmu.Unlock()
	for {
		p, err := t.readRaw()
		if err != nil {
			return err
		}
		if p[0] == msgKexInit {
			return t.kex(p)
		}
		if p[0] == msgDisconnect {
			r := &rd{b: p[1:]}
			code := r.u32()
			return &DisconnectError{Reason: code, Message: r.str()}
		}
		// With strict KEX the first message must be KEXINIT; we have not
		// yet negotiated it, so tolerate IGNORE/DEBUG only.
		if p[0] != msgIgnore && p[0] != msgDebug {
			return fmt.Errorf("ssh: unexpected message %d before KEXINIT", p[0])
		}
		t.strictViolation = true
	}
}

// kex performs a key exchange given the server's KEXINIT. wmu is held.
func (t *transport) kex(serverInit []byte) error {
	ours := t.kexInitMsg()
	if err := t.writeLocked(ours); err != nil {
		return err
	}
	if len(serverInit) < 17 {
		return errors.New("ssh: malformed KEXINIT")
	}
	r := &rd{b: serverInit[17:]}
	sKex, sHK := r.names(), r.names()
	sEncCS, sEncSC := r.names(), r.names()
	sMacCS, sMacSC := r.names(), r.names()
	sCompCS, sCompSC := r.names(), r.names()
	r.names()
	r.names()
	follows := r.bool()
	if r.err != nil {
		return errors.New("ssh: malformed KEXINIT")
	}
	if t.kexDone == 0 && contains(sKex, "kex-strict-s-v00@openssh.com") {
		t.strict = true
		if t.strictViolation || t.rseq != 1 {
			return errors.New("ssh: strict KEX violation: KEXINIT was not the first message")
		}
	}
	hkAlgs := t.cfg.HostKeyAlgorithms
	if len(hkAlgs) == 0 {
		hkAlgs = DefaultHostKeyAlgorithms()
	}
	kexAlg := pick(defaultKex, sKex)
	hkAlg := pick(hkAlgs, sHK)
	encCS, encSC := pick(defaultCiphers, sEncCS), pick(defaultCiphers, sEncSC)
	macCS, macSC := pick(defaultMACs, sMacCS), pick(defaultMACs, sMacSC)
	if !contains(sCompCS, "none") || !contains(sCompSC, "none") {
		return errors.New("ssh: server requires compression")
	}
	switch {
	case kexAlg == "":
		return fmt.Errorf("ssh: no common key exchange algorithm (server offers %s)", strings.Join(sKex, ","))
	case hkAlg == "":
		return fmt.Errorf("ssh: no common host key algorithm (server offers %s)", strings.Join(sHK, ","))
	case encCS == "" || encSC == "":
		return errors.New("ssh: no common cipher")
	case (!ciphers[encCS].aead && macCS == "") || (!ciphers[encSC].aead && macSC == ""):
		return errors.New("ssh: no common MAC")
	}
	if follows && (sKex[0] != kexAlg || sHK[0] != hkAlg) {
		// The server's guessed first packet is wrong; discard it.
		if _, err := t.readRaw(); err != nil {
			return err
		}
	}
	res, err := t.runKex(kexAlg, ours, serverInit)
	if err != nil {
		return err
	}
	if t.sid == nil {
		t.sid = res.H
	}
	// Verify the host key and its signature over H.
	hk, err := ParsePublicKey(res.hostKey)
	if err != nil {
		return err
	}
	if !hostKeyMatchesAlg(hk, hkAlg) {
		return fmt.Errorf("ssh: host key type %s does not match negotiated %s", hk.Type(), hkAlg)
	}
	sr := &rd{b: res.sig}
	if sigAlg := sr.str(); sigAlg != hkAlg && !(hk.Type() != "ssh-rsa" && sigAlg == hk.Type()) {
		return fmt.Errorf("ssh: host signature algorithm %q, expected %q", sigAlg, hkAlg)
	}
	if err := hk.Verify(res.H, res.sig); err != nil {
		return err
	}
	if t.hostKey == nil {
		if t.cfg.HostKeyCallback == nil {
			return errors.New("ssh: no HostKeyCallback set")
		}
		if err := t.cfg.HostKeyCallback(t.host, t.remote, hk); err != nil {
			return err
		}
		t.hostKey = res.hostKey
	} else if !bytes.Equal(t.hostKey, res.hostKey) {
		return errors.New("ssh: host key changed during re-keying")
	}
	if err := t.writeLocked([]byte{msgNewKeys}); err != nil {
		return err
	}
	if t.strict {
		t.wseq = 0
	}
	t.wpkts = 0
	cs, sc := ciphers[encCS], ciphers[encSC]
	derive := func(x byte, n int) []byte { return deriveKey(res.h, res.K, res.H, x, t.sid, n) }
	macLen := func(name string, c cipherSpec) int {
		if c.aead {
			return 0
		}
		return macs[name].n
	}
	t.wc, err = cs.make(derive('C', cs.keyLen), derive('A', cs.ivLen), derive('E', macLen(macCS, cs)), macs[macCS])
	if err != nil {
		return err
	}
	for {
		p, err := t.readRaw()
		if err != nil {
			return err
		}
		if p[0] == msgNewKeys {
			break
		}
		if (t.strict && t.kexDone == 0) || (p[0] != msgIgnore && p[0] != msgDebug) {
			return fmt.Errorf("ssh: unexpected message %d during key exchange", p[0])
		}
	}
	if t.strict {
		t.rseq = 0
	}
	t.rpkts = 0
	t.rc, err = sc.make(derive('D', sc.keyLen), derive('B', sc.ivLen), derive('F', macLen(macSC, sc)), macs[macSC])
	if err != nil {
		return err
	}
	if ciphers[encCS].aead {
		macCS = "<implicit>"
	}
	if ciphers[encSC].aead {
		macSC = "<implicit>"
	}
	t.infoMu.Lock()
	t.info.Kex, t.info.HostKey = kexAlg, hkAlg
	t.info.CipherCS, t.info.CipherSC, t.info.MACCS, t.info.MACSC = encCS, encSC, macCS, macSC
	t.infoMu.Unlock()
	if t.kexDone > 0 && t.cfg.Logf != nil {
		t.cfg.Logf("SSH re-keyed (%s, %s)", kexAlg, encSC)
	}
	t.kexDone++
	return nil
}

func hostKeyMatchesAlg(k PublicKey, alg string) bool {
	if k.Type() == "ssh-rsa" {
		return alg == "rsa-sha2-256" || alg == "rsa-sha2-512" || alg == "ssh-rsa"
	}
	return k.Type() == alg
}

type kexResult struct {
	h       func() hash.Hash
	K       []byte // mpint body of the shared secret
	H       []byte
	hostKey []byte
	sig     []byte
}

func (t *transport) runKex(alg string, ourInit, theirInit []byte) (*kexResult, error) {
	switch alg {
	case "curve25519-sha256", "curve25519-sha256@libssh.org":
		return t.ecdhKex(ecdh.X25519(), sha256.New, ourInit, theirInit)
	case "ecdh-sha2-nistp256":
		return t.ecdhKex(ecdh.P256(), sha256.New, ourInit, theirInit)
	case "ecdh-sha2-nistp384":
		return t.ecdhKex(ecdh.P384(), sha512.New384, ourInit, theirInit)
	case "ecdh-sha2-nistp521":
		return t.ecdhKex(ecdh.P521(), sha512.New, ourInit, theirInit)
	case "diffie-hellman-group16-sha512":
		return t.dhKex(group16, sha512.New, ourInit, theirInit)
	case "diffie-hellman-group14-sha256":
		return t.dhKex(group14, sha256.New, ourInit, theirInit)
	case "diffie-hellman-group14-sha1":
		return t.dhKex(group14, sha1.New, ourInit, theirInit)
	}
	return nil, fmt.Errorf("ssh: unsupported key exchange %q", alg)
}

func (t *transport) readKexReply() (*rd, error) {
	for {
		p, err := t.readRaw()
		if err != nil {
			return nil, err
		}
		if p[0] == msgKexDHReply {
			return &rd{b: p[1:]}, nil
		}
		if p[0] == msgDisconnect {
			r := &rd{b: p[1:]}
			code := r.u32()
			return nil, &DisconnectError{Reason: code, Message: r.str()}
		}
		if (t.strict && t.kexDone == 0) || (p[0] != msgIgnore && p[0] != msgDebug) {
			return nil, fmt.Errorf("ssh: unexpected message %d during key exchange", p[0])
		}
	}
}

func (t *transport) ecdhKex(curve ecdh.Curve, h func() hash.Hash, ourInit, theirInit []byte) (*kexResult, error) {
	priv, err := curve.GenerateKey(rand.Reader)
	if err != nil {
		return nil, err
	}
	qc := priv.PublicKey().Bytes()
	if err := t.writeLocked(buf{msgKexDHInit}.bytes(qc)); err != nil {
		return nil, err
	}
	r, err := t.readKexReply()
	if err != nil {
		return nil, err
	}
	ks, qs, sig := r.bytes(), r.bytes(), r.bytes()
	if r.err != nil {
		return nil, errors.New("ssh: malformed KEX reply")
	}
	pub, err := curve.NewPublicKey(qs)
	if err != nil {
		return nil, fmt.Errorf("ssh: invalid server ECDH key: %w", err)
	}
	shared, err := priv.ECDH(pub)
	if err != nil {
		return nil, err
	}
	K := mpintFromBytes(shared)
	hh := h()
	hh.Write(buf(nil).bytes(t.vc).bytes(t.vs).bytes(ourInit).bytes(theirInit).bytes(ks).bytes(qc).bytes(qs).bytes(K))
	return &kexResult{h: h, K: K, H: hh.Sum(nil), hostKey: ks, sig: sig}, nil
}

var (
	group14 = mustHex("FFFFFFFFFFFFFFFFC90FDAA22168C234C4C6628B80DC1CD129024E088A67CC74020BBEA63B139B22514A08798E3404DDEF9519B3CD3A431B302B0A6DF25F14374FE1356D6D51C245E485B576625E7EC6F44C42E9A637ED6B0BFF5CB6F406B7EDEE386BFB5A899FA5AE9F24117C4B1FE649286651ECE45B3DC2007CB8A163BF0598DA48361C55D39A69163FA8FD24CF5F83655D23DCA3AD961C62F356208552BB9ED529077096966D670C354E4ABC9804F1746C08CA18217C32905E462E36CE3BE39E772C180E86039B2783A2EC07A28FB5C55DF06F4C52C9DE2BCBF6955817183995497CEA956AE515D2261898FA051015728E5A8AACAA68FFFFFFFFFFFFFFFF")
	group16 = mustHex("FFFFFFFFFFFFFFFFC90FDAA22168C234C4C6628B80DC1CD129024E088A67CC74020BBEA63B139B22514A08798E3404DDEF9519B3CD3A431B302B0A6DF25F14374FE1356D6D51C245E485B576625E7EC6F44C42E9A637ED6B0BFF5CB6F406B7EDEE386BFB5A899FA5AE9F24117C4B1FE649286651ECE45B3DC2007CB8A163BF0598DA48361C55D39A69163FA8FD24CF5F83655D23DCA3AD961C62F356208552BB9ED529077096966D670C354E4ABC9804F1746C08CA18217C32905E462E36CE3BE39E772C180E86039B2783A2EC07A28FB5C55DF06F4C52C9DE2BCBF6955817183995497CEA956AE515D2261898FA051015728E5A8AAAC42DAD33170D04507A33A85521ABDF1CBA64ECFB850458DBEF0A8AEA71575D060C7DB3970F85A6E1E4C7ABF5AE8CDB0933D71E8C94E04A25619DCEE3D2261AD2EE6BF12FFA06D98A0864D87602733EC86A64521F2B18177B200CBBE117577A615D6C770988C0BAD946E208E24FA074E5AB3143DB5BFCE0FD108E4B82D120A92108011A723C12A787E6D788719A10BDBA5B2699C327186AF4E23C1A946834B6150BDA2583E9CA2AD44CE8DBBBC2DB04DE8EF92E8EFC141FBECAA6287C59474E6BC05D99B2964FA090C3A2233BA186515BE7ED1F612970CEE2D7AFB81BDD762170481CD0069127D5B05AA993B4EA988D8FDDC186FFB7DC90A6C08F4DF435C934063199FFFFFFFFFFFFFFFF")
)

func mustHex(s string) *big.Int {
	v, ok := new(big.Int).SetString(s, 16)
	if !ok {
		panic("bad constant")
	}
	return v
}

func (t *transport) dhKex(p *big.Int, h func() hash.Hash, ourInit, theirInit []byte) (*kexResult, error) {
	g := big.NewInt(2)
	pm1 := new(big.Int).Sub(p, big.NewInt(1))
	var x *big.Int
	for {
		b := make([]byte, 64)
		rand.Read(b)
		x = new(big.Int).SetBytes(b)
		if x.Sign() > 0 {
			break
		}
	}
	e := new(big.Int).Exp(g, x, p)
	if err := t.writeLocked(buf{msgKexDHInit}.mpint(e)); err != nil {
		return nil, err
	}
	r, err := t.readKexReply()
	if err != nil {
		return nil, err
	}
	ks, f, sig := r.bytes(), r.mpint(), r.bytes()
	if r.err != nil {
		return nil, errors.New("ssh: malformed KEX reply")
	}
	if f.Cmp(big.NewInt(1)) <= 0 || f.Cmp(pm1) >= 0 {
		return nil, errors.New("ssh: invalid server DH value")
	}
	K := mpintBytes(new(big.Int).Exp(f, x, p))
	hh := h()
	hh.Write(buf(nil).bytes(t.vc).bytes(t.vs).bytes(ourInit).bytes(theirInit).bytes(ks).mpint(e).mpint(f).bytes(K))
	return &kexResult{h: h, K: K, H: hh.Sum(nil), hostKey: ks, sig: sig}, nil
}

// deriveKey implements RFC 4253 7.2.
func deriveKey(h func() hash.Hash, K, H []byte, x byte, sid []byte, n int) []byte {
	if n == 0 {
		return nil
	}
	kenc := buf(nil).bytes(K)
	hh := h()
	hh.Write(kenc)
	hh.Write(H)
	hh.Write([]byte{x})
	hh.Write(sid)
	out := hh.Sum(nil)
	for len(out) < n {
		hh.Reset()
		hh.Write(kenc)
		hh.Write(H)
		hh.Write(out)
		out = hh.Sum(out)
	}
	return out[:n]
}
