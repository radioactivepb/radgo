package ac3

import (
	"bytes"
	"errors"
	"os"
	"testing"
)

// A packet with very many frames must not fill the memory.
func TestPacketOfManyFrames(t *testing.T) {
	data, err := os.ReadFile("testdata/stereo.ac3")
	if err != nil {
		t.Fatal(err)
	}
	h, err := parseHeader(data)
	if err != nil {
		t.Fatal(err)
	}
	d := newDecoder(false)
	if _, err := d.probe(data[:h.size]); err != nil {
		t.Fatal(err)
	}
	frames := maxPacket/(maxBlocks*blockSize) + 1
	if n, err := d.Decode(bytes.Repeat(data[:h.size], frames)); err != nil || n < maxPacket {
		t.Fatalf("%d samples, %v", n, err)
	}
	if _, err := d.Decode(bytes.Repeat(data[:h.size], frames+1)); !errors.Is(err, errPacket) {
		t.Fatalf("one frame more: %v", err)
	}
}
