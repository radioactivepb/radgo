package table

import (
	"encoding/json"

	"git.radon.win/radon/radgo/radlib/encoding/cbor"
)

// Codec turns records into bytes and back. Unmarshal is always given a
// zero T.
type Codec[T any] interface {
	Marshal(v T) ([]byte, error)
	Unmarshal(data []byte, v *T) error
}

// CBOR is the default codec: encoding/cbor, with times written as RFC 3339
// strings (cbor.EncOptions.TimeRFC3339). A time.Time, also one nested in
// another value, comes back as the same instant to the nanosecond and with
// the same offset from UTC, so that GetBy finds a record by its own time.
// The name of the zone and the monotonic reading are not kept, and a time
// whose offset has seconds comes back in UTC. Put fails for a year outside
// 0 to 9999 and for an offset of 25 hours or more. A type with its own
// MarshalCBOR writes its times as it likes.
//
// Records with times as CBOR numbers, as cbor.Marshal writes them, are read
// too, with their times to within about a quarter of a microsecond.
type CBOR[T any] struct{}

// Marshal encodes v as CBOR.
func (CBOR[T]) Marshal(v T) ([]byte, error) {
	return cbor.EncOptions{TimeRFC3339: true}.Marshal(v)
}

// Unmarshal decodes CBOR into v.
func (CBOR[T]) Unmarshal(data []byte, v *T) error { return cbor.Unmarshal(data, v) }

// JSON is a codec that uses encoding/json. It keeps a time.Time to the
// nanosecond with its offset from UTC in whole minutes: the seconds of an
// offset are cut off, which moves the instant by as much, and Put fails for
// a year outside 0 to 9999 and for an offset of 24 hours or more. A string
// that is not valid UTF-8 comes back changed, and a number in a field of
// type any comes back as a float64.
type JSON[T any] struct{}

// Marshal encodes v as JSON.
func (JSON[T]) Marshal(v T) ([]byte, error) { return json.Marshal(v) }

// Unmarshal decodes JSON into v.
func (JSON[T]) Unmarshal(data []byte, v *T) error { return json.Unmarshal(data, v) }
