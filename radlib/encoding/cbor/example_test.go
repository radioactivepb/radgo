package cbor_test

import (
	"fmt"
	"log"

	"git.radon.win/radon/radgo/radlib/encoding/cbor"
)

type Reading struct {
	Sensor string    `cbor:"sensor"`
	Values []float64 `cbor:"values"`
	Unit   string    `cbor:"unit,omitempty"`
}

func Example() {
	b, err := cbor.Marshal(Reading{Sensor: "t1", Values: []float64{21.5, 22}})
	if err != nil {
		log.Fatal(err)
	}
	fmt.Printf("%x\n", b)
	d, _ := cbor.Diagnose(b)
	fmt.Println(d)

	var r Reading
	if err := cbor.Unmarshal(b, &r); err != nil {
		log.Fatal(err)
	}
	fmt.Println(r.Sensor, r.Values)
	// Output:
	// a26673656e736f726274316676616c75657382f94d60f94d80
	// {"sensor": "t1", "values": [21.5, 22.0]}
	// t1 [21.5 22]
}

// Integer map keys, as COSE uses them.
func Example_keyAsInt() {
	type coseKey struct {
		Kty int    `cbor:"1,keyasint"`
		Crv int    `cbor:"-1,keyasint"`
		X   []byte `cbor:"-2,keyasint"`
	}
	b, _ := cbor.Marshal(coseKey{Kty: 1, Crv: 6, X: []byte{0xd7, 0x5a}})
	d, _ := cbor.Diagnose(b)
	fmt.Println(d)
	// Output: {1: 1, -1: 6, -2: h'd75a'}
}
