package zstd

import (
	"bytes"
	"os"
	"path/filepath"
	"strings"
	"testing"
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
