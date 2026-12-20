// Package srtp implements the Secure Real-time Transport Protocol (RFC
// 3711) and its AES-GCM mode (RFC 7714) for RTP and RTCP: the
// AES_CM_128_HMAC_SHA1_80, AES_CM_128_HMAC_SHA1_32, AEAD_AES_128_GCM and
// AEAD_AES_256_GCM protection profiles used by WebRTC.
//
// A Context protects one direction of a session. With DTLS-SRTP (RFC
// 5764) the keys come from the DTLS exporter; SplitKeys divides that
// material into the local and remote master keys:
//
//	ekm, _ := state.ExportKeyingMaterial("EXTRACTOR-dtls_srtp", nil, srtp.KeyingMaterialLen(profile))
//	lk, ls, rk, rs := srtp.SplitKeys(profile, ekm, isClient)
//	out, _ := srtp.NewContext(profile, lk, ls)
//	in, _ := srtp.NewContext(profile, rk, rs)
//	wire, _ := out.EncryptRTP(nil, rtpPacket)
//	plain, err := in.DecryptRTP(nil, wire)
//
// Contexts track the rollover counter and replay window per SSRC. They
// are safe for concurrent use. Master key identifiers (MKI) and key
// derivation rates other than zero are not supported (WebRTC uses
// neither).
//
// # Status
//
// Experimental: one of the WebRTC building blocks, parked before the
// stack was finished (there is no SCTP or peer connection yet), so the
// API may change when it is. Checked against the RFC 3711 vectors and
// Pion SRTP, and reviewed closely.
package srtp

import (
	"crypto/aes"
	"crypto/cipher"
	"crypto/hmac"
	"crypto/sha1"
	"crypto/subtle"
	"encoding/binary"
	"errors"
	"hash"
	"sync"
)

// Profile is an SRTP protection profile, numbered as in the DTLS use_srtp
// extension (RFC 5764, RFC 7714).
type Profile uint16

// Protection profiles.
const (
	AES128_CM_HMAC_SHA1_80 Profile = 0x0001
	AES128_CM_HMAC_SHA1_32 Profile = 0x0002
	AEAD_AES_128_GCM       Profile = 0x0007
	AEAD_AES_256_GCM       Profile = 0x0008
)

// String returns the Profile as readable text.
func (p Profile) String() string {
	switch p {
	case AES128_CM_HMAC_SHA1_80:
		return "SRTP_AES128_CM_HMAC_SHA1_80"
	case AES128_CM_HMAC_SHA1_32:
		return "SRTP_AES128_CM_HMAC_SHA1_32"
	case AEAD_AES_128_GCM:
		return "SRTP_AEAD_AES_128_GCM"
	case AEAD_AES_256_GCM:
		return "SRTP_AEAD_AES_256_GCM"
	}
	return "unknown SRTP profile"
}

// KeyLen and SaltLen return the master key and salt sizes of p.
func (p Profile) KeyLen() int {
	if p == AEAD_AES_256_GCM {
		return 32
	}
	return 16
}

// SaltLen returns the master salt size.
func (p Profile) SaltLen() int {
	if p.aead() {
		return 12
	}
	return 14
}

func (p Profile) aead() bool { return p == AEAD_AES_128_GCM || p == AEAD_AES_256_GCM }

func (p Profile) valid() bool {
	switch p {
	case AES128_CM_HMAC_SHA1_80, AES128_CM_HMAC_SHA1_32, AEAD_AES_128_GCM, AEAD_AES_256_GCM:
		return true
	}
	return false
}

// rtpTagLen is the RTP authentication tag (or AEAD tag) length.
func (p Profile) rtpTagLen() int {
	switch p {
	case AES128_CM_HMAC_SHA1_80:
		return 10
	case AES128_CM_HMAC_SHA1_32:
		return 4
	}
	return 16
}

// rtcpTagLen: SRTCP always uses the 80-bit tag with HMAC-SHA1 (RFC 5764
// section 4.1.2).
func (p Profile) rtcpTagLen() int {
	if p.aead() {
		return 16
	}
	return 10
}

// KeyingMaterialLen is the number of exporter bytes DTLS-SRTP needs.
func KeyingMaterialLen(p Profile) int { return 2 * (p.KeyLen() + p.SaltLen()) }

// SplitKeys divides DTLS-SRTP keying material (RFC 5764 section 4.2:
// client key, server key, client salt, server salt) into this side's and
// the peer's master key and salt. The results alias ekm. SplitKeys panics
// if ekm is shorter than KeyingMaterialLen(p): that is a programming
// error, not something a peer can cause.
func SplitKeys(p Profile, ekm []byte, isClient bool) (localKey, localSalt, remoteKey, remoteSalt []byte) {
	k, s := p.KeyLen(), p.SaltLen()
	if len(ekm) < 2*(k+s) {
		panic("srtp: SplitKeys needs KeyingMaterialLen(profile) bytes of keying material")
	}
	ck, sk := ekm[:k], ekm[k:2*k]
	cs, ss := ekm[2*k:2*k+s], ekm[2*k+s:2*k+2*s]
	if isClient {
		return ck, cs, sk, ss
	}
	return sk, ss, ck, cs
}

// Errors.
var (
	ErrAuth       = errors.New("srtp: authentication failed")
	ErrReplay     = errors.New("srtp: replayed or too old packet")
	ErrShort      = errors.New("srtp: packet too short")
	ErrBadProfile = errors.New("srtp: unsupported protection profile")
	ErrBadKey     = errors.New("srtp: wrong master key or salt length")
	ErrIndexLimit = errors.New("srtp: packet index exhausted; rekey")
)

// Labels of RFC 3711 section 4.3.1.
const (
	labelRTPEnc   = 0
	labelRTPAuth  = 1
	labelRTPSalt  = 2
	labelRTCPEnc  = 3
	labelRTCPAuth = 4
	labelRTCPSalt = 5
)

// deriveKey is the AES-CM key derivation function with kdr = 0.
func deriveKey(block cipher.Block, masterSalt []byte, label byte, n int) []byte {
	var x [16]byte
	copy(x[:14], masterSalt) // 96-bit GCM salts are zero padded (RFC 7714 11)
	x[7] ^= label
	out := make([]byte, n)
	cipher.NewCTR(block, x[:]).XORKeyStream(out, out)
	return out
}

type keys struct {
	block cipher.Block
	aead  cipher.AEAD
	salt  []byte
	auth  hash.Hash
}

func newKeys(p Profile, master cipher.Block, masterSalt []byte, enc, auth, salt byte) (*keys, error) {
	k := &keys{}
	ek := deriveKey(master, masterSalt, enc, p.KeyLen())
	b, err := aes.NewCipher(ek)
	if err != nil {
		return nil, err
	}
	k.block = b
	if p.aead() {
		if k.aead, err = cipher.NewGCM(b); err != nil {
			return nil, err
		}
		k.salt = deriveKey(master, masterSalt, salt, 12)
		return k, nil
	}
	k.salt = deriveKey(master, masterSalt, salt, 14)
	k.auth = hmac.New(sha1.New, deriveKey(master, masterSalt, auth, 20))
	return k, nil
}

// Context holds the session keys and per-SSRC state for one direction.
type Context struct {
	profile Profile
	rtp     *keys
	rtcp    *keys

	mu         sync.Mutex
	streams    map[uint32]*stream
	rtcpOut    map[uint32]uint32 // last SRTCP index sent per sender SSRC
	rtcpReplay map[uint32]*window
	window     int
}

type stream struct {
	roc     uint32
	s       uint16 // highest sequence number seen
	started bool
	replay  window
}

// NewContext derives session keys from a master key and salt.
func NewContext(p Profile, masterKey, masterSalt []byte) (*Context, error) {
	if !p.valid() {
		return nil, ErrBadProfile
	}
	if len(masterKey) != p.KeyLen() || len(masterSalt) != p.SaltLen() {
		return nil, ErrBadKey
	}
	mb, err := aes.NewCipher(masterKey)
	if err != nil {
		return nil, err
	}
	c := &Context{profile: p, streams: map[uint32]*stream{}, rtcpOut: map[uint32]uint32{},
		rtcpReplay: map[uint32]*window{}, window: 128}
	if c.rtp, err = newKeys(p, mb, masterSalt, labelRTPEnc, labelRTPAuth, labelRTPSalt); err != nil {
		return nil, err
	}
	if c.rtcp, err = newKeys(p, mb, masterSalt, labelRTCPEnc, labelRTCPAuth, labelRTCPSalt); err != nil {
		return nil, err
	}
	return c, nil
}

// SetReplayWindow sets the replay window size in packets (default 128;
// at least 64). Larger windows tolerate more reordering. It applies to
// SSRCs first seen after the call, so set it before using the context.
func (c *Context) SetReplayWindow(n int) {
	c.mu.Lock()
	c.window = max(n, 64)
	c.mu.Unlock()
}

// Profile returns the context's protection profile.
func (c *Context) Profile() Profile { return c.profile }

// window is a sliding replay window over 48-bit (or 31-bit) indices.
type window struct {
	top  uint64
	bits []uint64
	any  bool
}

func (w *window) init(n int) {
	if w.bits == nil {
		w.bits = make([]uint64, (n+63)/64)
	}
}

func (w *window) size() uint64 { return uint64(len(w.bits) * 64) }

func (w *window) check(i uint64) bool {
	if !w.any || i > w.top {
		return true
	}
	d := w.top - i
	if d >= w.size() {
		return false
	}
	return w.bits[d/64]&(1<<(d%64)) == 0
}

func (w *window) accept(i uint64) {
	if !w.any {
		w.any, w.top = true, i
		clear(w.bits)
		w.bits[0] = 1
		return
	}
	if i > w.top {
		shift := i - w.top
		w.shift(shift)
		w.top = i
		w.bits[0] |= 1
		return
	}
	d := w.top - i
	w.bits[d/64] |= 1 << (d % 64)
}

// shift moves the window forward by n positions.
func (w *window) shift(n uint64) {
	if n >= w.size() {
		clear(w.bits)
		return
	}
	words, bitsN := int(n/64), n%64
	for i := len(w.bits) - 1; i >= 0; i-- {
		var v uint64
		if j := i - words; j >= 0 {
			v = w.bits[j] << bitsN
			if bitsN > 0 && j-1 >= 0 {
				v |= w.bits[j-1] >> (64 - bitsN)
			}
		}
		w.bits[i] = v
	}
}

// rtpHeaderLen returns the length of the RTP header (fixed header, CSRCs
// and extension).
func rtpHeaderLen(b []byte) (int, bool) {
	if len(b) < 12 || b[0]>>6 != 2 {
		return 0, false
	}
	n := 12 + 4*int(b[0]&0x0f)
	if b[0]&0x10 != 0 {
		if len(b) < n+4 {
			return 0, false
		}
		n += 4 + 4*int(binary.BigEndian.Uint16(b[n+2:]))
	}
	if n > len(b) {
		return 0, false
	}
	return n, true
}

// estimateIndex implements RFC 3711 section 3.3.1.
func (s *stream) estimateIndex(seq uint16) (roc uint32, index uint64) {
	if !s.started {
		return s.roc, uint64(s.roc)<<16 | uint64(seq)
	}
	v := s.roc
	if s.s < 32768 {
		if int(seq)-int(s.s) > 32768 && v > 0 {
			v--
		}
	} else if int(s.s)-32768 > int(seq) {
		v++
	}
	return v, uint64(v)<<16 | uint64(seq)
}

func (s *stream) update(roc uint32, seq uint16) {
	idx := uint64(roc)<<16 | uint64(seq)
	cur := uint64(s.roc)<<16 | uint64(s.s)
	if !s.started || idx > cur {
		s.roc, s.s, s.started = roc, seq, true
	}
}

// stream returns the state of an SSRC, creating and keeping it if needed.
// Only for SSRCs the caller vouches for (sending, SetROC); received
// packets use lookup and keep the state once they have authenticated.
func (c *Context) stream(ssrc uint32) *stream {
	s, isNew := c.lookup(ssrc)
	if isNew {
		c.streams[ssrc] = s
	}
	return s
}

// lookup returns the state of an SSRC, or a fresh one that is not stored
// yet (isNew). A forged packet can carry any SSRC, so the receive path
// stores new state only after authentication; otherwise unauthenticated
// traffic could grow the map without bound.
func (c *Context) lookup(ssrc uint32) (s *stream, isNew bool) {
	if s = c.streams[ssrc]; s != nil {
		return s, false
	}
	s = &stream{}
	s.replay.init(c.window)
	return s, true
}

// SetROC sets the rollover counter of an SSRC, for joining a stream
// mid-way when the ROC is signalled out of band.
func (c *Context) SetROC(ssrc, roc uint32) {
	c.mu.Lock()
	defer c.mu.Unlock()
	s := c.stream(ssrc)
	s.roc = roc
}

// ROC returns the current rollover counter of an SSRC (0 for an SSRC not
// seen yet).
func (c *Context) ROC(ssrc uint32) uint32 {
	c.mu.Lock()
	defer c.mu.Unlock()
	s, _ := c.lookup(ssrc)
	return s.roc
}

// ctrIV builds the AES-CM IV: salt*2^16 XOR SSRC*2^64 XOR index*2^16.
func ctrIV(salt []byte, ssrc uint32, index uint64) []byte {
	iv := make([]byte, 16)
	copy(iv, salt)
	var x [16]byte
	binary.BigEndian.PutUint32(x[4:], ssrc)
	binary.BigEndian.PutUint64(x[8:], index<<16)
	for i := range iv {
		iv[i] ^= x[i]
	}
	return iv
}

func (k *keys) tag(parts ...[]byte) []byte {
	k.auth.Reset()
	for _, p := range parts {
		k.auth.Write(p)
	}
	return k.auth.Sum(nil)
}

// EncryptRTP protects an RTP packet and appends the result to dst.
//
// Each SSRC and sequence number may be encrypted once: a second packet
// with a sequence number already used, or one older than the replay
// window, gets ErrReplay, because reusing a packet index reuses the
// keystream. To retransmit a packet, send the bytes EncryptRTP returned
// the first time (or use RTX on its own SSRC).
func (c *Context) EncryptRTP(dst, packet []byte) ([]byte, error) {
	hl, ok := rtpHeaderLen(packet)
	if !ok {
		return nil, ErrShort
	}
	ssrc := binary.BigEndian.Uint32(packet[8:])
	seq := binary.BigEndian.Uint16(packet[2:])
	c.mu.Lock()
	defer c.mu.Unlock()
	s := c.stream(ssrc)
	// A sender's sequence numbers only move forward (modulo wraps), so
	// a big backwards jump means a wrap.
	roc := s.roc
	switch {
	case s.started && seq < s.s && s.s-seq > 32768:
		roc++ // wrapped forward
	case s.started && seq > s.s && seq-s.s > 32768 && roc > 0:
		roc-- // a late packet from before the last wrap
	}
	if s.started && roc == 0 && s.roc == 0xffffffff {
		return nil, ErrIndexLimit
	}
	index := uint64(roc)<<16 | uint64(seq)
	// Two packets under one index would share a keystream, and with GCM a
	// nonce, which gives away both plaintexts and the authentication key.
	if !s.replay.check(index) {
		return nil, ErrReplay
	}
	s.replay.accept(index)
	s.update(roc, seq)

	out := append(dst, packet...)
	body := out[len(dst):]
	if c.profile.aead() {
		iv := gcmIV(c.rtp.salt, ssrc, roc, seq)
		out = c.rtp.aead.Seal(out[:len(dst)+hl], iv, body[hl:], body[:hl])
		return out, nil
	}
	cipher.NewCTR(c.rtp.block, ctrIV(c.rtp.salt, ssrc, index)).XORKeyStream(body[hl:], body[hl:])
	var rocb [4]byte
	binary.BigEndian.PutUint32(rocb[:], roc)
	t := c.rtp.tag(body, rocb[:])
	return append(out, t[:c.profile.rtpTagLen()]...), nil
}

func gcmIV(salt []byte, ssrc, roc uint32, seq uint16) []byte {
	iv := make([]byte, 12)
	binary.BigEndian.PutUint32(iv[2:], ssrc)
	binary.BigEndian.PutUint32(iv[6:], roc)
	binary.BigEndian.PutUint16(iv[10:], seq)
	for i := range iv {
		iv[i] ^= salt[i]
	}
	return iv
}

// DecryptRTP verifies and decrypts an SRTP packet and appends the RTP
// packet to dst. It returns ErrReplay for duplicates and ErrAuth for
// forged or corrupted packets.
func (c *Context) DecryptRTP(dst, packet []byte) ([]byte, error) {
	tl := c.profile.rtpTagLen()
	if len(packet) < 12+tl {
		return nil, ErrShort
	}
	hl, ok := rtpHeaderLen(packet[:len(packet)-tl])
	if !ok {
		return nil, ErrShort
	}
	ssrc := binary.BigEndian.Uint32(packet[8:])
	seq := binary.BigEndian.Uint16(packet[2:])
	c.mu.Lock()
	defer c.mu.Unlock()
	s, isNew := c.lookup(ssrc)
	roc, index := s.estimateIndex(seq)
	if !s.replay.check(index) {
		return nil, ErrReplay
	}
	var out []byte
	if c.profile.aead() {
		iv := gcmIV(c.rtp.salt, ssrc, roc, seq)
		out = append(dst, packet[:hl]...)
		var err error
		out, err = c.rtp.aead.Open(out, iv, packet[hl:], packet[:hl])
		if err != nil {
			return nil, ErrAuth
		}
	} else {
		body := packet[:len(packet)-tl]
		var rocb [4]byte
		binary.BigEndian.PutUint32(rocb[:], roc)
		t := c.rtp.tag(body, rocb[:])
		if subtle.ConstantTimeCompare(t[:tl], packet[len(packet)-tl:]) != 1 {
			return nil, ErrAuth
		}
		out = append(dst, body...)
		pl := out[len(dst)+hl:]
		cipher.NewCTR(c.rtp.block, ctrIV(c.rtp.salt, ssrc, index)).XORKeyStream(pl, pl)
	}
	if isNew {
		c.streams[ssrc] = s
	}
	s.replay.accept(index)
	s.update(roc, seq)
	return out, nil
}

const rtcpEFlag = 0x80000000

// EncryptRTCP protects an RTCP compound packet and appends it to dst.
func (c *Context) EncryptRTCP(dst, packet []byte) ([]byte, error) {
	if len(packet) < 8 {
		return nil, ErrShort
	}
	ssrc := binary.BigEndian.Uint32(packet[4:])
	// Held to the end: the HMAC state in c.rtcp is shared.
	c.mu.Lock()
	defer c.mu.Unlock()
	// The first index sent is 1, as libsrtp and Pion do.
	idx := c.rtcpOut[ssrc] + 1
	if idx >= 1<<31 {
		return nil, ErrIndexLimit
	}
	c.rtcpOut[ssrc] = idx
	var trailer [4]byte
	binary.BigEndian.PutUint32(trailer[:], idx|rtcpEFlag)
	out := append(dst, packet...)
	body := out[len(dst):]
	if c.profile.aead() {
		iv := gcmRTCPIV(c.rtcp.salt, ssrc, idx)
		aad := append(append([]byte(nil), body[:8]...), trailer[:]...)
		out = c.rtcp.aead.Seal(out[:len(dst)+8], iv, body[8:], aad)
		return append(out, trailer[:]...), nil
	}
	cipher.NewCTR(c.rtcp.block, ctrIV(c.rtcp.salt, ssrc, uint64(idx))).XORKeyStream(body[8:], body[8:])
	out = append(out, trailer[:]...)
	t := c.rtcp.tag(out[len(dst):])
	return append(out, t[:c.profile.rtcpTagLen()]...), nil
}

func gcmRTCPIV(salt []byte, ssrc, idx uint32) []byte {
	iv := make([]byte, 12)
	binary.BigEndian.PutUint32(iv[2:], ssrc)
	binary.BigEndian.PutUint32(iv[8:], idx&^rtcpEFlag)
	for i := range iv {
		iv[i] ^= salt[i]
	}
	return iv
}

// DecryptRTCP verifies and decrypts an SRTCP packet and appends the RTCP
// compound packet to dst.
func (c *Context) DecryptRTCP(dst, packet []byte) ([]byte, error) {
	tl := c.profile.rtcpTagLen()
	if len(packet) < 8+4+tl {
		return nil, ErrShort
	}
	ssrc := binary.BigEndian.Uint32(packet[4:])
	var trailer []byte
	var body []byte
	if c.profile.aead() {
		trailer = packet[len(packet)-4:]
		body = packet[:len(packet)-4] // header || ciphertext || tag
	} else {
		trailer = packet[len(packet)-tl-4 : len(packet)-tl]
		body = packet[:len(packet)-tl-4]
	}
	ti := binary.BigEndian.Uint32(trailer)
	encrypted := ti&rtcpEFlag != 0
	idx := ti &^ rtcpEFlag
	c.mu.Lock()
	defer c.mu.Unlock()
	// As in DecryptRTP, new per-SSRC state is kept only once the packet
	// has authenticated.
	w := c.rtcpReplay[ssrc]
	isNew := w == nil
	if isNew {
		w = &window{}
		w.init(c.window)
	}
	if !w.check(uint64(idx)) {
		return nil, ErrReplay
	}
	var out []byte
	if c.profile.aead() {
		iv := gcmRTCPIV(c.rtcp.salt, ssrc, idx)
		if encrypted {
			aad := append(append([]byte(nil), body[:8]...), trailer...)
			var err error
			out, err = c.rtcp.aead.Open(append(dst, body[:8]...), iv, body[8:], aad)
			if err != nil {
				return nil, ErrAuth
			}
		} else {
			// Unencrypted SRTCP: everything before the tag is AAD.
			if len(body) < 8+16 {
				return nil, ErrShort
			}
			msg := body[:len(body)-16]
			aad := append(append([]byte(nil), msg...), trailer...)
			if _, err := c.rtcp.aead.Open(nil, iv, body[len(body)-16:], aad); err != nil {
				return nil, ErrAuth
			}
			out = append(dst, msg...)
		}
	} else {
		t := c.rtcp.tag(packet[:len(packet)-tl])
		if subtle.ConstantTimeCompare(t[:tl], packet[len(packet)-tl:]) != 1 {
			return nil, ErrAuth
		}
		out = append(dst, body...)
		if encrypted {
			pl := out[len(dst)+8:]
			cipher.NewCTR(c.rtcp.block, ctrIV(c.rtcp.salt, ssrc, uint64(idx))).XORKeyStream(pl, pl)
		}
	}
	if isNew {
		c.rtcpReplay[ssrc] = w
	}
	w.accept(uint64(idx))
	return out, nil
}
