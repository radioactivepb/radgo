package bcrypt

import (
	"crypto/rand"
	"crypto/subtle"
	"encoding/base64"
	"errors"
	"fmt"

	"git.radon.win/radon/radgo/radlib/crypto/internal/blowfish"
	"git.radon.win/radon/radgo/radlib/internal/errs"
)

// Cost limits. The work is 2^cost key schedules, so each step doubles
// it: cost 10 took about 80 ms on one core of the shared x86-64 test
// machine (BenchmarkCost10), which puts cost 16 near 5 s and cost 31 near
// two days.
const (
	MinCost        = 4  // lowest cost GenerateFromPassword accepts
	MaxCost        = 31 // highest cost the format can hold
	DefaultCost    = 10 // cost GenerateFromPassword uses for a cost below MinCost
	DefaultMaxCost = 16 // highest cost CompareHashAndPassword computes; see CompareOptions
)

// MaxPasswordLen is the longest password bcrypt can use, in bytes.
// Longer passwords are refused with ErrPasswordTooLong instead of being
// cut silently, as other implementations do.
const MaxPasswordLen = 72

// Errors returned by this package. A malformed hash also gives one of
// the typed errors HashVersionTooNewError, InvalidHashPrefixError or
// InvalidCostError.
var (
	// ErrMismatchedHashAndPassword is returned by CompareHashAndPassword
	// when the password does not match the hash.
	ErrMismatchedHashAndPassword = errors.New("bcrypt: hashedPassword is not the hash of the given password")

	// ErrHashTooShort is returned for a hash shorter than a bcrypt hash
	// (60 bytes).
	ErrHashTooShort = errors.New("bcrypt: hashedSecret too short to be a bcrypted password")

	// ErrPasswordTooLong is returned for a password longer than
	// MaxPasswordLen bytes, both when hashing and when comparing.
	ErrPasswordTooLong = errors.New("bcrypt: password length exceeds 72 bytes")

	// ErrMalformedHash is returned for a hash of the right length that is
	// not a valid bcrypt hash (bad separators or base64).
	ErrMalformedHash = errors.New("bcrypt: malformed hash")

	// ErrUnsupported is wrapped by the error for a hash of a bcrypt
	// variant this package does not compute: "$2$" (no NUL terminator in
	// the key) and "$2x$" (crypt_blowfish's sign-extension bug). It
	// matches errors.ErrUnsupported.
	ErrUnsupported = errs.Unsupported("bcrypt: unsupported hash version")

	// ErrTooLarge is wrapped by the error for a hash whose cost is above
	// the CompareOptions.MaxCost limit.
	ErrTooLarge = errors.New("bcrypt: cost above limit")
)

// HashVersionTooNewError is returned for a hash whose major version is
// not 2. The value is the version byte found.
type HashVersionTooNewError byte

// Error names the version found.
func (e HashVersionTooNewError) Error() string {
	return fmt.Sprintf("bcrypt: bcrypt algorithm version '%c' requested is newer than current version '2'", byte(e))
}

// InvalidHashPrefixError is returned for a hash that does not start with
// '$'. The value is the first byte found.
type InvalidHashPrefixError byte

// Error names the first byte found.
func (e InvalidHashPrefixError) Error() string {
	return fmt.Sprintf("bcrypt: bcrypt hashes must start with '$', but hashedSecret started with '%c'", byte(e))
}

// InvalidCostError is returned for a cost outside MinCost to MaxCost,
// both by GenerateFromPassword and for a stored hash.
type InvalidCostError int

// Error names the cost and the allowed range.
func (e InvalidCostError) Error() string {
	return fmt.Sprintf("bcrypt: cost %d is outside allowed inclusive range %d..%d", int(e), MinCost, MaxCost)
}

// CompareOptions are the limits CompareHashAndPasswordWith applies to a
// stored hash. A nil *CompareOptions means all defaults.
type CompareOptions struct {
	// MaxCost is the highest cost that is computed; a hash with a higher
	// cost fails with an error wrapping ErrTooLarge before any work is
	// done. Zero means DefaultMaxCost (16). A negative value means no
	// limit but the format's own: it and values above MaxCost (31) mean
	// MaxCost.
	MaxCost int
}

const (
	hashLen    = 60 // "$2b$10$" + 22 salt + 31 hash
	saltLen    = 16 // bytes
	encSaltLen = 22
	encHashLen = 31
)

// bcrypt's base64: its own alphabet, no padding.
var b64 = base64.NewEncoding("./ABCDEFGHIJKLMNOPQRSTUVWXYZabcdefghijklmnopqrstuvwxyz0123456789").WithPadding(base64.NoPadding)

// magic is "OrpheanBeholderScryDoubt" as six big-endian words.
var magic = [6]uint32{0x4f727068, 0x65616e42, 0x65686f6c, 0x64657253, 0x63727944, 0x6f756274}

// GenerateFromPassword returns the bcrypt hash of password at the given
// cost, in the "$2b$" format with a random salt from crypto/rand. A cost
// below MinCost means DefaultCost, as in golang.org/x/crypto/bcrypt; a
// cost above MaxCost gives InvalidCostError. A password longer than
// MaxPasswordLen bytes gives ErrPasswordTooLong. Use
// CompareHashAndPassword to check a password against the result.
func GenerateFromPassword(password []byte, cost int) ([]byte, error) {
	if len(password) > MaxPasswordLen {
		return nil, ErrPasswordTooLong
	}
	if cost < MinCost {
		cost = DefaultCost
	}
	if cost > MaxCost {
		return nil, InvalidCostError(cost)
	}
	salt := make([]byte, saltLen)
	if _, err := rand.Read(salt); err != nil {
		return nil, fmt.Errorf("bcrypt: reading random salt: %w", err)
	}
	return generate(password, salt, cost, 'b'), nil
}

// generate builds the full hash string. password is at most 72 bytes and
// salt 16 bytes.
func generate(password, salt []byte, cost int, minor byte) []byte {
	out := make([]byte, 0, hashLen)
	out = append(out, '$', '2', minor, '$', byte('0'+cost/10), byte('0'+cost%10), '$')
	out = b64.AppendEncode(out, salt)
	sum := eksBlowfish(password, salt, cost)
	return b64.AppendEncode(out, sum[:23])
}

// eksBlowfish computes the raw 24-byte bcrypt output; bcrypt hashes
// keep the first 23 bytes.
func eksBlowfish(password, salt []byte, cost int) [24]byte {
	// The key is the password with its NUL terminator ($2a$ and later).
	var keyBuf [MaxPasswordLen + 1]byte
	key := append(keyBuf[:0], password...)
	key = append(key, 0)
	if len(key) > MaxPasswordLen {
		key = key[:MaxPasswordLen]
	}
	c := blowfish.InitState()
	c.ExpandSaltedKey(key, salt)
	for i := uint64(0); i < 1<<uint(cost); i++ {
		c.ExpandKey(key)
		c.ExpandKey(salt)
	}
	w := magic
	for i := 0; i < 64; i++ {
		for j := 0; j < len(w); j += 2 {
			w[j], w[j+1] = c.EncryptWords(w[j], w[j+1])
		}
	}
	var out [24]byte
	for i, v := range w {
		out[4*i] = byte(v >> 24)
		out[4*i+1] = byte(v >> 16)
		out[4*i+2] = byte(v >> 8)
		out[4*i+3] = byte(v)
	}
	clear(keyBuf[:])
	return out
}

// parsed is a decoded hash.
type parsed struct {
	minor byte
	cost  int
	salt  []byte // 16 bytes
}

// parse checks the layout of a "$2a$", "$2b$" or "$2y$" hash.
func parse(h []byte) (parsed, error) {
	var p parsed
	if len(h) < hashLen {
		return p, ErrHashTooShort
	}
	if h[0] != '$' {
		return p, InvalidHashPrefixError(h[0])
	}
	if h[1] != '2' {
		return p, HashVersionTooNewError(h[1])
	}
	if h[2] == '$' {
		return p, fmt.Errorf("%w: $2$", ErrUnsupported)
	}
	switch h[2] {
	case 'a', 'b', 'y':
	case 'x':
		return p, fmt.Errorf("%w: $2x$", ErrUnsupported)
	default:
		return p, ErrMalformedHash
	}
	p.minor = h[2]
	if len(h) != hashLen || h[3] != '$' || h[6] != '$' || !isDigit(h[4]) || !isDigit(h[5]) {
		return p, ErrMalformedHash
	}
	p.cost = int(h[4]-'0')*10 + int(h[5]-'0')
	if p.cost < MinCost || p.cost > MaxCost {
		return p, InvalidCostError(p.cost)
	}
	for _, c := range h[7:] {
		// the decoder would skip CR and LF
		if !(c == '.' || c == '/' || isDigit(c) || 'A' <= c && c <= 'Z' || 'a' <= c && c <= 'z') {
			return p, ErrMalformedHash
		}
	}
	salt, err := b64.DecodeString(string(h[7 : 7+encSaltLen]))
	if err != nil || len(salt) != saltLen {
		return p, ErrMalformedHash
	}
	if _, err := b64.DecodeString(string(h[7+encSaltLen:])); err != nil {
		return p, ErrMalformedHash
	}
	p.salt = salt
	return p, nil
}

func isDigit(c byte) bool { return '0' <= c && c <= '9' }

// CompareHashAndPassword compares a bcrypt hash with a password. It
// returns nil on a match and ErrMismatchedHashAndPassword otherwise.
// It is CompareHashAndPasswordWith with default limits: a hash with a
// cost above DefaultMaxCost (16) is refused with an error wrapping
// ErrTooLarge, since hashes are often stored where an attacker may
// change them. See CompareHashAndPasswordWith for the other errors.
func CompareHashAndPassword(hashedPassword, password []byte) error {
	return CompareHashAndPasswordWith(hashedPassword, password, nil)
}

// CompareHashAndPasswordWith is CompareHashAndPassword with limits from
// opt (nil means defaults). It reads "$2a$", "$2b$" and "$2y$" hashes,
// which all compute the same way here. The comparison of the hash
// values takes constant time.
//
// It returns nil on a match, ErrMismatchedHashAndPassword on a
// mismatch, ErrPasswordTooLong for a password over MaxPasswordLen bytes
// (a hash of such a password made elsewhere covers only its first 72
// bytes, so it never matches here), and for a bad hash ErrHashTooShort,
// ErrMalformedHash, InvalidHashPrefixError, HashVersionTooNewError,
// InvalidCostError, or an error wrapping ErrUnsupported or ErrTooLarge.
func CompareHashAndPasswordWith(hashedPassword, password []byte, opt *CompareOptions) error {
	p, err := parse(hashedPassword)
	if err != nil {
		return err
	}
	maxCost := DefaultMaxCost
	if opt != nil && opt.MaxCost != 0 {
		maxCost = opt.MaxCost
		if maxCost < 0 || maxCost > MaxCost {
			maxCost = MaxCost
		}
	}
	if p.cost > maxCost {
		return fmt.Errorf("%w: cost %d, limit %d", ErrTooLarge, p.cost, maxCost)
	}
	if len(password) > MaxPasswordLen {
		return ErrPasswordTooLong
	}
	sum := eksBlowfish(password, p.salt, p.cost)
	want := b64.AppendEncode(nil, sum[:23])
	if subtle.ConstantTimeCompare(want, hashedPassword[7+encSaltLen:]) != 1 {
		return ErrMismatchedHashAndPassword
	}
	return nil
}

// Cost returns the cost of a bcrypt hash. It returns the same errors as
// CompareHashAndPassword does for a bad hash, except that it applies no
// cost limit.
func Cost(hashedPassword []byte) (int, error) {
	p, err := parse(hashedPassword)
	if err != nil {
		return 0, err
	}
	return p.cost, nil
}
