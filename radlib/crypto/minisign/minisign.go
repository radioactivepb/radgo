// Package minisign signs and verifies files in the format of Frank
// Denis's minisign tool, which signify, rsign2, Tauri's updater and many
// release pipelines also use.
//
// Keys are Ed25519. Signatures are "prehashed" (Ed25519 over the
// BLAKE2b-512 of the file, minisign's default since 0.10), so large files
// can be signed and verified as a stream; legacy signatures over the
// whole file are still verified. Each signature also carries a trusted
// comment, signed along with it, that Verify returns.
//
// Key files are interchangeable with the minisign CLI: a public key file
// or its one-line form (minisign -P), and secret keys either unencrypted
// (minisign -W) or protected by a password (scrypt, minisign's default).
//
//	priv, _ := minisign.GenerateKey(nil)
//	sig, _ := minisign.Sign(priv, data, "version 1.2.0")
//	comment, err := priv.Public().Verify(data, sig)
//
// # Quick start
//
//	priv, err := minisign.GenerateKey(nil) // once, offline
//	pub := priv.Public()                   // ship pub.String() in the app
//	sig, err := minisign.Sign(priv, file, "app 1.4.0")
//	comment, err := pub.Verify(file, sig)
//
// # Status
//
// Stable: inside the v2 compatibility promise (API.md, "Stability and
// experimental packages").
package minisign

import (
	"bufio"
	"bytes"
	"crypto/ed25519"
	"crypto/rand"
	"crypto/subtle"
	"encoding/base64"
	"encoding/binary"
	"errors"
	"fmt"
	"io"
	"strings"
	"time"

	"git.radon.win/radon/radlib-go/v2/crypto/blake2b"
	"git.radon.win/radon/radlib-go/v2/crypto/scrypt"
)

// Errors.
var (
	ErrFormat    = errors.New("minisign: malformed key or signature")
	ErrKeyID     = errors.New("minisign: signature was made with a different key")
	ErrSignature = errors.New("minisign: signature verification failed")
	ErrPassword  = errors.New("minisign: wrong password or corrupt secret key")
)

var (
	algEd     = [2]byte{'E', 'd'} // key algorithm; legacy signature
	algHashed = [2]byte{'E', 'D'} // prehashed signature
	kdfScrypt = [2]byte{'S', 'c'}
	chkB2     = [2]byte{'B', '2'}
)

// KeyID identifies a key pair. Signatures name the key that made them.
type KeyID [8]byte

// String formats the ID as minisign prints it: 16 upper-case hex digits.
func (id KeyID) String() string {
	return fmt.Sprintf("%016X", binary.LittleEndian.Uint64(id[:]))
}

// PublicKey verifies signatures.
type PublicKey struct {
	ID  KeyID
	Key ed25519.PublicKey
}

// PrivateKey makes signatures.
type PrivateKey struct {
	ID  KeyID
	Key ed25519.PrivateKey
}

// GenerateKey makes a new key pair with a random ID, reading randomness
// from r, or crypto/rand if r is nil.
func GenerateKey(r io.Reader) (*PrivateKey, error) {
	if r == nil {
		r = rand.Reader
	}
	_, sk, err := ed25519.GenerateKey(r)
	if err != nil {
		return nil, err
	}
	k := &PrivateKey{Key: sk}
	if _, err := io.ReadFull(r, k.ID[:]); err != nil {
		return nil, err
	}
	return k, nil
}

// Public returns the public half of k.
func (k *PrivateKey) Public() *PublicKey {
	return &PublicKey{ID: k.ID, Key: k.Key.Public().(ed25519.PublicKey)}
}

// String returns the key's one-line base64 form, as minisign -P takes it.
func (k *PublicKey) String() string {
	b := make([]byte, 0, 42)
	b = append(b, algEd[:]...)
	b = append(b, k.ID[:]...)
	b = append(b, k.Key...)
	return base64.StdEncoding.EncodeToString(b)
}

// Marshal returns the contents of a public key file.
func (k *PublicKey) Marshal() []byte {
	return []byte("untrusted comment: minisign public key " + k.ID.String() + "\n" + k.String() + "\n")
}

// ParsePublicKey reads a public key file, or the bare base64 line.
func ParsePublicKey(text string) (*PublicKey, error) {
	line := ""
	for _, l := range strings.Split(text, "\n") {
		l = strings.TrimSpace(l)
		if l != "" && !strings.HasPrefix(l, "untrusted comment:") {
			line = l
			break
		}
	}
	b, err := base64.StdEncoding.DecodeString(line)
	if err != nil || len(b) != 42 || [2]byte(b[:2]) != algEd {
		return nil, ErrFormat
	}
	k := &PublicKey{Key: ed25519.PublicKey(b[10:])}
	copy(k.ID[:], b[2:10])
	return k, nil
}

// Scrypt cost minisign uses for new secret keys (1 GiB of memory).
const (
	defaultOps = 1 << 25
	defaultMem = 1 << 30
)

// Marshal returns the contents of a secret key file. With a password the
// key is encrypted as minisign does (scrypt with 1 GiB of memory, so this
// takes a few seconds); with none it is stored in the clear, like
// minisign -W.
func (k *PrivateKey) Marshal(password []byte) ([]byte, error) {
	var b []byte
	b = append(b, algEd[:]...)
	var salt [32]byte
	var ops, mem uint64
	if len(password) > 0 {
		b = append(b, kdfScrypt[:]...)
		if _, err := rand.Read(salt[:]); err != nil {
			return nil, err
		}
		ops, mem = defaultOps, defaultMem
	} else {
		b = append(b, 0, 0)
	}
	b = append(b, chkB2[:]...)
	b = append(b, salt[:]...)
	b = binary.LittleEndian.AppendUint64(b, ops)
	b = binary.LittleEndian.AppendUint64(b, mem)
	sec := make([]byte, 0, 104)
	sec = append(sec, k.ID[:]...)
	sec = append(sec, k.Key...)
	chk := checksum(k.ID, k.Key)
	sec = append(sec, chk[:]...)
	if len(password) > 0 {
		if err := xorKDF(sec, password, salt[:], ops, mem); err != nil {
			return nil, err
		}
	}
	b = append(b, sec...)
	return []byte("untrusted comment: minisign encrypted secret key\n" + base64.StdEncoding.EncodeToString(b) + "\n"), nil
}

// ParsePrivateKey reads a secret key file. password is needed only if the
// key is encrypted. A wrong password, a corrupt key or one whose public
// half does not match its seed gives ErrPassword.
//
// Decrypting runs scrypt with the cost the file names: minisign's own
// keys take 1 GiB of memory and a few seconds, and a file asking for
// more than 1 GiB or 16 times the time is refused. Parse only key files
// you trust that far.
func ParsePrivateKey(data, password []byte) (*PrivateKey, error) {
	var line string
	for _, l := range strings.Split(string(data), "\n") {
		l = strings.TrimSpace(l)
		if l != "" && !strings.HasPrefix(l, "untrusted comment:") {
			line = l
			break
		}
	}
	b, err := base64.StdEncoding.DecodeString(line)
	if err != nil || len(b) != 158 || [2]byte(b[:2]) != algEd || [2]byte(b[4:6]) != chkB2 {
		return nil, ErrFormat
	}
	kdf := [2]byte(b[2:4])
	salt := b[6:38]
	ops := binary.LittleEndian.Uint64(b[38:])
	mem := binary.LittleEndian.Uint64(b[46:])
	sec := append([]byte(nil), b[54:]...)
	switch kdf {
	case [2]byte{}:
	case kdfScrypt:
		if len(password) == 0 {
			return nil, errors.New("minisign: secret key is encrypted; a password is needed")
		}
		if err := xorKDF(sec, password, salt, ops, mem); err != nil {
			return nil, err
		}
	default:
		return nil, ErrFormat
	}
	k := &PrivateKey{Key: ed25519.PrivateKey(sec[8:72])}
	copy(k.ID[:], sec[:8])
	chk := checksum(k.ID, k.Key)
	// minisign -W leaves the checksum of an unencrypted key zero.
	zero := kdf == [2]byte{} && bytes.Equal(sec[72:], make([]byte, 32))
	if !zero && subtle.ConstantTimeCompare(chk[:], sec[72:]) != 1 {
		return nil, ErrPassword
	}
	// The stored public half must be the seed's: Ed25519 signs with it,
	// so a wrong one makes signatures nobody can verify, and two
	// signatures of one message under different public halves reveal
	// the secret scalar. An unencrypted key with a zero checksum is not
	// otherwise checked.
	pub := ed25519.NewKeyFromSeed(k.Key.Seed()).Public().(ed25519.PublicKey)
	if subtle.ConstantTimeCompare(pub, k.Key[32:]) != 1 {
		return nil, ErrPassword
	}
	return k, nil
}

func checksum(id KeyID, sk []byte) [32]byte {
	h, _ := blake2b.New256(nil) // unkeyed: cannot fail
	h.Write(algEd[:])
	h.Write(id[:])
	h.Write(sk)
	var c [32]byte
	h.Sum(c[:0])
	return c
}

// xorKDF encrypts or decrypts the secret key block in place with an
// scrypt stream, deriving N, r and p from libsodium's opslimit and
// memlimit as crypto_pwhash_scryptsalsa208sha256 does.
func xorKDF(sec, password, salt []byte, ops, mem uint64) error {
	logN, r, p := pickParams(ops, mem)
	if logN > 24 || p > 16 {
		return errors.New("minisign: secret key asks for an unreasonable scrypt cost")
	}
	ks, err := scrypt.Key(password, salt, 1<<logN, r, p, len(sec))
	if err != nil {
		return err
	}
	for i := range sec {
		sec[i] ^= ks[i]
	}
	return nil
}

func pickParams(ops, mem uint64) (logN uint, r, p int) {
	ops = max(ops, 32768)
	r = 8
	var maxN uint64
	if ops < mem/32 {
		p = 1
		maxN = ops / (uint64(r) * 4)
	} else {
		maxN = mem / (uint64(r) * 128)
	}
	for logN = 1; logN < 63; logN++ {
		if uint64(1)<<logN > maxN/2 {
			break
		}
	}
	if ops >= mem/32 {
		maxrp := (ops / 4) / (uint64(1) << logN)
		maxrp = min(maxrp, 0x3fffffff)
		p = int(maxrp) / r
	}
	return logN, r, p
}

// Signature is a parsed signature file.
type Signature struct {
	KeyID            KeyID
	Prehashed        bool // false for a legacy signature over the whole file
	UntrustedComment string
	TrustedComment   string
	sig, global      [64]byte
}

// ParseSignature reads a signature file (.minisig).
func ParseSignature(data []byte) (*Signature, error) {
	sc := bufio.NewScanner(bytes.NewReader(data))
	sc.Buffer(nil, 64<<10)
	var lines []string
	for sc.Scan() {
		if l := strings.TrimRight(sc.Text(), "\r"); l != "" {
			lines = append(lines, l)
		}
	}
	if len(lines) < 4 {
		return nil, ErrFormat
	}
	s := &Signature{}
	var ok bool
	if s.UntrustedComment, ok = strings.CutPrefix(lines[0], "untrusted comment: "); !ok {
		return nil, ErrFormat
	}
	b, err := base64.StdEncoding.DecodeString(lines[1])
	if err != nil || len(b) != 74 {
		return nil, ErrFormat
	}
	switch [2]byte(b[:2]) {
	case algHashed:
		s.Prehashed = true
	case algEd:
	default:
		return nil, ErrFormat
	}
	copy(s.KeyID[:], b[2:10])
	copy(s.sig[:], b[10:])
	if s.TrustedComment, ok = strings.CutPrefix(lines[2], "trusted comment: "); !ok {
		return nil, ErrFormat
	}
	g, err := base64.StdEncoding.DecodeString(lines[3])
	if err != nil || len(g) != 64 {
		return nil, ErrFormat
	}
	copy(s.global[:], g)
	return s, nil
}

// Marshal returns the signature file contents.
func (s *Signature) Marshal() []byte {
	alg := algEd
	if s.Prehashed {
		alg = algHashed
	}
	b := append(append(alg[:], s.KeyID[:]...), s.sig[:]...)
	return []byte("untrusted comment: " + s.UntrustedComment + "\n" +
		base64.StdEncoding.EncodeToString(b) + "\n" +
		"trusted comment: " + s.TrustedComment + "\n" +
		base64.StdEncoding.EncodeToString(s.global[:]) + "\n")
}

// Sign signs message and returns the signature file contents. An empty
// trustedComment becomes "timestamp:<unix seconds>", as minisign writes.
// Comments must be a single line.
func Sign(k *PrivateKey, message []byte, trustedComment string) ([]byte, error) {
	return SignReader(k, bytes.NewReader(message), trustedComment)
}

// SignReader is Sign for a message read from r, which is hashed as it is
// read.
func SignReader(k *PrivateKey, r io.Reader, trustedComment string) ([]byte, error) {
	if strings.ContainsAny(trustedComment, "\r\n") {
		return nil, errors.New("minisign: trusted comment must be one line")
	}
	if trustedComment == "" {
		trustedComment = fmt.Sprintf("timestamp:%d", time.Now().Unix())
	}
	h, _ := blake2b.New512(nil) // unkeyed: cannot fail
	if _, err := io.Copy(h, r); err != nil {
		return nil, err
	}
	s := &Signature{
		KeyID:            k.ID,
		Prehashed:        true,
		UntrustedComment: "signature from minisign secret key",
		TrustedComment:   trustedComment,
	}
	copy(s.sig[:], ed25519.Sign(k.Key, h.Sum(nil)))
	copy(s.global[:], ed25519.Sign(k.Key, append(s.sig[:], trustedComment...)))
	return s.Marshal(), nil
}

// Verify checks a signature file against message and returns its trusted
// comment.
func (k *PublicKey) Verify(message, sig []byte) (trustedComment string, err error) {
	return k.VerifyReader(bytes.NewReader(message), sig)
}

// VerifyReader is Verify for a message read from r. Prehashed signatures
// are checked as a stream; a legacy signature needs the whole message in
// memory.
func (k *PublicKey) VerifyReader(r io.Reader, sig []byte) (trustedComment string, err error) {
	s, err := ParseSignature(sig)
	if err != nil {
		return "", err
	}
	if s.KeyID != k.ID {
		return "", ErrKeyID
	}
	var msg []byte
	if s.Prehashed {
		h, _ := blake2b.New512(nil) // unkeyed: cannot fail
		if _, err := io.Copy(h, r); err != nil {
			return "", err
		}
		msg = h.Sum(nil)
	} else if msg, err = io.ReadAll(r); err != nil {
		return "", err
	}
	if !ed25519.Verify(k.Key, msg, s.sig[:]) {
		return "", ErrSignature
	}
	if !ed25519.Verify(k.Key, append(s.sig[:], s.TrustedComment...), s.global[:]) {
		return "", ErrSignature
	}
	return s.TrustedComment, nil
}
