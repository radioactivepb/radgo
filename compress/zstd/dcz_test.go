package zstd

import (
	"bytes"
	"errors"
	"fmt"
	"math/rand"
	"os"
	"testing"

	"git.radon.win/radon/radlib-go/v2/internal/testutil"
)

// dczText returns n bytes of deterministic pseudo-text: words from a
// seeded vocabulary of 4096, so it compresses on its own only about 2:1
// but a copy of it compresses to almost nothing against the original.
func dczText(seed int64, n int) []byte {
	rng := rand.New(rand.NewSource(seed))
	vocab := make([]string, 4096)
	for i := range vocab {
		w := make([]byte, 2+rng.Intn(9))
		for j := range w {
			w[j] = byte('a' + rng.Intn(26))
		}
		vocab[i] = string(w)
	}
	b := make([]byte, 0, n+16)
	for len(b) < n {
		b = append(b, vocab[rng.Intn(len(vocab))]...)
		b = append(b, " \n,."[rng.Intn(4)])
	}
	return b[:n]
}

// dczEdit returns old with a paragraph inserted in the middle: the next
// version of a resource whose previous version is the dictionary.
func dczEdit(old []byte) []byte {
	cur := append(append([]byte(nil), old[:len(old)/2]...), "a new paragraph in the middle\n"...)
	return append(cur, old[len(old)/2:]...)
}

func TestDCZ(t *testing.T) {
	old := dczText(1, 100<<10)
	cur := dczEdit(old)
	c, err := EncodeDCZ(cur, old, 3)
	if err != nil {
		t.Fatal(err)
	}
	plain, _ := Encode(cur, nil)
	if len(c) > 200 || len(c) >= len(plain) {
		t.Fatalf("dcz %d bytes, plain %d", len(c), len(plain))
	}
	got, err := DecodeDCZ(c, old)
	if err != nil || !bytes.Equal(got, cur) {
		t.Fatal(err)
	}
	if _, err := DecodeDCZ(c, cur); err == nil {
		t.Fatal("wrong dictionary accepted")
	}
	// the header is a skippable frame, so a plain decoder with the raw
	// dictionary reads it too
	if got, err := DecodeDict(c, RawDict(old)); err != nil || !bytes.Equal(got, cur) {
		t.Fatal("skippable header", err)
	}
	if DCZWindowLog(100<<20) != 26 || DCZWindowLog(0) != 23 || DCZWindowLog(1<<30) != 27 {
		t.Fatal("window log")
	}
}

// TestDCZLargeDict checks that the encoder reaches all of a dictionary
// larger than a level's own match tables (once 128 KiB at level 3, and
// 16 KiB at level 1): an edited copy of the dictionary must compress to a
// few hundred bytes, which needs matches into its first part.
// ZSTD_DUMP=dir writes each case (n.dict, n.dcz with the 40-byte header,
// n.zst without it, n.raw) for a check with "zstd -D n.dict -d n.zst".
func TestDCZLargeDict(t *testing.T) {
	dump := os.Getenv("ZSTD_DUMP")
	levels := []int{1, 3, 5, 9, 13, 19}
	for _, n := range []int{64 << 10, 200 << 10, 1 << 20} {
		old := dczText(int64(n), n)
		cur := dczEdit(old)
		for _, lv := range levels {
			// -short skips the 1 MiB levels above 3. -race skips 5, 9
			// and 13 there (#143: the 1 MiB levels above 3 took most of
			// this test's 18 s) but keeps 19: only the optimal parser on
			// a large dictionary finds a match of nice length mid-series
			// (enc_opt.go's early break).
			if n > 200<<10 && lv > 3 && (testing.Short() || (testutil.RaceEnabled && lv != 19)) {
				continue
			}
			name := fmt.Sprintf("%dK-level%d", n>>10, lv)
			c, err := EncodeDCZ(cur, old, lv)
			if err != nil {
				t.Fatal(name, err)
			}
			if len(c) > 400 {
				t.Errorf("%s: dcz %d bytes, want at most 400", name, len(c))
			}
			got, err := DecodeDCZ(c, old)
			if err != nil || !bytes.Equal(got, cur) {
				t.Fatalf("%s: round trip: %v", name, err)
			}
			if dump != "" {
				os.WriteFile(dump+"/"+name+".dict", old, 0o644)
				os.WriteFile(dump+"/"+name+".dcz", c, 0o644)
				os.WriteFile(dump+"/"+name+".zst", c[40:], 0o644)
				os.WriteFile(dump+"/"+name+".raw", cur, 0o644)
			}
		}
	}
}

// TestDCZDictCap checks that EncodeDCZ (issue #31) and DecodeDCZ
// (issue #61) refuse a dictionary over DCZMaxDict up front, and that the cap is the largest dcz
// window, so no byte under it is out of a decoder's reach.
func TestDCZDictCap(t *testing.T) {
	if got := 1 << DCZWindowLog(DCZMaxDict); got != DCZMaxDict || DCZMaxDict != DefaultMaxWindow {
		t.Fatalf("window for a DCZMaxDict dictionary is %d, cap %d, DefaultMaxWindow %d", got, DCZMaxDict, DefaultMaxWindow)
	}
	// The zeroed slice is never touched: the check comes before hashing
	// or indexing, so this costs no work.
	dict := make([]byte, DCZMaxDict+1)
	c, err := EncodeDCZ([]byte("hello"), dict, 3)
	if !errors.Is(err, ErrDictTooLarge) || c != nil {
		t.Fatalf("EncodeDCZ with a %d-byte dictionary: %d bytes, err %v; want ErrDictTooLarge", len(dict), len(c), err)
	}
	// A stream whose header names the oversized dictionary: the cap must
	// win over the hash check, which would otherwise hash 128 MiB.
	src, err := EncodeDCZ([]byte("hello"), []byte("small dictionary"), 3)
	if err != nil {
		t.Fatal(err)
	}
	copy(src[8:40], DCZHeader(nil)[8:40]) // any hash; the cap comes first
	d, err := DecodeDCZ(src, dict)
	if !errors.Is(err, ErrDictTooLarge) || d != nil {
		t.Fatalf("DecodeDCZ with a %d-byte dictionary: %d bytes, err %v; want ErrDictTooLarge", len(dict), len(d), err)
	}
	// Exactly DCZMaxDict is still accepted (it only fails the hash check).
	if _, err := DecodeDCZ(src, dict[:DCZMaxDict]); err == nil || errors.Is(err, ErrDictTooLarge) {
		t.Fatalf("DecodeDCZ with a DCZMaxDict dictionary: err %v; want the hash mismatch", err)
	}
}
