package age

import (
	"crypto/rand"
	"errors"
	"strconv"

	"git.radon.win/radon/radlib-go/v2/crypto/scrypt"
)

const scryptLabel = "age-encryption.org/v1/scrypt"

// Scrypt work factors (log2 of scrypt's N, with r = 8 and p = 1). Memory
// use is 1 KiB << logN: 256 MiB at 18, 1 GiB at 20.
const (
	// DefaultWorkFactor is the work factor ScryptRecipient uses, as the
	// age tool does: about a second on a desktop CPU.
	DefaultWorkFactor = 18

	// DefaultMaxWorkFactor is the highest work factor ScryptIdentity
	// accepts unless SetMaxWorkFactor says otherwise: 20 (1 GiB of
	// memory to decrypt) on 64-bit systems, 18 (256 MiB) on 32-bit
	// ones, where 1 GiB may not fit. The age tool accepts up to 22;
	// this package's scrypt is limited to 20.
	DefaultMaxWorkFactor = 18 + (strconv.IntSize-32)/16
)

// A ScryptRecipient encrypts with a passphrase. It must be the only
// recipient of a file.
type ScryptRecipient struct {
	password   []byte
	workFactor int
}

// NewScryptRecipient returns a recipient for passphrase, which must not
// be empty.
func NewScryptRecipient(passphrase string) (*ScryptRecipient, error) {
	if passphrase == "" {
		return nil, errors.New("age: empty passphrase")
	}
	return &ScryptRecipient{password: []byte(passphrase), workFactor: DefaultWorkFactor}, nil
}

// SetWorkFactor sets the scrypt work factor, from 1 to 20; 0 means
// DefaultWorkFactor. It panics on other values. Tests can use a low one
// to run fast.
func (r *ScryptRecipient) SetWorkFactor(logN int) {
	if logN < 0 || logN > 20 {
		panic("age: invalid scrypt work factor")
	}
	if logN == 0 {
		logN = DefaultWorkFactor
	}
	r.workFactor = logN
}

// Wrap implements Recipient.
func (r *ScryptRecipient) Wrap(fileKey []byte) ([]*Stanza, error) {
	salt := make([]byte, 16)
	if _, err := rand.Read(salt); err != nil {
		return nil, err
	}
	key, err := scrypt.Key(r.password, append([]byte(scryptLabel), salt...), 1<<r.workFactor, 8, 1, 32)
	if err != nil {
		return nil, err
	}
	return []*Stanza{{
		Type: "scrypt",
		Args: []string{b64.EncodeToString(salt), strconv.Itoa(r.workFactor)},
		Body: sealFileKey(key, fileKey),
	}}, nil
}

// A ScryptIdentity decrypts files encrypted with a passphrase.
type ScryptIdentity struct {
	password      []byte
	maxWorkFactor int
}

// NewScryptIdentity returns an identity for passphrase, which must not
// be empty.
func NewScryptIdentity(passphrase string) (*ScryptIdentity, error) {
	if passphrase == "" {
		return nil, errors.New("age: empty passphrase")
	}
	return &ScryptIdentity{password: []byte(passphrase), maxWorkFactor: DefaultMaxWorkFactor}, nil
}

// SetMaxWorkFactor sets the highest work factor Unwrap accepts, from 1
// to 20; 0 means DefaultMaxWorkFactor. It panics on other values. A file
// over the limit gives an error wrapping ErrTooLarge, so a hostile file
// cannot make Decrypt spend unbounded time and memory.
func (i *ScryptIdentity) SetMaxWorkFactor(logN int) {
	if logN < 0 || logN > 20 {
		panic("age: invalid scrypt work factor")
	}
	if logN == 0 {
		logN = DefaultMaxWorkFactor
	}
	i.maxWorkFactor = logN
}

// Unwrap implements Identity. A malformed scrypt stanza is an error
// wrapping ErrInvalidHeader.
func (i *ScryptIdentity) Unwrap(stanzas []*Stanza) ([]byte, error) {
	for _, s := range stanzas {
		if s.Type != "scrypt" {
			continue
		}
		if len(s.Args) != 2 {
			return nil, headerErr("scrypt stanza needs two arguments")
		}
		salt, err := decodeB64(s.Args[0])
		if err != nil || len(salt) != 16 {
			return nil, headerErr("malformed scrypt salt")
		}
		w := s.Args[1]
		if !isWorkFactor(w) {
			return nil, headerErr("malformed scrypt work factor %q", truncate(w))
		}
		logN := 100 // any longer number is over every limit
		if len(w) <= 2 {
			logN, _ = strconv.Atoi(w)
		}
		if logN > i.maxWorkFactor {
			return nil, headerErr("%w: scrypt work factor %s is over the limit of %d", ErrTooLarge, truncate(w), i.maxWorkFactor)
		}
		if len(s.Body) != fileKeyLen+16 {
			return nil, headerErr("scrypt stanza body is %d bytes", len(s.Body))
		}
		key, err := scrypt.Key(i.password, append([]byte(scryptLabel), salt...), 1<<logN, 8, 1, 32)
		if err != nil {
			return nil, err
		}
		if fk, ok := openFileKey(key, s.Body); ok {
			return fk, nil
		}
		return nil, ErrIncorrectIdentity
	}
	return nil, ErrIncorrectIdentity
}

// isWorkFactor reports whether w is a decimal number without a leading
// zero, as the format requires.
func isWorkFactor(w string) bool {
	if w == "" || w[0] == '0' {
		return false
	}
	for i := 0; i < len(w); i++ {
		if w[i] < '0' || w[i] > '9' {
			return false
		}
	}
	return true
}
