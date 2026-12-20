package toml

import (
	"errors"
	"fmt"
	"io"
	"math"
)

// DefaultMaxBytes is the input limit, in bytes, of a Decoder whose
// SetMaxBytes was not called or was given zero (32 MiB). TOML is a
// configuration format; real documents are far smaller.
const DefaultMaxBytes = 32 << 20

// ErrTooLarge is returned, wrapped, by Decoder.Decode when the input is
// longer than the decoder's byte limit (see Decoder.SetMaxBytes).
var ErrTooLarge = errors.New("toml: input too large")

// SetMaxBytes sets the most bytes Decode reads from its reader. Longer
// input fails with an error wrapping ErrTooLarge, after reading at most
// n+1 bytes. Zero means DefaultMaxBytes; a negative value or
// math.MaxInt64 means no limit. Parse and Unmarshal take a slice the
// caller already holds and are not limited.
func (d *Decoder) SetMaxBytes(n int64) *Decoder { d.maxBytes = n; return d }

// readLimited reads r to the end, failing with ErrTooLarge past max bytes
// (zero: DefaultMaxBytes; negative or math.MaxInt64: no limit).
func readLimited(r io.Reader, max int64) ([]byte, error) {
	if max == 0 {
		max = DefaultMaxBytes
	}
	if max < 0 || max == math.MaxInt64 {
		return io.ReadAll(r)
	}
	b, err := io.ReadAll(io.LimitReader(r, max+1))
	if err != nil {
		return nil, err
	}
	if int64(len(b)) > max {
		return nil, fmt.Errorf("toml: input longer than %d bytes: %w", max, ErrTooLarge)
	}
	return b, nil
}
