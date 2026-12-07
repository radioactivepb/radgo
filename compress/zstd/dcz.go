package zstd

import (
	"bytes"
	"crypto/sha256"
	"errors"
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
func EncodeDCZ(src, dict []byte, level int) ([]byte, error) {
	c, err := Encode(src, &WriterOptions{Level: level, Dict: RawDict(dict), WindowLog: DCZWindowLog(len(dict))})
	if err != nil {
		return nil, err
	}
	return append(DCZHeader(dict), c...), nil
}

// DecodeDCZ decompresses a dcz response body, checking that dict is the
// dictionary it names.
func DecodeDCZ(src, dict []byte) ([]byte, error) {
	h, ok := ParseDCZHeader(src)
	if !ok {
		return nil, errors.New("zstd: not a dcz stream")
	}
	if h != sha256.Sum256(dict) {
		return nil, errors.New("zstd: dcz stream needs a different dictionary")
	}
	return DecodeDict(src[40:], RawDict(dict))
}
