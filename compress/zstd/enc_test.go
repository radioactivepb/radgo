package zstd

import (
	"bytes"
	"math/rand"
	"os"
	"testing"
)

func testInputs(t testing.TB) map[string][]byte {
	rng := rand.New(rand.NewSource(1))
	rnd := make([]byte, 200000)
	rng.Read(rnd)
	text, err := os.ReadFile("../lzma/testdata/text.raw")
	if err != nil {
		t.Fatal(err)
	}
	var words bytes.Buffer
	vocab := []string{"alpha", "beta", "gamma", "delta", "zstd", "window", "offset", "the", "a", "of"}
	for words.Len() < 500000 {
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

func TestRoundTrip(t *testing.T) {
	for name, in := range testInputs(t) {
		for _, lv := range []int{1, 2, 3, 4, 5, 6, 7, 8, 9, 12, 13, 15, 16, 19} {
			c, err := Encode(in, &WriterOptions{Level: lv})
			if err != nil {
				t.Fatal(err)
			}
			out, err := Decode(c)
			if err != nil {
				t.Fatalf("%s level %d: %v", name, lv, err)
			}
			if !bytes.Equal(out, in) {
				t.Fatalf("%s level %d: mismatch", name, lv)
			}
			if testing.Verbose() && len(in) > 10000 {
				t.Logf("%s level %d: %d -> %d", name, lv, len(in), len(c))
			}
		}
	}
}

// TestDump writes encoder output for checking with the reference decoder
// (set ZSTD_DUMP to a directory).
func TestDump(t *testing.T) {
	dir := os.Getenv("ZSTD_DUMP")
	if dir == "" {
		t.Skip("ZSTD_DUMP not set")
	}
	for name, in := range testInputs(t) {
		os.WriteFile(dir+"/"+name+".raw", in, 0o644)
		for lv := 1; lv <= 22; lv++ {
			c, err := Encode(in, &WriterOptions{Level: lv})
			if err != nil {
				t.Fatal(err)
			}
			os.WriteFile(dir+"/"+name+"."+itoa(lv)+".zst", c, 0o644)
		}
		// streaming, unknown size, small window, flushes
		var buf bytes.Buffer
		w, _ := NewWriter(&buf, &WriterOptions{Level: 6, WindowLog: 10})
		for i := 0; i < len(in); i += 7000 {
			w.Write(in[i:min(i+7000, len(in))])
			w.Flush()
		}
		w.Close()
		os.WriteFile(dir+"/"+name+".stream.zst", buf.Bytes(), 0o644)
	}
}

func itoa(i int) string { return string(rune('a'+i/10)) + string(rune('0'+i%10)) }
