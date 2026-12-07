package xxhash

import (
	"bufio"
	"encoding/hex"
	"os"
	"strconv"
	"strings"
	"testing"
)

func lcgBytes(n int) []byte {
	out := make([]byte, n)
	x := uint64(1)
	for i := range out {
		x = x*6364136223846793005 + 1442695040888963407
		out[i] = byte(x >> 56)
	}
	return out
}

func TestXXH3Vectors(t *testing.T) {
	f, err := os.Open("testdata/xxh3.txt")
	if err != nil {
		t.Fatal(err)
	}
	defer f.Close()
	big := lcgBytes(1<<20 + 5)
	sc := bufio.NewScanner(f)
	n := 0
	for sc.Scan() {
		line := sc.Text()
		if strings.HasPrefix(line, "#") {
			continue
		}
		fs := strings.Fields(line)
		size, _ := strconv.Atoi(fs[0])
		seed, _ := strconv.ParseUint(fs[1], 10, 64)
		w64, _ := strconv.ParseUint(fs[2], 16, 64)
		w128, _ := hex.DecodeString(fs[3])
		in := big[:size]
		if got := Sum3(in, seed); got != w64 {
			t.Fatalf("Sum3(%d bytes, %d) = %016x, want %016x", size, seed, got, w64)
		}
		if got := Sum128(in, seed).Bytes(); string(got) != string(w128) {
			t.Fatalf("Sum128(%d bytes, %d) = %x, want %x", size, seed, got, w128)
		}
		// Streaming in uneven pieces, including ones larger than the buffer.
		for _, maxStep := range []int{1, 13, 300, 5000} {
			d3, d128 := New3(seed), New128(seed)
			for i, step := 0, 1; i < len(in); step = step%maxStep + 1 + step/3 {
				j := min(i+step, len(in))
				d3.Write(in[i:j])
				d128.Write(in[i:j])
				i = j
			}
			if got := d3.Sum64(); got != w64 {
				t.Fatalf("Digest3(%d bytes, %d, step %d) = %016x, want %016x", size, seed, maxStep, got, w64)
			}
			if got := d128.Sum(nil); string(got) != string(w128) {
				t.Fatalf("Digest128(%d bytes, %d, step %d) = %x, want %x", size, seed, maxStep, got, w128)
			}
			if size > 100000 {
				break
			}
		}
		n++
	}
	if n < 800 {
		t.Fatalf("only %d vectors", n)
	}
}

func TestXXH3Reset(t *testing.T) {
	in := lcgBytes(5000)
	d := New3(7)
	d.Write(in)
	d.Reset()
	d.Write(in)
	if d.Sum64() != Sum3(in, 7) {
		t.Fatal("reset digest differs")
	}
	d.Write(in[:3]) // Sum does not change the state
	if d.Sum64() != Sum3(append(append([]byte{}, in...), in[:3]...), 7) {
		t.Fatal("continued digest differs")
	}
}

func BenchmarkSum3(b *testing.B) {
	in := lcgBytes(1 << 16)
	b.SetBytes(int64(len(in)))
	for i := 0; i < b.N; i++ {
		Sum3(in, 0)
	}
}

func BenchmarkSum128(b *testing.B) {
	in := lcgBytes(1 << 16)
	b.SetBytes(int64(len(in)))
	for i := 0; i < b.N; i++ {
		Sum128(in, 0)
	}
}

func BenchmarkSum64(b *testing.B) {
	in := lcgBytes(1 << 16)
	b.SetBytes(int64(len(in)))
	for i := 0; i < b.N; i++ {
		Sum64(in, 0)
	}
}
