package zstd

import (
	"bytes"
	"encoding/binary"
	"fmt"
	"math/rand"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"git.radon.win/radon/radgo/radlib/internal/testutil"
)

func loadDicts(t *testing.T) (*Dict, *Dict) {
	b, err := os.ReadFile("testdata/dict/dict.bin")
	if err != nil {
		t.Skip(err)
	}
	d, err := ParseDict(b)
	if err != nil {
		t.Fatal(err)
	}
	r, _ := os.ReadFile("testdata/dict/rawdict.bin")
	return d, RawDict(r)
}

// Streams from the reference encoder (python-zstandard, libzstd 1.5)
// with a trained dictionary and with a raw content dictionary.
func TestDictVectors(t *testing.T) {
	d, raw := loadDicts(t)
	if d.ID() == 0 {
		t.Fatal("no dictionary ID")
	}
	files, _ := filepath.Glob("testdata/dict/*.zst")
	for _, f := range files {
		c, _ := os.ReadFile(f)
		want, _ := os.ReadFile(f[:strings.Index(f, ".")] + ".raw")
		dd := d
		if strings.Contains(filepath.Base(f), "r") {
			dd = raw
		}
		got, err := DecodeDict(c, dd)
		if err != nil || !bytes.Equal(got, want) {
			t.Fatalf("%s: %v", f, err)
		}
		if _, err := Decode(c); err == nil && dd == d {
			t.Fatalf("%s: decoded without its dictionary", f)
		}
	}
}

func TestDictRoundTrip(t *testing.T) {
	d, raw := loadDicts(t)
	files, _ := filepath.Glob("testdata/dict/*.raw")
	for _, f := range files {
		in, _ := os.ReadFile(f)
		for _, dd := range []*Dict{d, raw} {
			for _, lv := range []int{1, 3, 5, 9, 13, 19} {
				c, err := Encode(in, &WriterOptions{Level: lv, Dict: dd})
				if err != nil {
					t.Fatal(err)
				}
				plain, _ := Encode(in, &WriterOptions{Level: lv})
				got, err := DecodeDict(c, d, raw)
				if dd == raw {
					got, err = DecodeDict(c, raw)
				}
				if err != nil || !bytes.Equal(got, in) {
					t.Fatalf("%s level %d: %v", f, lv, err)
				}
				if len(c) >= len(plain) {
					t.Errorf("%s level %d: dictionary did not help (%d vs %d)", f, lv, len(c), len(plain))
				}
			}
		}
	}
}

func TestDictDump(t *testing.T) {
	dir := os.Getenv("ZSTD_DUMP")
	if dir == "" {
		t.Skip("ZSTD_DUMP not set")
	}
	d, raw := loadDicts(t)
	files, _ := filepath.Glob("testdata/dict/*.raw")
	for _, f := range files {
		in, _ := os.ReadFile(f)
		base := filepath.Base(f[:len(f)-4])
		for _, lv := range []int{1, 3, 5, 9, 13, 19} {
			c, _ := Encode(in, &WriterOptions{Level: lv, Dict: d})
			os.WriteFile(dir+"/"+base+".d"+itoa(lv)+".zst", c, 0o644)
			c, _ = Encode(in, &WriterOptions{Level: lv, Dict: raw})
			os.WriteFile(dir+"/"+base+".r"+itoa(lv)+".zst", c, 0o644)
		}
		os.WriteFile(dir+"/"+base+".raw", in, 0o644)
	}
}

func trainingSamples(n int, seed int64) [][]byte {
	rng := rand.New(rand.NewSource(seed))
	names := []string{"alice", "bob", "carol", "dave", "eve", "mallory", "trent", "peggy"}
	tags := []string{"red", "green", "blue", "admin", "guest", "beta"}
	var out [][]byte
	for i := 0; i < n; i++ {
		s := fmt.Sprintf(`{"id": %d, "user": %q, "email": "%s@example.com", "tags": [%q, %q], "score": %.6f, "active": %v, "bio": %q}`,
			rng.Intn(100000), names[rng.Intn(8)], names[rng.Intn(8)], tags[rng.Intn(6)], tags[rng.Intn(6)], rng.Float64(), rng.Intn(2) == 1,
			strings.Repeat("Lorem ipsum dolor sit amet ", rng.Intn(4)))
		out = append(out, []byte(s))
	}
	return out
}

// TestBuildDictRef decodes streams that libzstd wrote with a dictionary
// built here (set ZSTD_DUMP to the directory TestBuildDict dumped to and
// that the reference script filled).
func TestBuildDictRef(t *testing.T) {
	dir := os.Getenv("ZSTD_DUMP")
	if dir == "" {
		t.Skip("ZSTD_DUMP not set")
	}
	b, _ := os.ReadFile(dir + "/built.dict")
	d, err := ParseDict(b)
	if err != nil {
		t.Fatal(err)
	}
	files, _ := filepath.Glob(dir + "/t*.ref.zst")
	if len(files) == 0 {
		t.Skip("no reference streams")
	}
	for _, f := range files {
		c, _ := os.ReadFile(f)
		want, _ := os.ReadFile(f[:len(f)-8] + ".raw")
		got, err := DecodeDict(c, d)
		if err != nil || !bytes.Equal(got, want) {
			t.Fatalf("%s: %v", f, err)
		}
	}
	t.Logf("%d reference streams", len(files))
}

func TestBuildDict(t *testing.T) {
	n := 2000
	if testutil.RaceEnabled {
		// BuildDict's k and d search on 2,000 samples took 96 s under
		// -race (#143); 300 still trains a dictionary that halves the
		// test samples and runs the same search.
		n = 300
	}
	train := trainingSamples(n, 1)
	test := trainingSamples(200, 2)
	b, err := BuildDict(train, &DictOptions{Size: 8192})
	if err != nil {
		t.Fatal(err)
	}
	if len(b) > 8192 {
		t.Fatalf("dictionary is %d bytes", len(b))
	}
	d, err := ParseDict(b)
	if err != nil {
		t.Fatal(err)
	}
	with, without := 0, 0
	for _, s := range test {
		c, _ := Encode(s, &WriterOptions{Dict: d})
		got, err := DecodeDict(c, d)
		if err != nil || !bytes.Equal(got, s) {
			t.Fatal("round trip", err)
		}
		p, _ := Encode(s, nil)
		with += len(c)
		without += len(p)
	}
	t.Logf("dict %d bytes (id %d): %d -> %d bytes", len(b), d.ID(), without, with)
	if with*2 > without {
		t.Fatalf("dictionary helps too little: %d vs %d", with, without)
	}
	if dir := os.Getenv("ZSTD_DUMP"); dir != "" {
		os.WriteFile(dir+"/built.dict", b, 0o644)
		os.MkdirAll(dir+"/train", 0o755)
		for i, s := range train {
			os.WriteFile(fmt.Sprintf("%s/train/%04d", dir, i), s, 0o644)
		}
		for i, s := range test {
			os.WriteFile(fmt.Sprintf("%s/u%03d.raw", dir, i), s, 0o644)
		}
		for i, s := range test[:20] {
			os.WriteFile(fmt.Sprintf("%s/t%02d.raw", dir, i), s, 0o644)
			c, _ := Encode(s, &WriterOptions{Dict: d})
			os.WriteFile(fmt.Sprintf("%s/t%02d.zst", dir, i), c, 0o644)
		}
	}
}

// A formatted dictionary's repeat offsets must be 1 to the content size,
// on every platform (an offset of 2^31 or more is negative in a 32-bit int).
func TestParseDictBadRep(t *testing.T) {
	b, err := os.ReadFile("testdata/dict/dict.bin")
	if err != nil {
		t.Skip(err)
	}
	d, err := ParseDict(b)
	if err != nil {
		t.Fatal(err)
	}
	at := len(b) - len(d.Content()) - 12
	for _, v := range []uint32{0, uint32(len(d.Content())) + 1, 1 << 31, 1<<32 - 1} {
		m := append([]byte(nil), b...)
		binary.LittleEndian.PutUint32(m[at+4:], v)
		if _, err := ParseDict(m); err == nil {
			t.Errorf("repeat offset %#x accepted", v)
		}
	}
}
