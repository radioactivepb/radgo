package msgpack_test

import (
	"bytes"
	"errors"
	"fmt"
	"log"
	"reflect"
	"time"

	"git.radon.win/radon/radlib-go/v2/internal/sketch/encoding/msgpack"
)

type Reading struct {
	Sensor string    `msgpack:"sensor"`
	Values []float64 `msgpack:"values"`
	Unit   string    `msgpack:"unit,omitempty"`
	At     time.Time `msgpack:"at"`
}

// Marshal and Unmarshal with struct tags. The examples have no
// "// Output:" line while the package is a sketch; the expected output is
// written as a comment at the end of each.
func Example() {
	at := time.Date(2026, 12, 9, 15, 4, 5, 0, time.UTC)
	b, err := msgpack.Marshal(Reading{Sensor: "t1", Values: []float64{21.5, 22}, At: at})
	if err != nil {
		log.Fatal(err)
	}
	fmt.Printf("%x\n", b)

	var r Reading
	if err := msgpack.Unmarshal(b, &r); err != nil {
		log.Fatal(err)
	}
	fmt.Println(r.Sensor, r.Values, r.At.Format(time.RFC3339))
	// Expected output:
	// 83a673656e736f72a27431a676616c75657392cb4035800000000000cb4036000000000000a26174d6ff6b196de5
	// t1 [21.5 22] 2026-12-09T15:04:05Z
}

// Untrusted input: tighter limits than the defaults, unknown fields
// rejected.
func ExampleDecOptions() {
	opts := msgpack.DecOptions{
		MaxDepth:              16,
		MaxArrayElements:      1000,
		MaxMapPairs:           100,
		MaxAlloc:              1 << 20,
		DisallowUnknownFields: true,
	}
	// An array 32 header declaring 4,294,967,295 elements, then nothing.
	hostile := []byte{0xdd, 0xff, 0xff, 0xff, 0xff}
	var v []any
	err := opts.Unmarshal(hostile, &v)
	fmt.Println(err)
	fmt.Println(errors.Is(err, msgpack.ErrTooLarge))
	// Expected output:
	// msgpack: array of 4294967295 elements exceeds MaxArrayElements (1000): msgpack: data exceeds a limit
	// true
}

// Smaller output for float-heavy data.
func ExampleEncOptions() {
	b, _ := msgpack.EncOptions{CompactFloats: true}.Marshal([]float64{0.5, 0.1})
	fmt.Printf("%x\n", b) // 0.5 as float 32, 0.1 as float 64
	// Expected output:
	// 92ca3f000000cb3fb999999999999a
}

// Point is an application extension type 1: two int16 coordinates.
type Point struct{ X, Y int16 }

func (p Point) MarshalMsgpackExt() (int8, []byte, error) {
	return 1, []byte{byte(p.X >> 8), byte(p.X), byte(p.Y >> 8), byte(p.Y)}, nil
}

func (p *Point) UnmarshalMsgpackExt(typ int8, data []byte) error {
	if typ != 1 || len(data) != 4 {
		return fmt.Errorf("point: bad extension %d/%d", typ, len(data))
	}
	p.X = int16(data[0])<<8 | int16(data[1])
	p.Y = int16(data[2])<<8 | int16(data[3])
	return nil
}

// Extension types: a Point field decodes through its method; an
// interface{} target needs the type registered.
func Example_ext() {
	b, _ := msgpack.Marshal(map[string]any{"p": Point{3, -4}})
	var m map[string]any
	opts := msgpack.DecOptions{ExtTypes: map[int8]reflect.Type{1: reflect.TypeFor[Point]()}}
	if err := opts.Unmarshal(b, &m); err != nil {
		log.Fatal(err)
	}
	fmt.Printf("%x\n", b)
	fmt.Printf("%#v\n", m["p"])
	// Expected output:
	// 81a170d6010003fffc
	// msgpack_test.Point{X:3, Y:-4}
}

// The low-level API: no reflection, no allocation in the loop.
func ExampleWriter() {
	var buf bytes.Buffer
	w := msgpack.NewWriter(&buf)
	w.WriteMapHeader(2)
	w.WriteString("id")
	w.WriteUint(7)
	w.WriteString("tags")
	w.WriteArrayHeader(2)
	w.WriteString("a")
	w.WriteString("b")
	if err := w.Flush(); err != nil {
		log.Fatal(err)
	}

	r := msgpack.NewReader(&buf)
	n, _ := r.ReadMapHeader()
	var key []byte
	for i := 0; i < n; i++ {
		key, _ = r.ReadStringBytes(key[:0])
		switch string(key) {
		case "id":
			id, _ := r.ReadUint()
			fmt.Println("id", id)
		default:
			r.Skip()
		}
	}
	// Expected output:
	// id 7
}

// Tokens for generic processing, such as a converter to JSON.
func ExampleReader_Next() {
	r := msgpack.NewReader(nil)
	r.ResetBytes([]byte{0x92, 0x01, 0xa1, 'x'})
	for {
		tok, err := r.Next()
		if err != nil {
			break
		}
		fmt.Printf("%v len=%d uint=%d bytes=%q\n", tok.Type, tok.Len, tok.Uint, tok.Bytes)
	}
	// Expected output:
	// array len=2 uint=0 bytes=""
	// uint len=0 uint=1 bytes=""
	// str len=1 uint=0 bytes="x"
}

// Append functions build messages in a reused buffer.
func ExampleAppendInt() {
	b := msgpack.AppendArrayHeader(nil, 2)
	b = msgpack.AppendInt(b, -1)
	b = msgpack.AppendInt(b, 300)
	fmt.Printf("%x\n", b)
	// Expected output:
	// 92ffcd012c
}

// A stream of items, back to back.
func ExampleDecoder() {
	var buf bytes.Buffer
	enc := msgpack.NewEncoder(&buf)
	enc.Encode(1)
	enc.Encode("two")
	dec := msgpack.NewDecoder(&buf)
	for {
		var v any
		if err := dec.Decode(&v); err != nil {
			break // io.EOF at the end
		}
		fmt.Printf("%T %v\n", v, v)
	}
	// Expected output:
	// uint64 1
	// string two
}
