package xxhash

import (
	"bufio"
	"encoding/hex"
	"os"
	"strconv"
	"strings"
	"testing"
)

// testdata/vectors.txt: hex input, seed, XXH32, XXH64, from the Python
// xxhash bindings of the reference C library.
func TestVectors(t *testing.T) {
	f, err := os.Open("testdata/vectors.txt")
	if err != nil {
		t.Fatal(err)
	}
	defer f.Close()
	sc := bufio.NewScanner(f)
	sc.Buffer(nil, 1<<20)
	n := 0
	for sc.Scan() {
		fs := strings.Fields(sc.Text())
		in := []byte{}
		if len(fs) == 4 {
			in, _ = hex.DecodeString(fs[0])
			fs = fs[1:]
		}
		seed, _ := strconv.ParseUint(fs[0], 10, 64)
		w32, _ := strconv.ParseUint(fs[1], 16, 32)
		w64, _ := strconv.ParseUint(fs[2], 16, 64)
		if got := Sum32(in, uint32(seed)); got != uint32(w32) {
			t.Fatalf("Sum32(%d bytes, %d) = %08x, want %08x", len(in), seed, got, w32)
		}
		if got := Sum64(in, seed); got != w64 {
			t.Fatalf("Sum64(%d bytes, %d) = %016x, want %016x", len(in), seed, got, w64)
		}
		// Streaming in uneven pieces.
		d32, d64 := New32(uint32(seed)), New64(seed)
		for i, step := 0, 1; i < len(in); step = step%13 + 1 {
			j := min(i+step, len(in))
			d32.Write(in[i:j])
			d64.Write(in[i:j])
			i = j
		}
		if d32.Sum32() != uint32(w32) || d64.Sum64() != w64 {
			t.Fatalf("streaming %d bytes seed %d: %08x %016x", len(in), seed, d32.Sum32(), d64.Sum64())
		}
		n++
	}
	if n < 200 {
		t.Fatalf("only %d vectors", n)
	}
}
