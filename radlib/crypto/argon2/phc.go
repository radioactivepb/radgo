package argon2

import (
	"crypto/rand"
	"crypto/subtle"
	"encoding/base64"
	"errors"
	"fmt"
	"math"
	"strconv"
	"strings"

	"git.radon.win/radon/radgo/radlib/internal/errs"
)

// Defaults for Params: RFC 9106's second recommended option (section 4),
// with a 16-byte salt and a 32-byte key.
const (
	DefaultTime    = 3         // passes
	DefaultMemory  = 64 * 1024 // KiB (64 MiB)
	DefaultThreads = 4         // lanes
	DefaultSaltLen = 16        // bytes
	DefaultKeyLen  = 32        // bytes
)

// Default limits Verify applies to an encoded hash; see VerifyOptions.
// Together they keep one stored hash to about 64 MiB and 1 s of CPU:
// they admit the package defaults (64 MiB, 3 passes), PHP's (64 MiB,
// 4 passes) and libsodium's interactive limits, but not libsodium's
// moderate or sensitive ones, which need VerifyWith.
const (
	DefaultMaxMemory  = 64 << 10 // KiB (64 MiB)
	DefaultMaxTime    = 16       // passes
	DefaultMaxThreads = 16       // lanes
	// DefaultMaxWork bounds m×t, the KiB of memory processed in all
	// (each pass fills every block once, whatever p): 64 MiB × 4 passes.
	DefaultMaxWork = 4 * DefaultMaxMemory // KiB × passes
)

// MaxEncodedLen is the longest encoded hash Verify reads, in bytes.
// Longer strings fail with an error wrapping ErrTooLarge.
const MaxEncodedLen = 1024

// Errors returned for encoded hashes. Each is wrapped with detail;
// test with errors.Is.
var (
	// ErrInvalidHash is wrapped by the error for a string that is not a
	// valid PHC-format Argon2 hash.
	ErrInvalidHash = errors.New("argon2: invalid encoded hash")

	// ErrUnsupported is wrapped by the error for a well-formed hash this
	// package does not compute: Argon2 version 1.0 (no "v=19") and
	// hashes with a key id or associated data. It matches
	// errors.ErrUnsupported.
	ErrUnsupported = errs.Unsupported("argon2: unsupported hash")

	// ErrTooLarge is wrapped by the error for a hash whose cost
	// parameters are above the VerifyOptions limits, or that is longer
	// than MaxEncodedLen.
	ErrTooLarge = errors.New("argon2: hash parameters above limit")
)

// Params are the Argon2id cost parameters Hash uses and NeedsRehash
// checks against. A nil *Params, and each zero field, means the default.
type Params struct {
	// Time is the number of passes over memory. Zero means DefaultTime.
	Time uint32
	// Memory is the memory size in KiB. Zero means DefaultMemory. It must
	// be at least 8 KiB per thread.
	Memory uint32
	// Threads is the parallelism (lanes). Zero means DefaultThreads.
	Threads uint8
	// SaltLen is the salt length in bytes, at least 8. Zero means
	// DefaultSaltLen.
	SaltLen uint32
	// KeyLen is the hash length in bytes, at least 4. Zero means
	// DefaultKeyLen.
	KeyLen uint32
}

func (p *Params) resolve() Params {
	var r Params
	if p != nil {
		r = *p
	}
	if r.Time == 0 {
		r.Time = DefaultTime
	}
	if r.Memory == 0 {
		r.Memory = DefaultMemory
	}
	if r.Threads == 0 {
		r.Threads = DefaultThreads
	}
	if r.SaltLen == 0 {
		r.SaltLen = DefaultSaltLen
	}
	if r.KeyLen == 0 {
		r.KeyLen = DefaultKeyLen
	}
	return r
}

// VerifyOptions are the limits VerifyWith applies to an encoded hash
// before doing any work, since stored hashes may come from an attacker.
// A nil *VerifyOptions, and each zero field, means the default. A hash
// over a limit fails with an error wrapping ErrTooLarge.
type VerifyOptions struct {
	// MaxMemory is the largest m accepted, in KiB. Zero means
	// DefaultMaxMemory (64 MiB). Memory that does not fit in the address
	// space (over 2 GiB on 32-bit platforms) is refused whatever the
	// limit.
	MaxMemory uint32
	// MaxTime is the largest t (passes) accepted. Zero means
	// DefaultMaxTime.
	MaxTime uint32
	// MaxThreads is the largest p (lanes) accepted; each lane is a
	// goroutine. Zero means DefaultMaxThreads.
	MaxThreads uint8
	// MaxWork is the largest m×t accepted (KiB × passes): the total
	// work, which the lanes share, so p does not multiply it. Zero means
	// DefaultMaxWork (64 MiB × 4 passes, about 1 s of CPU). Raising
	// MaxMemory or MaxTime alone does not raise it.
	MaxWork uint64
}

var b64 = base64.RawStdEncoding.Strict()

// Hash returns the PHC string of an Argon2id hash of password with a
// random salt from crypto/rand, such as
//
//	$argon2id$v=19$m=65536,t=3,p=4$<salt>$<hash>
//
// in the format of the reference implementation (libargon2), libsodium
// and PHP's password_hash. A nil p means the defaults. Hash returns an
// error for parameters the format or RFC 9106 does not allow (memory
// below 8 KiB a thread, salt below 8 bytes, key below 4 bytes). Hash
// does not apply the VerifyOptions limits: a hash made with parameters
// above the defaults needs VerifyWith and raised limits.
func Hash(password []byte, p *Params) (string, error) {
	q := p.resolve()
	switch {
	case q.Memory < 8*uint32(q.Threads):
		return "", fmt.Errorf("argon2: memory %d KiB is below 8 KiB per thread", q.Memory)
	case q.SaltLen < 8:
		return "", errors.New("argon2: salt shorter than 8 bytes")
	case q.KeyLen < 4:
		return "", errors.New("argon2: key shorter than 4 bytes")
	case uint64(q.SaltLen)+uint64(q.KeyLen) > MaxEncodedLen/2:
		return "", errors.New("argon2: salt and key too long to verify")
	case uint64(q.Memory) > uint64(math.MaxInt)/1024:
		return "", errors.New("argon2: memory too large for this platform")
	}
	salt := make([]byte, q.SaltLen)
	if _, err := rand.Read(salt); err != nil {
		return "", fmt.Errorf("argon2: reading random salt: %w", err)
	}
	key := deriveKey(argon2id, password, salt, nil, nil, q.Time, q.Memory, uint32(q.Threads), q.KeyLen)
	return encode(argon2id, q.Memory, q.Time, uint32(q.Threads), salt, key), nil
}

var modeNames = [...]string{argon2d: "argon2d", argon2i: "argon2i", argon2id: "argon2id"}

func encode(mode int, memory, time, threads uint32, salt, key []byte) string {
	var b strings.Builder
	fmt.Fprintf(&b, "$%s$v=%d$m=%d,t=%d,p=%d$", modeNames[mode], Version, memory, time, threads)
	b.WriteString(b64.EncodeToString(salt))
	b.WriteByte('$')
	b.WriteString(b64.EncodeToString(key))
	return b.String()
}

// decoded is a parsed PHC string.
type decoded struct {
	mode                  int
	memory, time, threads uint32
	salt, key             []byte
}

// decode parses a PHC Argon2 string strictly: the field order and
// number syntax of libargon2's encoder, unpadded canonical base64.
func decode(s string) (decoded, error) {
	var d decoded
	if len(s) > MaxEncodedLen {
		return d, fmt.Errorf("%w: encoded hash longer than %d bytes", ErrTooLarge, MaxEncodedLen)
	}
	f := strings.Split(s, "$")
	if len(f) < 2 || f[0] != "" {
		return d, fmt.Errorf("%w: no leading $", ErrInvalidHash)
	}
	switch f[1] {
	case "argon2d":
		d.mode = argon2d
	case "argon2i":
		d.mode = argon2i
	case "argon2id":
		d.mode = argon2id
	default:
		return d, fmt.Errorf("%w: not an argon2 hash", ErrInvalidHash)
	}
	if len(f) == 5 && strings.HasPrefix(f[2], "m=") {
		return d, fmt.Errorf("%w: Argon2 version 1.0 (no v=)", ErrUnsupported)
	}
	if len(f) != 6 {
		return d, fmt.Errorf("%w: want 6 $-separated fields", ErrInvalidHash)
	}
	v, ok := strings.CutPrefix(f[2], "v=")
	if !ok {
		return d, fmt.Errorf("%w: missing version", ErrInvalidHash)
	}
	ver, err := parseUint(v)
	if err != nil {
		return d, err
	}
	if ver != Version {
		return d, fmt.Errorf("%w: version %d", ErrUnsupported, ver)
	}
	ps := strings.Split(f[3], ",")
	if len(ps) > 3 && (strings.HasPrefix(ps[3], "keyid=") || strings.HasPrefix(ps[3], "data=")) {
		return d, fmt.Errorf("%w: key id or associated data", ErrUnsupported)
	}
	if len(ps) != 3 {
		return d, fmt.Errorf("%w: want m=,t=,p=", ErrInvalidHash)
	}
	for i, name := range []string{"m=", "t=", "p="} {
		v, ok := strings.CutPrefix(ps[i], name)
		if !ok {
			return d, fmt.Errorf("%w: want m=,t=,p=", ErrInvalidHash)
		}
		n, err := parseUint(v)
		if err != nil {
			return d, err
		}
		switch i {
		case 0:
			d.memory = n
		case 1:
			d.time = n
		case 2:
			d.threads = n
		}
	}
	if d.time < 1 || d.threads < 1 || d.threads > 1<<24-1 || uint64(d.memory) < 8*uint64(d.threads) {
		return d, fmt.Errorf("%w: parameters out of range", ErrInvalidHash)
	}
	// The decoder skips CR and LF; re-encoding catches them and any other
	// non-canonical form.
	if d.salt, err = b64.DecodeString(f[4]); err != nil || len(d.salt) < 8 || b64.EncodeToString(d.salt) != f[4] {
		return d, fmt.Errorf("%w: bad salt", ErrInvalidHash)
	}
	if d.key, err = b64.DecodeString(f[5]); err != nil || len(d.key) < 4 || b64.EncodeToString(d.key) != f[5] {
		return d, fmt.Errorf("%w: bad hash", ErrInvalidHash)
	}
	return d, nil
}

// parseUint reads a decimal uint32 with no sign and no leading zeros.
func parseUint(s string) (uint32, error) {
	if s == "" || len(s) > 1 && s[0] == '0' || s[0] < '0' || s[0] > '9' {
		return 0, fmt.Errorf("%w: bad number %q", ErrInvalidHash, s)
	}
	n, err := strconv.ParseUint(s, 10, 32)
	if err != nil {
		return 0, fmt.Errorf("%w: bad number %q", ErrInvalidHash, s)
	}
	return uint32(n), nil
}

// Verify reports whether password matches the PHC-format hash encoded
// ($argon2id$, $argon2i$ or $argon2d$, version 19), as made by Hash,
// libargon2, libsodium or PHP. It is VerifyWith with the default limits.
//
// A mismatch is (false, nil). A malformed hash gives an error wrapping
// ErrInvalidHash, an unsupported one ErrUnsupported, and one over the
// limits ErrTooLarge; none of these does any hashing work.
//
// The default limits (64 MiB, m×t at most 64 MiB × 4 passes, 16 lanes)
// keep one stored hash, which may have been edited by an attacker, to
// about 64 MiB and 1 s of CPU. An application should verify with
// VerifyWith and the parameters it writes itself as the limits (see
// Example (PasswordDatabase)), so no stored hash costs more than one it
// made; verifying hashes made with more (libsodium's moderate or
// sensitive limits) needs VerifyWith too.
func Verify(password []byte, encoded string) (bool, error) {
	return VerifyWith(password, encoded, nil)
}

// VerifyWith is Verify with the limits in opt; nil means the defaults.
// The parameters are checked before any memory is allocated, and the
// hash is compared in constant time.
func VerifyWith(password []byte, encoded string, opt *VerifyOptions) (bool, error) {
	d, err := decode(encoded)
	if err != nil {
		return false, err
	}
	maxMem, maxTime, maxThreads := uint32(DefaultMaxMemory), uint32(DefaultMaxTime), uint32(DefaultMaxThreads)
	maxWork := uint64(DefaultMaxWork)
	if opt != nil {
		if opt.MaxWork != 0 {
			maxWork = opt.MaxWork
		}
		if opt.MaxMemory != 0 {
			maxMem = opt.MaxMemory
		}
		if opt.MaxTime != 0 {
			maxTime = opt.MaxTime
		}
		if opt.MaxThreads != 0 {
			maxThreads = uint32(opt.MaxThreads)
		}
	}
	switch {
	case d.memory > maxMem:
		return false, fmt.Errorf("%w: m=%d KiB, limit %d", ErrTooLarge, d.memory, maxMem)
	case d.time > maxTime:
		return false, fmt.Errorf("%w: t=%d, limit %d", ErrTooLarge, d.time, maxTime)
	case d.threads > maxThreads:
		return false, fmt.Errorf("%w: p=%d, limit %d", ErrTooLarge, d.threads, maxThreads)
	case uint64(d.memory)*uint64(d.time) > maxWork:
		return false, fmt.Errorf("%w: m×t=%d KiB×passes, limit %d", ErrTooLarge, uint64(d.memory)*uint64(d.time), maxWork)
	case uint64(d.memory) > uint64(math.MaxInt)/1024:
		return false, fmt.Errorf("%w: m=%d KiB does not fit in memory on this platform", ErrTooLarge, d.memory)
	}
	key := deriveKey(d.mode, password, d.salt, nil, nil, d.time, d.memory, d.threads, uint32(len(d.key)))
	return subtle.ConstantTimeCompare(key, d.key) == 1, nil
}

// NeedsRehash reports whether encoded should be replaced by a new Hash
// with p (nil means the defaults): when it is not a valid Argon2id
// version 19 hash, when its m, t, p or hash length differ from p's, or
// when its salt is shorter than p.SaltLen. Call it after a successful
// Verify, when the password is at hand.
func NeedsRehash(encoded string, p *Params) bool {
	d, err := decode(encoded)
	if err != nil {
		return true
	}
	q := p.resolve()
	return d.mode != argon2id || d.memory != q.Memory || d.time != q.Time ||
		d.threads != uint32(q.Threads) || uint32(len(d.key)) != q.KeyLen ||
		uint32(len(d.salt)) < q.SaltLen
}
