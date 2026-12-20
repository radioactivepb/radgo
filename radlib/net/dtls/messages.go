package dtls

import (
	"encoding/binary"
	"errors"
)

// Handshake message types.
const (
	hsHelloRequest       byte = 0
	hsClientHello        byte = 1
	hsServerHello        byte = 2
	hsHelloVerifyRequest byte = 3
	hsCertificate        byte = 11
	hsServerKeyExchange  byte = 12
	hsCertificateRequest byte = 13
	hsServerHelloDone    byte = 14
	hsCertificateVerify  byte = 15
	hsClientKeyExchange  byte = 16
	hsFinished           byte = 20
)

const handshakeHeaderLen = 12

// Extension types.
const (
	extServerName           uint16 = 0
	extSupportedGroups      uint16 = 10
	extECPointFormats       uint16 = 11
	extSignatureAlgorithms  uint16 = 13
	extUseSRTP              uint16 = 14
	extALPN                 uint16 = 16
	extExtendedMasterSecret uint16 = 23
	extRenegotiationInfo    uint16 = 0xff01
)

var errDecode = errors.New("dtls: malformed handshake message")

// reader is a bounds-checked big-endian reader. Any short read sets bad.
type reader struct {
	b   []byte
	bad bool
}

func (r *reader) bytes(n int) []byte {
	if r.bad || n < 0 || n > len(r.b) {
		r.bad = true
		return nil
	}
	v := r.b[:n:n]
	r.b = r.b[n:]
	return v
}

func (r *reader) u8() byte {
	v := r.bytes(1)
	if v == nil {
		return 0
	}
	return v[0]
}

func (r *reader) u16() uint16 {
	v := r.bytes(2)
	if v == nil {
		return 0
	}
	return binary.BigEndian.Uint16(v)
}

func (r *reader) u24() int {
	v := r.bytes(3)
	if v == nil {
		return 0
	}
	return int(v[0])<<16 | int(v[1])<<8 | int(v[2])
}

func (r *reader) vec8() []byte  { return r.bytes(int(r.u8())) }
func (r *reader) vec16() []byte { return r.bytes(int(r.u16())) }
func (r *reader) vec24() []byte { return r.bytes(r.u24()) }
func (r *reader) empty() bool   { return !r.bad && len(r.b) == 0 }

// more reports whether a loop over r should continue: no error so far and
// bytes left. Callers check r.bad after the loop.
func (r *reader) more() bool { return !r.bad && len(r.b) > 0 }

func appendU24(b []byte, n int) []byte { return append(b, byte(n>>16), byte(n>>8), byte(n)) }

func appendVec8(b, v []byte) []byte { return append(append(b, byte(len(v))), v...) }

func appendVec16(b, v []byte) []byte {
	return append(binary.BigEndian.AppendUint16(b, uint16(len(v))), v...)
}

func appendVec24(b, v []byte) []byte { return append(appendU24(b, len(v)), v...) }

type extension struct {
	typ  uint16
	data []byte
}

func parseExtensions(r *reader) ([]extension, error) {
	if r.empty() {
		return nil, nil
	}
	er := reader{b: r.vec16()}
	var exts []extension
	seen := map[uint16]bool{}
	for er.more() {
		t := er.u16()
		d := er.vec16()
		if er.bad {
			return nil, errDecode
		}
		if seen[t] {
			return nil, errDecode // RFC 5246 7.4.1.4: no duplicates
		}
		seen[t] = true
		exts = append(exts, extension{t, d})
	}
	if r.bad || er.bad {
		return nil, errDecode
	}
	return exts, nil
}

func appendExtensions(b []byte, exts []extension) []byte {
	if len(exts) == 0 {
		return b
	}
	var e []byte
	for _, x := range exts {
		e = binary.BigEndian.AppendUint16(e, x.typ)
		e = appendVec16(e, x.data)
	}
	return appendVec16(b, e)
}

func findExt(exts []extension, t uint16) ([]byte, bool) {
	for _, e := range exts {
		if e.typ == t {
			return e.data, true
		}
	}
	return nil, false
}

type clientHello struct {
	version      uint16
	random       []byte
	sessionID    []byte
	cookie       []byte
	cipherSuites []uint16
	compression  []byte
	exts         []extension
}

func (m *clientHello) marshal() []byte {
	b := binary.BigEndian.AppendUint16(nil, m.version)
	b = append(b, m.random...)
	b = appendVec8(b, m.sessionID)
	b = appendVec8(b, m.cookie)
	cs := make([]byte, 0, 2*len(m.cipherSuites))
	for _, s := range m.cipherSuites {
		cs = binary.BigEndian.AppendUint16(cs, s)
	}
	b = appendVec16(b, cs)
	b = appendVec8(b, []byte{0})
	return appendExtensions(b, m.exts)
}

func parseClientHello(b []byte) (*clientHello, error) {
	r := reader{b: b}
	m := &clientHello{version: r.u16(), random: r.bytes(32), sessionID: r.vec8(), cookie: r.vec8()}
	cs := reader{b: r.vec16()}
	for cs.more() {
		m.cipherSuites = append(m.cipherSuites, cs.u16())
	}
	m.compression = r.vec8()
	if r.bad || cs.bad || len(m.sessionID) > 32 || len(m.cookie) > 255 {
		return nil, errDecode
	}
	var err error
	if m.exts, err = parseExtensions(&r); err != nil {
		return nil, err
	}
	if !r.empty() {
		return nil, errDecode
	}
	return m, nil
}

type serverHello struct {
	version     uint16
	random      []byte
	sessionID   []byte
	cipherSuite uint16
	exts        []extension
}

func (m *serverHello) marshal() []byte {
	b := binary.BigEndian.AppendUint16(nil, m.version)
	b = append(b, m.random...)
	b = appendVec8(b, m.sessionID)
	b = binary.BigEndian.AppendUint16(b, m.cipherSuite)
	b = append(b, 0)
	return appendExtensions(b, m.exts)
}

func parseServerHello(b []byte) (*serverHello, error) {
	r := reader{b: b}
	m := &serverHello{version: r.u16(), random: r.bytes(32), sessionID: r.vec8(), cipherSuite: r.u16()}
	if comp := r.u8(); comp != 0 || r.bad {
		return nil, errDecode
	}
	var err error
	if m.exts, err = parseExtensions(&r); err != nil {
		return nil, err
	}
	if !r.empty() {
		return nil, errDecode
	}
	return m, nil
}

func parseHelloVerifyRequest(b []byte) (cookie []byte, err error) {
	r := reader{b: b}
	r.u16()
	cookie = r.vec8()
	if !r.empty() {
		return nil, errDecode
	}
	return cookie, nil
}

func marshalCertificate(chain [][]byte) []byte {
	var l []byte
	for _, c := range chain {
		l = appendVec24(l, c)
	}
	return appendVec24(nil, l)
}

func parseCertificate(b []byte) ([][]byte, error) {
	r := reader{b: b}
	lr := reader{b: r.vec24()}
	if !r.empty() {
		return nil, errDecode
	}
	var chain [][]byte
	for lr.more() {
		c := lr.vec24()
		if lr.bad || len(c) == 0 {
			return nil, errDecode
		}
		chain = append(chain, c)
	}
	if lr.bad {
		return nil, errDecode
	}
	return chain, nil
}

// Named groups.
const (
	groupP256   uint16 = 23
	groupP384   uint16 = 24
	groupX25519 uint16 = 29
)

// Signature schemes (RFC 8446 names; values shared with TLS 1.2's
// hash/signature pairs).
const (
	sigRSAPKCS1SHA256   uint16 = 0x0401
	sigRSAPKCS1SHA384   uint16 = 0x0501
	sigRSAPKCS1SHA512   uint16 = 0x0601
	sigECDSAP256SHA256  uint16 = 0x0403
	sigECDSAP384SHA384  uint16 = 0x0503
	sigECDSAP521SHA512  uint16 = 0x0603
	sigRSAPSSRSAESHA256 uint16 = 0x0804
	sigRSAPSSRSAESHA384 uint16 = 0x0805
	sigRSAPSSRSAESHA512 uint16 = 0x0806
	sigEd25519          uint16 = 0x0807
)

var supportedSigSchemes = []uint16{
	sigECDSAP256SHA256, sigEd25519, sigRSAPSSRSAESHA256, sigRSAPKCS1SHA256,
	sigECDSAP384SHA384, sigRSAPSSRSAESHA384, sigRSAPKCS1SHA384,
	sigECDSAP521SHA512, sigRSAPSSRSAESHA512, sigRSAPKCS1SHA512,
}

func marshalU16List(v []uint16) []byte {
	b := make([]byte, 0, 2*len(v))
	for _, x := range v {
		b = binary.BigEndian.AppendUint16(b, x)
	}
	return appendVec16(nil, b)
}

func parseU16List(b []byte) ([]uint16, bool) {
	r := reader{b: b}
	lr := reader{b: r.vec16()}
	if !r.empty() || len(lr.b)%2 != 0 {
		return nil, false
	}
	var out []uint16
	for lr.more() {
		out = append(out, lr.u16())
	}
	return out, !lr.bad
}

// serverKeyExchange for ECDHE: curve_type named_curve(3), group, public
// key, then the signature.
type serverKeyExchange struct {
	group  uint16
	public []byte
	scheme uint16
	sig    []byte
}

func (m *serverKeyExchange) params() []byte {
	b := []byte{3}
	b = binary.BigEndian.AppendUint16(b, m.group)
	return appendVec8(b, m.public)
}

func (m *serverKeyExchange) marshal() []byte {
	b := m.params()
	b = binary.BigEndian.AppendUint16(b, m.scheme)
	return appendVec16(b, m.sig)
}

func parseServerKeyExchange(b []byte) (*serverKeyExchange, error) {
	r := reader{b: b}
	if r.u8() != 3 {
		return nil, errDecode
	}
	m := &serverKeyExchange{group: r.u16(), public: r.vec8(), scheme: r.u16(), sig: r.vec16()}
	if !r.empty() || len(m.public) == 0 {
		return nil, errDecode
	}
	return m, nil
}

type certificateRequest struct {
	certTypes []byte
	schemes   []uint16
	cas       [][]byte
}

func (m *certificateRequest) marshal() []byte {
	b := appendVec8(nil, m.certTypes)
	b = append(b, marshalU16List(m.schemes)...)
	var cas []byte
	for _, c := range m.cas {
		cas = appendVec16(cas, c)
	}
	return appendVec16(b, cas)
}

func parseCertificateRequest(b []byte) (*certificateRequest, error) {
	r := reader{b: b}
	m := &certificateRequest{certTypes: r.vec8()}
	sl := r.vec16()
	sr := reader{b: sl}
	for sr.more() {
		m.schemes = append(m.schemes, sr.u16())
	}
	car := reader{b: r.vec16()}
	for car.more() {
		m.cas = append(m.cas, car.vec16())
	}
	if !r.empty() || sr.bad || car.bad {
		return nil, errDecode
	}
	return m, nil
}

func parseSignature(b []byte) (scheme uint16, sig []byte, err error) {
	r := reader{b: b}
	scheme = r.u16()
	sig = r.vec16()
	if !r.empty() {
		return 0, nil, errDecode
	}
	return scheme, sig, nil
}

func marshalSignature(scheme uint16, sig []byte) []byte {
	return appendVec16(binary.BigEndian.AppendUint16(nil, scheme), sig)
}

// useSRTP extension (RFC 5764 section 4.1.1).
func marshalUseSRTP(profiles []SRTPProtectionProfile, mki []byte) []byte {
	l := make([]uint16, len(profiles))
	for i, p := range profiles {
		l[i] = uint16(p)
	}
	return appendVec8(marshalU16List(l), mki)
}

func parseUseSRTP(b []byte) ([]SRTPProtectionProfile, []byte, bool) {
	r := reader{b: b}
	lr := reader{b: r.vec16()}
	mki := r.vec8()
	if !r.empty() || len(lr.b)%2 != 0 || len(lr.b) == 0 {
		return nil, nil, false
	}
	var out []SRTPProtectionProfile
	for lr.more() {
		out = append(out, SRTPProtectionProfile(lr.u16()))
	}
	return out, mki, !lr.bad
}

func marshalALPN(protos []string) []byte {
	var l []byte
	for _, p := range protos {
		l = appendVec8(l, []byte(p))
	}
	return appendVec16(nil, l)
}

func parseALPN(b []byte) ([]string, bool) {
	r := reader{b: b}
	lr := reader{b: r.vec16()}
	if !r.empty() {
		return nil, false
	}
	var out []string
	for lr.more() {
		p := lr.vec8()
		if len(p) == 0 {
			return nil, false
		}
		out = append(out, string(p))
	}
	return out, !lr.bad && len(out) > 0
}

// handshakeMessage is a reassembled handshake message.
type handshakeMessage struct {
	typ   byte
	seq   uint16
	body  []byte
	epoch uint16 // record epoch it arrived in
}

// raw returns the message as it enters the transcript: the 12-byte DTLS
// header with fragment_offset 0 and fragment_length = length.
func (m *handshakeMessage) raw() []byte {
	b := make([]byte, 0, handshakeHeaderLen+len(m.body))
	b = append(b, m.typ)
	b = appendU24(b, len(m.body))
	b = binary.BigEndian.AppendUint16(b, m.seq)
	b = appendU24(b, 0)
	b = appendU24(b, len(m.body))
	return append(b, m.body...)
}
