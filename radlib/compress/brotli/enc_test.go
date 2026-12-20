package brotli

import (
	"bytes"
	"math/rand"
	"os"
	"testing"

	"git.radon.win/radon/radgo/radlib/internal/testutil"
)

func encInputs(t testing.TB) map[string][]byte {
	rng := rand.New(rand.NewSource(1))
	rnd := make([]byte, 100000)
	rng.Read(rnd)
	text, err := os.ReadFile("../lzma/testdata/text.raw")
	if err != nil {
		t.Fatal(err)
	}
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
	// "tail" ends with a dictionary prefix (" the ") followed by fewer
	// than 4 bytes, which findDict skips; README.md, the text input
	// before #143 pinned it to a testdata file, reached that by chance.
	return map[string][]byte{
		"empty":  nil,
		"one":    {'x'},
		"short":  []byte("hello hello hello hello"),
		"zeros":  make([]byte, 300000),
		"random": rnd,
		"text":   text,
		"words":  words.Bytes(),
		"small4": small,
		"tail":   []byte("hello hello the ab"),
	}
}

func TestEncodeRoundTrip(t *testing.T) {
	for name, in := range encInputs(t) {
		for q := 1; q <= 11; q++ {
			if testutil.RaceEnabled && q >= 10 && len(in) > 64<<10 {
				// Quality 10 and 11 on the 100-400 KB inputs took 30 of
				// this test's 45 s under -race (#143); 64 KiB of each
				// still spans several metablocks.
				in = in[:64<<10]
			}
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
	for name, in := range encInputs(t) {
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

// mixedInput alternates text, binary records and noise so quality 10 and
// 11 use several block types, context maps and distance parameters.
func mixedInput(t testing.TB, seed int64, n int) []byte {
	rng := rand.New(rand.NewSource(seed))
	text, err := os.ReadFile("../lzma/testdata/text.raw")
	if err != nil {
		t.Fatal(err)
	}
	var b []byte
	for len(b) < n {
		switch rng.Intn(4) {
		case 0:
			o := rng.Intn(len(text) - 4000)
			b = append(b, text[o:o+500+rng.Intn(3000)]...)
		case 1:
			// fixed-size records: long distances that are multiples of 16
			for k := 0; k < 200; k++ {
				var r [16]byte
				r[0] = byte(k)
				r[4] = byte(rng.Intn(3))
				r[8] = 0xff
				b = append(b, r[:]...)
			}
		case 2:
			for k := 0; k < 1000; k++ {
				b = append(b, byte(rng.Intn(256)))
			}
		default:
			for k := 0; k < 2000; k++ {
				b = append(b, "ACGT"[rng.Intn(4)])
			}
		}
	}
	return b[:n]
}

func TestEncodeSplitRoundTrip(t *testing.T) {
	for seed := int64(1); seed <= 2; seed++ {
		n := 200000 + int(seed)*50000
		if testutil.RaceEnabled {
			n /= 2 // #143: 49 s under -race at full size
		}
		in := mixedInput(t, seed, n)
		for _, q := range []int{10, 11} {
			for _, lg := range []int{0, 16} {
				c, err := Encode(in, &WriterOptions{Quality: q, LGWin: lg})
				if err != nil {
					t.Fatal(err)
				}
				out, err := Decode(c)
				if err != nil || !bytes.Equal(out, in) {
					t.Fatalf("seed %d q%d lgwin %d: %v", seed, q, lg, err)
				}
				if dir := os.Getenv("BROTLI_DUMP"); dir != "" && lg == 0 {
					name := dir + "/mixed" + string(rune('0'+seed))
					os.WriteFile(name+".raw", in, 0o644)
					os.WriteFile(name+".q"+string(rune('a'+q))+".br", c, 0o644)
				}
			}
		}
	}
}
