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

// CBOR is the default codec: encoding/cbor with its default options.
// time.Time values are kept to within about a quarter of a microsecond
// (see cbor.EncOptions); index keys are taken from the decoded record, so
// this never leaves an index out of step.
type CBOR[T any] struct{}

// Marshal encodes v as CBOR.
func (CBOR[T]) Marshal(v T) ([]byte, error) { return cbor.Marshal(v) }

// Unmarshal decodes CBOR into v.
func (CBOR[T]) Unmarshal(data []byte, v *T) error { return cbor.Unmarshal(data, v) }

// JSON is a codec that uses encoding/json.
type JSON[T any] struct{}

// Marshal encodes v as JSON.
func (JSON[T]) Marshal(v T) ([]byte, error) { return json.Marshal(v) }

// Unmarshal decodes JSON into v.
func (JSON[T]) Unmarshal(data []byte, v *T) error { return json.Unmarshal(data, v) }
