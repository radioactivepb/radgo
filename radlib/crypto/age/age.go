package age

import (
	"bufio"
	"bytes"
	"crypto/hkdf"
	"crypto/hmac"
	"crypto/rand"
	"crypto/sha256"
	"errors"
	"fmt"
	"io"
)

// Errors returned by Decrypt and by the reader it returns. Errors wrap
// one of these, so test them with errors.Is.
var (
	// ErrNoIdentityMatch means the header parsed but none of the
	// identities could unwrap any of its recipient stanzas: wrong key or
	// wrong passphrase.
	ErrNoIdentityMatch = errors.New("age: no identity matched any of the recipients")

	// ErrIncorrectIdentity is returned by an Identity's Unwrap when the
	// stanzas are not for it. Decrypt then tries the next identity.
	ErrIncorrectIdentity = errors.New("age: incorrect identity for recipient block")

	// ErrInvalidHeader means the header is malformed: not an age v1
	// file, a stanza that breaks the format, or a nonce that is missing.
	ErrInvalidHeader = errors.New("age: invalid header")

	// ErrHeaderMAC means a file key was unwrapped but the header's MAC
	// does not match it: the header was changed.
	ErrHeaderMAC = errors.New("age: bad header MAC")

	// ErrCorruptPayload means the encrypted payload failed to
	// authenticate, was truncated or has data after its last chunk.
	// Plaintext returned before the error was authenticated.
	ErrCorruptPayload = errors.New("age: corrupt or truncated payload")

	// ErrInvalidArmor means an armored file breaks the armor format.
	ErrInvalidArmor = errors.New("age: invalid armor")

	// ErrTooLarge means a header, key file or scrypt work factor is over
	// this package's limits.
	ErrTooLarge = errors.New("age: too large")
)

// Limits on untrusted input.
const (
	// MaxHeaderSize is the largest header Decrypt reads, in bytes. A
	// stanza takes about 100 bytes for X25519 and 1.6 KiB for
	// post-quantum recipients, so this allows thousands of recipients.
	MaxHeaderSize = 1 << 20

	// MaxKeyFileSize is the largest key file ParseIdentities and
	// ParseRecipients read, in bytes.
	MaxKeyFileSize = 1 << 20
)

const (
	intro      = "age-encryption.org/v1\n"
	fileKeyLen = 16
	nonceLen   = 16
)

// A Stanza is one recipient block of an age header: a type, its
// arguments, and a binary body. Recipients make stanzas and identities
// read them. Type and every argument are non-empty and use only the
// printable ASCII characters '!' to '~'.
type Stanza struct {
	// Type names the kind of recipient, such as "X25519".
	Type string
	// Args are the arguments after the type, which may be none.
	Args []string
	// Body is the binary body, usually the wrapped file key.
	Body []byte
}

// A Recipient wraps a file key for one reader of an encrypted file.
// Implementations other than this package's can add plugin recipient
// types.
type Recipient interface {
	// Wrap encrypts fileKey and returns the stanzas that carry it. The
	// file key must not be kept or reused.
	Wrap(fileKey []byte) ([]*Stanza, error)
}

// An Identity unwraps a file key from the stanzas of a header.
type Identity interface {
	// Unwrap returns the file key from the first stanza it can open.
	// It returns an error wrapping ErrIncorrectIdentity if no stanza is
	// for it; any other error, such as a malformed stanza of its own
	// type, stops Decrypt.
	Unwrap(stanzas []*Stanza) ([]byte, error)
}

// Encrypt starts an age file for recipients on dst and returns a writer
// for the plaintext. Close must be called to write the last chunk; it
// does not close dst. Wrap dst in NewArmorWriter for the text form.
//
// A ScryptRecipient must be the only recipient. Encrypt does not check
// MaxHeaderSize: a file for so many recipients that its header is larger
// (about 10,000 X25519 keys) cannot be read by this package's Decrypt.
func Encrypt(dst io.Writer, recipients ...Recipient) (io.WriteCloser, error) {
	if len(recipients) == 0 {
		return nil, errors.New("age: no recipients")
	}
	fileKey := make([]byte, fileKeyLen)
	if _, err := rand.Read(fileKey); err != nil {
		return nil, err
	}
	var stanzas []*Stanza
	for _, r := range recipients {
		s, err := r.Wrap(fileKey)
		if err != nil {
			return nil, fmt.Errorf("age: wrapping file key: %w", err)
		}
		stanzas = append(stanzas, s...)
	}
	for _, s := range stanzas {
		if err := checkStanza(s); err != nil {
			return nil, err
		}
		if s.Type == "scrypt" && len(stanzas) > 1 {
			return nil, errors.New("age: an scrypt recipient must be the only recipient")
		}
	}
	var hdr bytes.Buffer
	hdr.WriteString(intro)
	for _, s := range stanzas {
		writeStanza(&hdr, s)
	}
	hdr.WriteString("---")
	mac := headerMAC(fileKey, hdr.Bytes())
	hdr.WriteByte(' ')
	hdr.WriteString(b64.EncodeToString(mac))
	hdr.WriteByte('\n')

	nonce := make([]byte, nonceLen)
	if _, err := rand.Read(nonce); err != nil {
		return nil, err
	}
	hdr.Write(nonce)
	if _, err := dst.Write(hdr.Bytes()); err != nil {
		return nil, err
	}
	return newStreamWriter(payloadKey(fileKey, nonce), dst), nil
}

// Decrypt reads the header of the age file in src, unwraps its file key
// with the first identity that matches, and returns a reader for the
// plaintext. Armored files (NewArmorWriter) are detected and decoded,
// with leading whitespace allowed.
//
// The reader returns only authenticated plaintext, one 64 KiB chunk at
// a time; a damaged or truncated file gives an error wrapping
// ErrCorruptPayload after the chunks before the damage. A caller that
// must not act on partial plaintext should read to io.EOF first.
func Decrypt(src io.Reader, identities ...Identity) (io.Reader, error) {
	br := bufio.NewReader(src)
	if isArmored(br) {
		br = bufio.NewReader(&armorReader{r: br})
	}
	h, err := parseHeader(br)
	if err != nil {
		return nil, err
	}
	for _, s := range h.stanzas {
		if s.Type == "scrypt" && len(h.stanzas) > 1 {
			return nil, fmt.Errorf("%w: an scrypt stanza must be alone", ErrInvalidHeader)
		}
	}
	if len(identities) == 0 {
		return nil, errors.New("age: no identities")
	}
	var fileKey []byte
	for _, id := range identities {
		fileKey, err = id.Unwrap(h.stanzas)
		if errors.Is(err, ErrIncorrectIdentity) {
			continue
		}
		if err != nil {
			return nil, err
		}
		break
	}
	if fileKey == nil {
		return nil, ErrNoIdentityMatch
	}
	if len(fileKey) != fileKeyLen {
		return nil, fmt.Errorf("age: identity returned a %d-byte file key", len(fileKey))
	}
	if !hmac.Equal(headerMAC(fileKey, h.macInput), h.mac) {
		return nil, ErrHeaderMAC
	}
	nonce := make([]byte, nonceLen)
	if _, err := io.ReadFull(br, nonce); err != nil {
		if err == io.EOF || err == io.ErrUnexpectedEOF {
			return nil, fmt.Errorf("%w: missing payload nonce", ErrInvalidHeader)
		}
		return nil, err
	}
	return newStreamReader(payloadKey(fileKey, nonce), br), nil
}

func headerMAC(fileKey, header []byte) []byte {
	key, err := hkdf.Key(sha256.New, fileKey, nil, "header", 32)
	if err != nil {
		panic(err)
	}
	m := hmac.New(sha256.New, key)
	m.Write(header)
	return m.Sum(nil)
}

func payloadKey(fileKey, nonce []byte) []byte {
	key, err := hkdf.Key(sha256.New, fileKey, nonce, "payload", 32)
	if err != nil {
		panic(err)
	}
	return key
}
