package pdf

import (
	"bytes"
	"crypto/aes"
	"crypto/cipher"
	"crypto/md5"
	"crypto/rc4"
	"crypto/sha256"
	"crypto/sha512"
	"encoding/binary"
	"errors"
	"fmt"
	"unicode/utf8"
)

// ErrUnsupportedSecurity is returned by Open for encryption it cannot
// handle (public-key security and third-party handlers).
var ErrUnsupportedSecurity = errors.New("pdf: unsupported security handler")

type cryptMethod uint8

const (
	cryptNone cryptMethod = iota
	cryptRC4
	cryptAESV2
	cryptAESV3
)

// Perm is the permission bit field (/P) of an encrypted file. A reader is
// expected, not forced, to honour it.
type Perm uint32

// Permission bits, numbered as in the PDF specification (bit 3 is 1<<2).
const (
	PermPrint      Perm = 1 << 2
	PermModify     Perm = 1 << 3
	PermCopy       Perm = 1 << 4
	PermAnnotate   Perm = 1 << 5
	PermFillForms  Perm = 1 << 8
	PermExtract    Perm = 1 << 9 // text and graphics for accessibility
	PermAssemble   Perm = 1 << 10
	PermPrintHigh  Perm = 1 << 11
	permAllDefined      = PermPrint | PermModify | PermCopy | PermAnnotate | PermFillForms | PermExtract | PermAssemble | PermPrintHigh
)

type security struct {
	key        []byte
	rev, ver   int
	stm, str   cryptMethod
	eff        cryptMethod
	cf         map[Name]cryptMethod
	encMeta    bool
	perm       Perm
	ownerAuth  bool
	keyLenByte int
}

// Permissions returns the permission bits of an encrypted file. An
// unencrypted file, or one opened with the owner password, has them all.
func (r *Reader) Permissions() Perm {
	if r.crypt == nil || r.crypt.ownerAuth {
		return permAllDefined
	}
	return r.crypt.perm
}

// OwnerAuthenticated reports whether an encrypted file was opened with its
// owner password.
func (r *Reader) OwnerAuthenticated() bool { return r.crypt != nil && r.crypt.ownerAuth }

var passwordPad = []byte{
	0x28, 0xBF, 0x4E, 0x5E, 0x4E, 0x75, 0x8A, 0x41, 0x64, 0x00, 0x4E, 0x56, 0xFF, 0xFA, 0x01, 0x08,
	0x2E, 0x2E, 0x00, 0xB6, 0xD0, 0x68, 0x3E, 0x80, 0x2F, 0x0C, 0xA9, 0xFE, 0x64, 0x53, 0x69, 0x7A,
}

func padPassword(pw []byte) []byte {
	out := make([]byte, 32)
	n := copy(out, pw)
	copy(out[n:], passwordPad)
	return out
}

// latin1 returns the password in PDFDocEncoding when it fits in Latin-1.
func latin1(s string) ([]byte, bool) {
	b := make([]byte, 0, len(s))
	for _, r := range s {
		if r > 255 {
			return nil, false
		}
		b = append(b, byte(r))
	}
	return b, true
}

func (r *Reader) initSecurity() error {
	enc := r.trailer["Encrypt"]
	if enc == nil {
		return nil
	}
	if ref, ok := enc.(Ref); ok {
		r.encRef = ref
	}
	d, ok := r.resolve(enc).(Dict)
	if !ok {
		return nil // dangling /Encrypt: treat as unencrypted, as others do
	}
	if f, _ := d["Filter"].(Name); f != "Standard" {
		return fmt.Errorf("%w: %s", ErrUnsupportedSecurity, f)
	}
	s := &security{encMeta: true, cf: map[Name]cryptMethod{"Identity": cryptNone}}
	v, _ := Int(d["V"])
	rv, _ := Int(d["R"])
	s.ver, s.rev = int(v), int(rv)
	p, _ := Int(d["P"])
	s.perm = Perm(uint32(int32(p)))
	if b, ok := d["EncryptMetadata"].(bool); ok {
		s.encMeta = b
	}
	length := int64(40)
	if l, ok := Int(d["Length"]); ok && l >= 40 && l <= 256 {
		length = l
	}
	s.keyLenByte = int(length / 8)
	switch s.ver {
	case 0, 1:
		s.keyLenByte = 5
		s.stm, s.str = cryptRC4, cryptRC4
	case 2, 3:
		s.stm, s.str = cryptRC4, cryptRC4
	case 4, 5:
		cfs, _ := r.resolve(d["CF"]).(Dict)
		for name, o := range cfs {
			cd, _ := r.resolve(o).(Dict)
			m := cryptNone
			switch cfm, _ := cd["CFM"].(Name); cfm {
			case "V2":
				m = cryptRC4
				if l, ok := Int(cd["Length"]); ok && s.ver == 4 {
					if l > 0 && l <= 16 {
						s.keyLenByte = int(l)
					} else if l >= 40 && l <= 128 {
						s.keyLenByte = int(l / 8)
					}
				}
			case "AESV2":
				m = cryptAESV2
				if s.ver == 4 {
					s.keyLenByte = 16
				}
			case "AESV3":
				m = cryptAESV3
			}
			s.cf[name] = m
		}
		get := func(k Name) cryptMethod {
			n, ok := d[k].(Name)
			if !ok {
				return cryptNone
			}
			if m, ok := s.cf[n]; ok {
				return m
			}
			return cryptNone
		}
		s.stm, s.str = get("StmF"), get("StrF")
		s.eff = s.stm
		if _, ok := d["EFF"].(Name); ok {
			s.eff = get("EFF")
		}
		if s.ver == 5 {
			s.keyLenByte = 32
		}
	default:
		return fmt.Errorf("%w: /V %d", ErrUnsupportedSecurity, s.ver)
	}
	if s.ver < 4 {
		s.eff = s.stm
	}
	if s.keyLenByte < 5 || s.keyLenByte > 32 {
		s.keyLenByte = 5
	}
	if s.rev < 5 && s.keyLenByte > 16 {
		// The key is cut from an MD5 sum: at most 16 bytes, whatever
		// /Length claims.
		s.keyLenByte = 16
	}
	o := []byte(str(r.resolve(d["O"])))
	u := []byte(str(r.resolve(d["U"])))
	var id0 []byte
	if ids, ok := r.resolve(r.trailer["ID"]).(Array); ok && len(ids) > 0 {
		id0 = []byte(str(r.resolve(ids[0])))
	}
	var key []byte
	if s.rev >= 5 {
		oe := []byte(str(r.resolve(d["OE"])))
		ue := []byte(str(r.resolve(d["UE"])))
		key = s.authV5(r.opt.Password, o, u, oe, ue)
	} else {
		if len(o) < 32 || len(u) < 16 {
			return fmt.Errorf("%w: short /O or /U", ErrMalformed)
		}
		cands := [][]byte{[]byte(r.opt.Password)}
		if l, ok := latin1(r.opt.Password); ok && !bytes.Equal(l, cands[0]) {
			cands = append([][]byte{l}, cands...)
		}
		if r.opt.Password != "" {
			cands = append([][]byte{nil}, cands...) // the empty user password first
		}
		for _, pw := range cands {
			if k := s.authUser(pw, o, u, id0); k != nil {
				key = k
				break
			}
		}
		for _, pw := range cands {
			if pw == nil {
				continue
			}
			if k := s.authOwner(pw, o, u, id0); k != nil {
				key = k
				s.ownerAuth = true
				break
			}
		}
		if key == nil {
			if k := s.authOwner(nil, o, u, id0); k != nil && r.opt.Password == "" {
				key, s.ownerAuth = k, true
			}
		}
	}
	if key == nil {
		return ErrPassword
	}
	s.key = key
	r.crypt = s
	clear(r.cache)
	clear(r.objstms)
	r.objstmBytes = 0
	if r.repaired {
		r.reindexAfterDecrypt()
	}
	return nil
}

func str(o Object) string {
	s, _ := o.(String)
	return string(s)
}

// fileKey is Algorithm 2 of the specification.
func (s *security) fileKey(pw, o []byte, id0 []byte) []byte {
	h := md5.New()
	h.Write(padPassword(pw))
	h.Write(o[:32])
	var p [4]byte
	binary.LittleEndian.PutUint32(p[:], uint32(s.perm))
	h.Write(p[:])
	h.Write(id0)
	if s.rev >= 4 && !s.encMeta {
		h.Write([]byte{0xff, 0xff, 0xff, 0xff})
	}
	k := h.Sum(nil)
	n := s.keyLenByte
	if s.rev == 2 {
		n = 5
	}
	if s.rev >= 3 {
		for i := 0; i < 50; i++ {
			sum := md5.Sum(k[:n])
			k = sum[:]
		}
	}
	return k[:n]
}

func rc4Crypt(key, data []byte) []byte {
	c, err := rc4.NewCipher(key)
	if err != nil {
		return nil
	}
	out := make([]byte, len(data))
	c.XORKeyStream(out, data)
	return out
}

// authUser is Algorithms 4 and 5: it returns the file key when pw is the
// user password.
func (s *security) authUser(pw, o, u, id0 []byte) []byte {
	key := s.fileKey(pw, o, id0)
	if s.rev == 2 {
		if bytes.Equal(rc4Crypt(key, passwordPad), u[:min(32, len(u))]) {
			return key
		}
		return nil
	}
	h := md5.New()
	h.Write(passwordPad)
	h.Write(id0)
	x := h.Sum(nil)
	x = rc4Crypt(key, x)
	k := make([]byte, len(key))
	for i := 1; i <= 19; i++ {
		for j := range key {
			k[j] = key[j] ^ byte(i)
		}
		x = rc4Crypt(k, x)
	}
	if bytes.Equal(x[:16], u[:16]) {
		return key
	}
	return nil
}

// authOwner is Algorithm 7: it recovers the user password from /O.
func (s *security) authOwner(pw, o, u, id0 []byte) []byte {
	sum := md5.Sum(padPassword(pw))
	k := sum[:]
	if s.rev >= 3 {
		for i := 0; i < 50; i++ {
			sum = md5.Sum(k)
			k = sum[:]
		}
	}
	n := s.keyLenByte
	if s.rev == 2 {
		n = 5
	}
	k = k[:n]
	user := append([]byte(nil), o[:32]...)
	if s.rev == 2 {
		user = rc4Crypt(k, user)
	} else {
		x := make([]byte, n)
		for i := 19; i >= 0; i-- {
			for j := range k {
				x[j] = k[j] ^ byte(i)
			}
			user = rc4Crypt(x, user)
		}
	}
	return s.authUser(user, o, u, id0)
}

func (s *security) hashV5(pw, salt, udata []byte) []byte {
	if s.rev == 5 {
		h := sha256.New()
		h.Write(pw)
		h.Write(salt)
		h.Write(udata)
		return h.Sum(nil)
	}
	return hash2B(pw, salt, udata)
}

// hash2B is Algorithm 2.B of ISO 32000-2.
func hash2B(pw, salt, udata []byte) []byte {
	h := sha256.New()
	h.Write(pw)
	h.Write(salt)
	h.Write(udata)
	k := h.Sum(nil)
	for i := 0; ; i++ {
		seq := make([]byte, 0, len(pw)+len(k)+len(udata))
		seq = append(seq, pw...)
		seq = append(seq, k...)
		seq = append(seq, udata...)
		k1 := bytes.Repeat(seq, 64)
		blk, _ := aes.NewCipher(k[:16])
		e := make([]byte, len(k1))
		cipher.NewCBCEncrypter(blk, k[16:32]).CryptBlocks(e, k1)
		sum := 0
		for _, c := range e[:16] {
			sum += int(c)
		}
		switch sum % 3 {
		case 0:
			s := sha256.Sum256(e)
			k = s[:]
		case 1:
			s := sha512.Sum384(e)
			k = s[:]
		default:
			s := sha512.Sum512(e)
			k = s[:]
		}
		if i >= 63 && int(e[len(e)-1]) <= i-31 {
			break
		}
	}
	return k[:32]
}

func (s *security) authV5(password string, o, u, oe, ue []byte) []byte {
	if len(o) < 48 || len(u) < 48 || len(oe) < 32 || len(ue) < 32 {
		return nil
	}
	pw := []byte(password)
	if len(pw) > 127 {
		pw = pw[:127]
		for len(pw) > 0 && !utf8.Valid(pw) {
			pw = pw[:len(pw)-1]
		}
	}
	unwrap := func(k, e []byte) []byte {
		blk, err := aes.NewCipher(k)
		if err != nil {
			return nil
		}
		out := make([]byte, 32)
		cipher.NewCBCDecrypter(blk, make([]byte, 16)).CryptBlocks(out, e[:32])
		return out
	}
	tryOwner := func() []byte {
		if bytes.Equal(s.hashV5(pw, o[32:40], u[:48]), o[:32]) {
			s.ownerAuth = true
			return unwrap(s.hashV5(pw, o[40:48], u[:48]), oe)
		}
		return nil
	}
	if password != "" {
		if k := tryOwner(); k != nil {
			return k
		}
	}
	if bytes.Equal(s.hashV5(pw, u[32:40], nil), u[:32]) {
		return unwrap(s.hashV5(pw, u[40:48], nil), ue)
	}
	if password == "" {
		return tryOwner()
	}
	// An empty user password still opens the file.
	if bytes.Equal(s.hashV5(nil, u[32:40], nil), u[:32]) {
		return unwrap(s.hashV5(nil, u[40:48], nil), ue)
	}
	return nil
}

func (s *security) objectKey(ref Ref, m cryptMethod) []byte {
	if s.rev >= 5 || m == cryptAESV3 {
		return s.key
	}
	h := md5.New()
	h.Write(s.key)
	h.Write([]byte{byte(ref.Num), byte(ref.Num >> 8), byte(ref.Num >> 16), byte(ref.Gen), byte(ref.Gen >> 8)})
	if m == cryptAESV2 {
		h.Write([]byte("sAlT"))
	}
	return h.Sum(nil)[:min(len(s.key)+5, 16)]
}

func (s *security) decrypt(data []byte, ref Ref, m cryptMethod) []byte {
	switch m {
	case cryptRC4:
		return rc4Crypt(s.objectKey(ref, m), data)
	case cryptAESV2, cryptAESV3:
		if len(data) < 16 {
			return nil
		}
		blk, err := aes.NewCipher(s.objectKey(ref, m))
		if err != nil {
			return nil
		}
		body := data[16:]
		body = body[:len(body)/16*16]
		out := make([]byte, len(body))
		cipher.NewCBCDecrypter(blk, data[:16]).CryptBlocks(out, body)
		if n := len(out); n > 0 {
			if p := int(out[n-1]); p >= 1 && p <= 16 && p <= n {
				ok := true
				for _, c := range out[n-p:] {
					if int(c) != p {
						ok = false
						break
					}
				}
				if ok {
					out = out[:n-p]
				}
			}
		}
		return out
	}
	return data
}

func (s *security) decryptObject(o Object, ref Ref, depth int) Object {
	if depth > maxDepth {
		return o
	}
	switch v := o.(type) {
	case String:
		return String(s.decrypt([]byte(v), ref, s.str))
	case Array:
		for i, e := range v {
			v[i] = s.decryptObject(e, ref, depth+1)
		}
	case Dict:
		if v.Type() == "Sig" || v["ByteRange"] != nil && v["Contents"] != nil {
			// Signature /Contents are never encrypted.
			for k, e := range v {
				if k != "Contents" {
					v[k] = s.decryptObject(e, ref, depth+1)
				}
			}
			return v
		}
		for k, e := range v {
			v[k] = s.decryptObject(e, ref, depth+1)
		}
	}
	return o
}
