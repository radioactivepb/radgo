// Package msgpack reads and writes MessagePack, the compact binary
// serialization format specified at
// https://github.com/msgpack/msgpack/blob/master/spec.md (all formats,
// extension types and the timestamp extension).
//
// EXPERIMENTAL, WORK IN PROGRESS: this package is an API sketch. Its
// functions are unimplemented: they panic or return an "unimplemented"
// error (see Status below). Do not use it yet.
//
// MessagePack holds the same kinds of data as JSON (nil, booleans,
// numbers, strings, arrays, maps) plus raw byte strings ("bin"),
// timestamps and application-defined extension types, in fewer bytes and
// without text parsing. The package maps it to Go values the way
// encoding/json does: Marshal turns a Go value into bytes, Unmarshal fills
// a Go value from bytes, and struct tags choose the field names.
//
// # When to use it
//
// Use this package when the other side speaks MessagePack: Neovim's RPC,
// MessagePack-RPC, Fluentd and Fluent Bit, Redis scripts, Salt, and many
// game, IoT and RPC protocols. It is also a reasonable compact format for
// your own caches and messages when both ends are yours.
//
// When not to use it:
//
//   - Choose encoding/json (standard library) when people read the data,
//     or when the other side is a browser or a JSON API.
//   - Choose encoding/cbor (this repository) when a standard asks for
//     CBOR (COSE, WebAuthn, CWT), or when you need integers beyond 64
//     bits or a standardized deterministic encoding (RFC 8949). The two
//     packages have the same shape, so switching is mostly renaming.
//   - Choose encoding/gob (standard library) for Go-to-Go only traffic
//     where the schema travels with the stream.
//   - Choose a schema-based format (Protocol Buffers) when you need
//     enforced schemas and versioning rules; MessagePack has none.
//
// # Quick start
//
//	type Reading struct {
//		Sensor string    `msgpack:"sensor"`
//		Values []float64 `msgpack:"values"`
//		Unit   string    `msgpack:"unit,omitempty"`
//	}
//
//	b, err := msgpack.Marshal(Reading{Sensor: "t1", Values: []float64{21.5}})
//	if err != nil { ... }
//	// send or store b
//
//	var r Reading
//	if err := msgpack.Unmarshal(b, &r); err != nil { ... }
//
// For a stream of messages (a socket, a file of records) wrap it in
// NewEncoder and NewDecoder. For data from strangers, Unmarshal is
// already bounded (see Limits); tighten the limits with a [DecOptions]
// value and call its Unmarshal method. To change how values are written,
// use an [EncOptions] value and its Marshal method.
//
// # Struct tags
//
// Struct fields use `msgpack` tags. A field with no `msgpack` tag uses
// its `json` tag instead (so structs already tagged for JSON work
// unchanged), and a field with neither uses its Go name. `msgpack:"-"`
// skips a field. Unexported fields are skipped; embedded structs have
// their fields promoted, with encoding/json's rules for name conflicts.
//
//	type Sample struct {
//		X     float64 `msgpack:"x"`
//		Y     float64 `msgpack:"y"`
//		Label string  `msgpack:"label,omitempty"`
//		ID    int     `msgpack:"1,keyasint"` // integer map key 1
//	}
//
// The tag options, after the name and comma-separated, are:
//
//   - omitempty: skip the field when it is false, 0, a nil pointer or
//     interface, or an empty string, slice or map (as encoding/json);
//   - omitzero: skip the field when it is its type's zero value, or when
//     it has an IsZero() bool method that reports true (as encoding/json
//     in Go 1.24);
//   - keyasint: the name is a decimal integer, written as an integer map
//     key instead of a string (compact protocols key fields by number);
//   - toarray, on a blank field (_ struct{} `msgpack:",toarray"`): the
//     whole struct is written as an array of its fields in declaration
//     order, without names, and read back by position.
//
// # Encoding and decoding rules
//
// Encoding is deterministic by default (the same value always gives the
// same bytes): integers, lengths and ext sizes use their smallest format
// (5 takes one byte, 300 takes three), map keys are sorted
// by their encoded bytes, struct fields are written in declaration order
// and time.Time uses the smallest timestamp format (-1, 32, 64 or 96-bit).
// Decoding accepts any well-formed MessagePack, including non-smallest
// formats, rejects the never-used byte 0xc1, invalid UTF-8 in str items,
// malformed timestamps and duplicate map keys, and bounds nesting depth,
// container lengths and total allocation.
//
// Go values map to MessagePack like this:
//
//	nil pointer, nil interface   nil
//	bool                         false, true
//	int*, uint*                  smallest int format (positive values use the uint formats)
//	float32, float64             float 32, float 64 (EncOptions.CompactFloats: float 32 when exact)
//	string                       str
//	[]byte, [N]byte              bin
//	slices, arrays               array
//	maps, structs                map (array with toarray)
//	time.Time                    timestamp extension (type -1)
//	*big.Int, big.Int            int when it fits in 64 bits, otherwise an error
//	Ext                          ext of any type
//	ExtMarshaler                 ext of an application type (0 to 127)
//	Marshaler, RawMessage        copied as is (Marshaler output is checked)
//	ByteString                   bin
//
// Decoding into a typed Go value converts when it is exact and fails
// with an [*UnmarshalTypeError] otherwise (an integer out of range, a
// float into an integer, a bin into a string). Decoding into an
// interface{} gives nil, bool, uint64 (non-negative integers), int64
// (negative integers), float64, string, []byte, []any,
// map[any]any (map[string]any with DecOptions.StringMaps), time.Time (the
// timestamp extension), a registered type (DecOptions.ExtTypes) or Ext.
// Bin map keys become ByteString, since Go maps cannot have []byte keys;
// array, map and ext keys cannot go into a Go map and are an
// [*UnmarshalTypeError] there.
//
// # Extension types
//
// MessagePack lets applications define their own types 0 to 127, each an
// opaque byte payload. A Go type becomes one by implementing
// [ExtMarshaler] (to encode) and [ExtUnmarshaler] on its pointer (to
// decode). Struct fields and other typed targets of that type decode
// through the method automatically; to get it inside an interface{}
// (for example a map[string]any), list it in [DecOptions.ExtTypes].
// Extensions you have not registered decode as [Ext] and re-encode
// unchanged. time.Time is built in as the timestamp extension (type -1)
// and always decodes in UTC.
//
// # Old-spec data
//
// Data written before the 2013 revision of the spec has no bin type: its
// "raw" type, now called str, held any bytes. Set OldSpec in
// [EncOptions] to write such data, and in [DecOptions] to read it without
// UTF-8 checks.
//
// # Low-level API
//
// For hot paths that must not allocate, [Writer] and the Append functions
// write items one header or scalar at a time, and [Reader] reads them back
// as typed values or as [Token]s whose byte payloads alias the Reader's
// buffer. They check limits but not structure: the caller keeps track of
// how many elements follow a header. Use them when profiling shows
// reflection or allocation matters; Marshal and Unmarshal are simpler.
//
// # Limits
//
// Unmarshal, Decoder and Reader are bounded by [DecOptions.MaxDepth],
// [DecOptions.MaxArrayElements], [DecOptions.MaxMapPairs] and
// [DecOptions.MaxAlloc]; zero means [DefaultMaxDepth],
// [DefaultMaxArrayElements], [DefaultMaxMapPairs] and [DefaultMaxAlloc],
// and there is no unlimited setting. A header that declares more elements
// than the input holds fails before anything is allocated. Exceeding a
// limit returns an error matching [ErrTooLarge].
//
// # Concurrency
//
// Marshal, Unmarshal, Valid, the Append functions and the methods on
// [EncOptions] and [DecOptions] keep no state and are safe for concurrent use, provided
// [DecOptions.ExtTypes] is not modified while in use. An [Encoder],
// [Decoder], [Reader] or [Writer] is used from one goroutine.
//
// # Ownership
//
// Unmarshal and Decode copy what they keep: decoded strings, slices,
// maps and [RawMessage] values never alias the input. Marshal returns a
// new slice. The [Reader]'s [Token].Bytes and its Read...Bytes results
// with a nil destination alias the Reader's buffer or input and are valid only until the next call; Unmarshaler
// and ExtUnmarshaler methods receive bytes valid only during the call.
//
// # Status
//
// Experimental: API sketch only. No unimplemented function silently
// does nothing:
//
//   - Implemented: AppendNil, AppendBool, NewReader, NewWriter,
//     NewEncoder, NewDecoder, the SetOptions methods, Writer.Buffered,
//     Reader.InputOffset, Decoder.Buffered, Type.String, the RawMessage
//     methods and the error types' methods.
//   - Panic with "msgpack: unimplemented" (no error result): Valid,
//     Reader.IsNil, Reader.Reset, Reader.ResetBytes, Writer.Reset, and
//     every other Append function (AppendInt, AppendUint, AppendFloat32,
//     AppendFloat64, AppendString, AppendStringBytes, AppendBytes,
//     AppendArrayHeader, AppendMapHeader, AppendStringHeader,
//     AppendBinHeader, AppendExtHeader, AppendExt, AppendTime).
//   - Return an error matching errors.ErrUnsupported: every other
//     function and method (Marshal, Unmarshal, UnmarshalFirst, the
//     EncOptions and DecOptions methods, Encoder.Encode, Decoder.Decode,
//     Writer.Flush and every Writer.Write method, and every Reader method
//     that reads, peeks or skips).
//
// Nothing has been checked against msgpack-test-suite or msgpack-python
// yet (see DESIGN.md for the conformance plan).
package msgpack
