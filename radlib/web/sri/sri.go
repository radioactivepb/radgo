// Package sri implements Subresource Integrity (W3C SRI): parsing
// integrity metadata such as "sha384-oqVu...", checking fetched bytes
// against it, and computing it for a file.
//
// Checking follows the specification's "do bytes match metadataList":
// unknown algorithms are ignored, metadata that names no known
// algorithm accepts anything, and only the strongest algorithm present
// counts (a sha512 entry makes the sha256 entries beside it
// irrelevant). Like Chrome, the digest may be written in base64 or
// base64url, with or without padding, and options after "?" are
// ignored.
//
//	if err := sri.Verify(body, `sha384-oqVuAfXRKap7fdgcCY5uykM6+R9GqQ8K/uxy9rx7HNQlGYl1kPzQho1wx4JwY8wC`); err != nil {
//		// refuse the resource
//	}
//
// For streamed bodies, write them to a [Verifier].
//
// # Status
//
// Stable: inside the v2 compatibility promise (API.md, "Stability and
// experimental packages").
package sri

import (
	"crypto/sha256"
	"crypto/sha512"
	"crypto/subtle"
	"encoding/base64"
	"errors"
	"hash"
	"strings"
)

// The hash algorithms, weakest first.
const (
	SHA256 = "sha256"
	SHA384 = "sha384"
	SHA512 = "sha512"
)

// strength orders the algorithms; unknown ones are 0.
func strength(alg string) int {
	switch alg {
	case SHA256:
		return 1
	case SHA384:
		return 2
	case SHA512:
		return 3
	}
	return 0
}

func newHash(alg string) hash.Hash {
	switch alg {
	case SHA256:
		return sha256.New()
	case SHA384:
		return sha512.New384()
	case SHA512:
		return sha512.New()
	}
	return nil
}

// ErrMismatch reports bytes that do not match their integrity metadata.
var ErrMismatch = errors.New("sri: integrity mismatch")

// Metadata is one hash expression of an integrity attribute.
type Metadata struct {
	// Algorithm is SHA256, SHA384 or SHA512.
	Algorithm string
	// Value is the digest as written.
	Value string
	// Digest is Value decoded, or nil if it is not valid base64 or
	// base64url (such an entry never matches).
	Digest []byte
	// Options are the "?"-separated options after the value. None are
	// defined yet.
	Options []string
}

// String formats the metadata as it appears in an integrity attribute.
func (m Metadata) String() string {
	s := m.Algorithm + "-" + m.Value
	for _, o := range m.Options {
		s += "?" + o
	}
	return s
}

// Parse parses integrity metadata: whitespace-separated hash
// expressions. Expressions whose algorithm is not supported are left
// out. The algorithm name is matched case-insensitively.
func Parse(integrity string) []Metadata {
	var out []Metadata
	for _, item := range strings.FieldsFunc(integrity, isSpace) {
		parts := strings.Split(item, "?")
		alg, val, _ := strings.Cut(parts[0], "-")
		alg = strings.ToLower(alg)
		if strength(alg) == 0 {
			continue
		}
		out = append(out, Metadata{Algorithm: alg, Value: val, Digest: decode(val), Options: parts[1:]})
	}
	return out
}

func isSpace(r rune) bool {
	return r == ' ' || r == '\t' || r == '\n' || r == '\f' || r == '\r'
}

// decode reads a base64 or base64url digest, padded or not.
func decode(v string) []byte {
	v = strings.TrimRight(v, "=")
	if strings.ContainsAny(v, "-_") {
		if strings.ContainsAny(v, "+/") {
			return nil
		}
		b, err := base64.RawURLEncoding.DecodeString(v)
		if err != nil {
			return nil
		}
		return b
	}
	b, err := base64.RawStdEncoding.DecodeString(v)
	if err != nil {
		return nil
	}
	return b
}

// Strongest returns the entries that use the strongest algorithm in ms.
func Strongest(ms []Metadata) []Metadata {
	best := 0
	for _, m := range ms {
		best = max(best, strength(m.Algorithm))
	}
	var out []Metadata
	for _, m := range ms {
		if best > 0 && strength(m.Algorithm) == best {
			out = append(out, m)
		}
	}
	return out
}

// Match reports whether data matches integrity metadata.
func Match(data []byte, integrity string) bool {
	return Verify(data, integrity) == nil
}

// Verify checks data against integrity metadata and returns
// ErrMismatch if it does not match.
func Verify(data []byte, integrity string) error {
	v := NewVerifier(integrity)
	v.Write(data)
	return v.Verify()
}

// A Verifier checks a body written to it in pieces against integrity
// metadata. It is an io.Writer.
type Verifier struct {
	want   []Metadata
	hashes map[string]hash.Hash
}

// NewVerifier returns a Verifier for integrity metadata.
func NewVerifier(integrity string) *Verifier {
	v := &Verifier{want: Strongest(Parse(integrity)), hashes: map[string]hash.Hash{}}
	for _, m := range v.want {
		if v.hashes[m.Algorithm] == nil {
			v.hashes[m.Algorithm] = newHash(m.Algorithm)
		}
	}
	return v
}

// Write adds bytes of the body. It never fails.
func (v *Verifier) Write(p []byte) (int, error) {
	for _, h := range v.hashes {
		h.Write(p)
	}
	return len(p), nil
}

// Verify reports whether the bytes written so far match: nil, or
// ErrMismatch.
func (v *Verifier) Verify() error {
	if len(v.want) == 0 {
		return nil
	}
	sums := map[string][]byte{}
	for alg, h := range v.hashes {
		sums[alg] = h.Sum(nil)
	}
	for _, m := range v.want {
		if m.Digest != nil && subtle.ConstantTimeCompare(m.Digest, sums[m.Algorithm]) == 1 {
			return nil
		}
	}
	return ErrMismatch
}

// Sum returns the integrity metadata for data with an algorithm, such
// as "sha384-oqVu...". It returns "" for an unknown algorithm.
func Sum(alg string, data []byte) string {
	h := newHash(strings.ToLower(alg))
	if h == nil {
		return ""
	}
	h.Write(data)
	return strings.ToLower(alg) + "-" + base64.StdEncoding.EncodeToString(h.Sum(nil))
}
