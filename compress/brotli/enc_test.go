package brotli

import (
	"bytes"
	"math/rand"
	"os"
	"testing"
)

func encInputs() map[string][]byte {
	rng := rand.New(rand.NewSource(1))
	rnd := make([]byte, 100000)
	rng.Read(rnd)
	text, _ := os.ReadFile("../../README.md")
	var words bytes.Buffer
	vocab := []string{"alpha", "beta", "gamma", "delta", "brotli", "window", "offset", "the", "a", "of"}
	for words.Len() < 400000 {
		words.WriteString(vocab[rng.Intn(len(vocab))])
		words.WriteByte(" \n,."[rng.Intn(4)])
	}
	small := make([]byte, 3000)
	for i := range small {
		small[i] = byte(rng.Intn(4))
	}
	return map[string][]byte{
		"empty":  nil,
		"one":    {'x'},
		"short":  []byte("hello hello hello hello"),
		"zeros":  make([]byte, 300000),
		"random": rnd,
		"text":   text,
		"words":  words.Bytes(),
		"small4": small,
	}
}

func TestEncodeRoundTrip(t *testing.T) {
	for name, in := range encInputs() {
		for q := 1; q <= 11; q++ {
			c, err := Encode(in, &WriterOptions{Quality: q})
			if err != nil {
				t.Fatal(err)
			}
			out, err := Decode(c)
			if err != nil {
				t.Fatalf("%s q%d: %v", name, q, err)
			}
			if !bytes.Equal(out, in) {
				t.Fatalf("%s q%d: mismatch", name, q)
			}
			if testing.Verbose() && len(in) > 10000 {
				t.Logf("%s q%d: %d -> %d", name, q, len(in), len(c))
			}
		}
	}
}

// TestEncodeDump writes encoder output for the reference decoder (set
// BROTLI_DUMP to a directory).
func TestEncodeDump(t *testing.T) {
	dir := os.Getenv("BROTLI_DUMP")
	if dir == "" {
		t.Skip("BROTLI_DUMP not set")
	}
	for name, in := range encInputs() {
		os.WriteFile(dir+"/"+name+".raw", in, 0o644)
		for q := 1; q <= 11; q++ {
			c, _ := Encode(in, &WriterOptions{Quality: q})
			os.WriteFile(dir+"/"+name+".q"+string(rune('a'+q))+".br", c, 0o644)
		}
		var buf bytes.Buffer
		w, _ := NewWriter(&buf, &WriterOptions{Quality: 5, LGWin: 10})
		for i := 0; i < len(in); i += 7000 {
			w.Write(in[i:min(i+7000, len(in))])
			w.Flush()
		}
		w.Close()
		os.WriteFile(dir+"/"+name+".stream.br", buf.Bytes(), 0o644)
	}
}
