package zstd

import (
	"bytes"
	"crypto/sha256"
	"errors"
	"fmt"
	"math/bits"
)

// dczMagic starts a "dcz" stream (RFC 9842, Compression Dictionary
// Transport): a skippable frame holding the SHA-256 of the dictionary.
var dczMagic = []byte{0x5e, 0x2a, 0x4d, 0x18, 0x20, 0x00, 0x00, 0x00}

// DCZHeader returns the 40-byte header of a dcz stream for dict.
func DCZHeader(dict []byte) []byte {
	h := sha256.Sum256(dict)
	return append(append([]byte(nil), dczMagic...), h[:]...)
}

// ParseDCZHeader returns the SHA-256 of the dictionary a dcz stream was
// compressed with, so the caller can find it.
func ParseDCZHeader(b []byte) (hash [32]byte, ok bool) {
	if len(b) < 40 || !bytes.Equal(b[:8], dczMagic) {
		return hash, false
	}
	copy(hash[:], b[8:40])
	return hash, true
}

// DCZMaxDict is the largest dictionary, in bytes, [EncodeDCZ] and
// [DecodeDCZ] accept: 128 MiB, the largest window a dcz client must
// accept (RFC 9842) and the most [DefaultMaxWindow] allows. No dcz decoder can reach bytes of
// a larger dictionary, so indexing them would only cost memory.
const DCZMaxDict = 128 << 20

// ErrDictTooLarge reports a dictionary larger than [DCZMaxDict] passed to
// [EncodeDCZ] or [DecodeDCZ].
var ErrDictTooLarge = errors.New("zstd: dcz dictionary too large")

// DCZWindowLog is the largest window log a dcz client must accept for a
// dictionary of n bytes: 8 MiB or 1.25 times the dictionary, whichever is
// greater, up to 128 MiB.
func DCZWindowLog(n int) int {
	limit := max(8<<20, n+n/4)
	limit = min(limit, 128<<20)
	return bits.Len(uint(limit)) - 1
}

// EncodeDCZ compresses src as a dcz response body for the raw dictionary
// dict (typically the previous version of the resource).
//
// The window is 1<<DCZWindowLog(len(dict)), the largest power of two a
// dcz client must accept: 8 MiB, or more for a dictionary over 6.4 MiB.
// Matches can reach all of a dictionary up to the window, but for a
// dictionary between 8 MiB and the next power of two below 1.25 times
// its size, only its last window's worth. Within that, every level
// reaches all of a dictionary up to about 3 MiB. Past that, levels 1 to
// 4 still index all of it (more sparsely) while higher levels may reach
// only its last few MiB, depending on their own table sizes (see
// [WriterOptions.Dict]).
//
// A dictionary over [DCZMaxDict] (128 MiB) fails with [ErrDictTooLarge]
// before any work is done.
func EncodeDCZ(src, dict []byte, level int) ([]byte, error) {
	if len(dict) > DCZMaxDict {
		return nil, ErrDictTooLarge
	}
	c, err := Encode(src, &WriterOptions{Level: level, Dict: RawDict(dict), WindowLog: DCZWindowLog(len(dict))})
	if err != nil {
		return nil, err
	}
	return append(DCZHeader(dict), c...), nil
}

// DecodeDCZ decompresses a dcz response body, checking that dict is the
// dictionary it names. Input without a dcz header fails with an error
// wrapping [ErrFormat], and a dict whose SHA-256 does not match the
// header with one wrapping [ErrDictMissing].
//
// A dictionary over [DCZMaxDict] (128 MiB) fails with [ErrDictTooLarge]
// before it is hashed: no dcz encoder may use a window that reaches past
// it, so a larger dictionary can only be a mistake or an attempt to make
// the decoder hash and index a huge buffer.
func DecodeDCZ(src, dict []byte) ([]byte, error) {
	h, ok := ParseDCZHeader(src)
	if !ok {
		return nil, fmt.Errorf("%w: not a dcz stream", ErrFormat)
	}
	if len(dict) > DCZMaxDict {
		return nil, ErrDictTooLarge
	}
	if h != sha256.Sum256(dict) {
		return nil, fmt.Errorf("%w: dcz stream needs a different dictionary", ErrDictMissing)
	}
	return DecodeDict(src[40:], RawDict(dict))
}
