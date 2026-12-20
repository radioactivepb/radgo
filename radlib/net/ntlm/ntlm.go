// Package ntlm builds NTLM authentication messages (MS-NLMP): the
// NEGOTIATE message, and the AUTHENTICATE message in reply to a server
// CHALLENGE, using NTLMv2 when the server negotiates extended session
// security (as curl does) and NTLMv1 otherwise.
//
// # Quick start
//
//	neg := ntlm.Negotiate()                   // NEGOTIATE, sent first
//	ch, err := ntlm.ParseChallenge(serverMsg) // CHALLENGE from the server
//	auth := ntlm.Authenticate(ch, ntlm.Credentials{
//		Domain: "CORP", User: "alice", Password: password,
//	})
//
// # Status
//
// Stable: inside the v2 compatibility promise (API.md, "Stability and
// experimental packages").
package ntlm

import (
	"bytes"
	"crypto/des"
	"crypto/hmac"
	"crypto/md5"
	"crypto/rand"
	"encoding/binary"
	"errors"
	"strings"
	"time"
	"unicode/utf16"

	"git.radon.win/radon/radlib-go/v2/crypto/md4"
)

// Negotiate flags.
const (
	FlagUnicode       = 0x00000001
	FlagOEM           = 0x00000002
	FlagRequestTarget = 0x00000004
	FlagNTLM          = 0x00000200
	FlagAlwaysSign    = 0x00008000
	FlagNTLM2Key      = 0x00080000
	FlagTargetInfo    = 0x00800000
)

const signature = "NTLMSSP\x00"

// Negotiate returns the type-1 message (as curl sends it).
func Negotiate() []byte {
	b := []byte(signature)
	b = binary.LittleEndian.AppendUint32(b, 1)
	b = binary.LittleEndian.AppendUint32(b, FlagOEM|FlagRequestTarget|FlagNTLM|FlagAlwaysSign|FlagNTLM2Key)
	return append(b, make([]byte, 16)...) // empty domain and workstation buffers
}

// Challenge is a parsed type-2 message.
type Challenge struct {
	Flags      uint32
	Nonce      [8]byte
	TargetName []byte
	TargetInfo []byte
}

func secBuf(msg []byte, off int) ([]byte, error) {
	if len(msg) < off+8 {
		return nil, errors.New("ntlm: truncated message")
	}
	l := int(binary.LittleEndian.Uint16(msg[off:]))
	o := int(binary.LittleEndian.Uint32(msg[off+4:]))
	if l == 0 {
		return nil, nil
	}
	if o < 0 || l > len(msg)-o { // no o+l: it wraps on 32-bit
		return nil, errors.New("ntlm: buffer out of range")
	}
	return msg[o : o+l], nil
}

// ParseChallenge parses a type-2 message.
func ParseChallenge(msg []byte) (*Challenge, error) {
	if len(msg) < 32 || string(msg[:8]) != signature || binary.LittleEndian.Uint32(msg[8:]) != 2 {
		return nil, errors.New("ntlm: not a CHALLENGE message")
	}
	c := &Challenge{Flags: binary.LittleEndian.Uint32(msg[20:])}
	copy(c.Nonce[:], msg[24:32])
	var err error
	// The target name is informational only (curl ignores it), so a bad
	// buffer there does not invalidate the challenge.
	c.TargetName, _ = secBuf(msg, 12)
	if len(msg) >= 48 && c.Flags&FlagTargetInfo != 0 {
		if c.TargetInfo, err = secBuf(msg, 40); err != nil {
			return nil, err
		}
	}
	return c, nil
}

func utf16le(s string) []byte {
	u := utf16.Encode([]rune(s))
	b := make([]byte, 2*len(u))
	for i, v := range u {
		binary.LittleEndian.PutUint16(b[2*i:], v)
	}
	return b
}

// NTHash is MD4 of the UTF-16LE password (NTOWFv1).
func NTHash(password string) []byte {
	h := md4.Sum(utf16le(password))
	return h[:]
}

// LMHash is LMOWFv1.
func LMHash(password string) []byte {
	p := make([]byte, 14)
	copy(p, strings.ToUpper(password))
	magic := []byte("KGS!@#$%")
	out := make([]byte, 16)
	desEncrypt(out[:8], p[:7], magic)
	desEncrypt(out[8:], p[7:14], magic)
	return out
}

// NTLMv2Hash is NTOWFv2.
func NTLMv2Hash(user, domain, password string) []byte {
	m := hmac.New(md5.New, NTHash(password))
	m.Write(utf16le(strings.ToUpper(user) + domain))
	return m.Sum(nil)
}

func expandKey(k7 []byte) []byte {
	k := make([]byte, 8)
	k[0] = k7[0]
	k[1] = k7[0]<<7 | k7[1]>>1
	k[2] = k7[1]<<6 | k7[2]>>2
	k[3] = k7[2]<<5 | k7[3]>>3
	k[4] = k7[3]<<4 | k7[4]>>4
	k[5] = k7[4]<<3 | k7[5]>>5
	k[6] = k7[5]<<2 | k7[6]>>6
	k[7] = k7[6] << 1
	for i, b := range k {
		// odd parity in the low bit
		p := b >> 1
		p ^= p >> 4
		p ^= p >> 2
		p ^= p >> 1
		k[i] = b&0xfe | (^p & 1)
	}
	return k
}

func desEncrypt(dst, key7, src []byte) {
	c, _ := des.NewCipher(expandKey(key7))
	c.Encrypt(dst, src)
}

// v1Response computes DESL(K, challenge) for a 16-byte hash.
func v1Response(hash16 []byte, nonce [8]byte) []byte {
	k := make([]byte, 21)
	copy(k, hash16)
	out := make([]byte, 24)
	desEncrypt(out[0:8], k[0:7], nonce[:])
	desEncrypt(out[8:16], k[7:14], nonce[:])
	desEncrypt(out[16:24], k[14:21], nonce[:])
	return out
}

// Credentials for the AUTHENTICATE message.
type Credentials struct {
	User, Domain, Password string
	Workstation            string
}

// SplitUser splits "DOMAIN\user" or "DOMAIN/user".
func SplitUser(s string) (domain, user string) {
	// Like curl: a backslash separator wins over a slash.
	i := strings.IndexByte(s, '\\')
	if i < 0 {
		i = strings.IndexByte(s, '/')
	}
	if i >= 0 {
		return s[:i], s[i+1:]
	}
	return "", s
}

// now and randRead are replaceable in tests.
var (
	now      = time.Now
	randRead = rand.Read
)

// Authenticate builds the type-3 message answering ch. Like curl, it
// answers with NTLMv2 when the server negotiated extended session security
// (NTLM2 key) and with NTLMv1 otherwise, and echoes the server's flags.
func Authenticate(ch *Challenge, cr Credentials) []byte {
	var lm, nt []byte
	flags := ch.Flags
	if flags&FlagNTLM2Key != 0 {
		var cc [8]byte
		randRead(cc[:])
		lm, nt = v2Responses(ch, cr, cc, now())
	} else {
		lm = v1Response(LMHash(cr.Password), ch.Nonce)
		nt = v1Response(NTHash(cr.Password), ch.Nonce)
	}
	unicode := flags&FlagUnicode != 0
	enc := func(s string) []byte {
		if unicode {
			return utf16le(s)
		}
		return []byte(s)
	}
	domain, user, host := enc(cr.Domain), enc(cr.User), enc(cr.Workstation)
	const hdr = 64
	var payload bytes.Buffer
	b := []byte(signature)
	b = binary.LittleEndian.AppendUint32(b, 3)
	field := func(data []byte) {
		off := hdr + payload.Len()
		b = binary.LittleEndian.AppendUint16(b, uint16(len(data)))
		b = binary.LittleEndian.AppendUint16(b, uint16(len(data)))
		b = binary.LittleEndian.AppendUint32(b, uint32(off))
		payload.Write(data)
	}
	field(lm)
	field(nt)
	field(domain)
	field(user)
	field(host)
	b = append(b, 0, 0, 0, 0, 0, 0, 0, 0) // no session key
	b = binary.LittleEndian.AppendUint32(b, flags)
	return append(b, payload.Bytes()...)
}

func v2Responses(ch *Challenge, cr Credentials, cc [8]byte, t time.Time) (lm, nt []byte) {
	h := NTLMv2Hash(cr.User, cr.Domain, cr.Password)
	ts := uint64(t.Unix()+11644473600)*10000000 + uint64(t.Nanosecond()/100)
	blob := []byte{1, 1, 0, 0, 0, 0, 0, 0}
	blob = binary.LittleEndian.AppendUint64(blob, ts)
	blob = append(blob, cc[:]...)
	blob = append(blob, 0, 0, 0, 0)
	blob = append(blob, ch.TargetInfo...)
	blob = append(blob, 0, 0, 0, 0)
	m := hmac.New(md5.New, h)
	m.Write(ch.Nonce[:])
	m.Write(blob)
	nt = append(m.Sum(nil), blob...)
	m = hmac.New(md5.New, h)
	m.Write(ch.Nonce[:])
	m.Write(cc[:])
	lm = append(m.Sum(nil), cc[:]...)
	return lm, nt
}
