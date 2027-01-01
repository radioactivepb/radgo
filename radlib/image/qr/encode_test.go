package qr

import (
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"os"
	"strings"
	"testing"
)

func (c *Code) rows() string {
	var b strings.Builder
	for y := 0; y < c.Size; y++ {
		if y > 0 {
			b.WriteByte('\n')
		}
		for x := 0; x < c.Size; x++ {
			if c.Black(x, y) {
				b.WriteByte('1')
			} else {
				b.WriteByte('0')
			}
		}
	}
	return b.String()
}

// TestSegno compares symbols with segno's (testdata/gen_segno.py) for
// data that one mode encodes best, so both choose the same segments.
func TestSegno(t *testing.T) {
	raw, err := os.ReadFile("testdata/segno.json")
	if err != nil {
		t.Fatal(err)
	}
	var f struct {
		Cases []struct {
			Text       string
			Level      string
			Mask       int
			MinVersion int
			Version    int
			GotMask    int
			SHA256     string
		}
	}
	if err := json.Unmarshal(raw, &f); err != nil {
		t.Fatal(err)
	}
	autoSame, auto, skipped := 0, 0, 0
	for _, c := range f.Cases {
		e := Encoder{Level: Level(strings.Index("LMQH", c.Level)), Mask: c.Mask + 1, MinVersion: c.MinVersion, KeepLevel: true}
		code, err := e.Encode([]byte(c.Text))
		name := c.Text
		if len(name) > 20 {
			name = name[:20] + "..."
		}
		if err != nil {
			t.Errorf("%q %s: %v", name, c.Level, err)
			continue
		}
		if code.Version != c.Version {
			t.Errorf("%q %s: version %d, segno %d", name, c.Level, code.Version, c.Version)
			continue
		}
		// segno 1.6.6 adds a zero byte after the terminator when the data
		// and terminator end on a byte boundary; skip those symbols.
		bits := segBits(segmentize([]byte(c.Text), code.Version, false), code.Version)
		if (bits+4)%8 == 0 && bits+4 < dataCodewords(code.Version, code.Level)*8 {
			skipped++
			continue
		}
		if c.Mask < 0 {
			auto++
			if code.Mask != c.GotMask {
				continue
			}
			autoSame++
		}
		sum := sha256.Sum256([]byte(code.rows()))
		if hex.EncodeToString(sum[:]) != c.SHA256 {
			t.Errorf("%q %s v%d mask %d: modules differ from segno", name, c.Level, c.Version, code.Mask)
		}
	}
	t.Logf("skipped %d symbols for segno's padding quirk", skipped)
	t.Logf("automatic mask agrees with segno in %d of %d cases", autoSame, auto)
}

// TestZXing compares whole symbols, mask choice included, with
// zxing-cpp's encoder (testdata/gen_zxing.py).
func TestZXing(t *testing.T) {
	raw, err := os.ReadFile("testdata/zxing.json")
	if err != nil {
		t.Fatal(err)
	}
	var f struct {
		Cases []struct {
			Text    string
			Level   string
			Mask    int
			Version int
			SHA256  string
		}
	}
	if err := json.Unmarshal(raw, &f); err != nil {
		t.Fatal(err)
	}
	for _, c := range f.Cases {
		e := Encoder{Level: Level(strings.Index("LMQH", c.Level)), MinVersion: c.Version, KeepLevel: true}
		code, err := e.Encode([]byte(c.Text))
		name := c.Text
		if len(name) > 20 {
			name = name[:20] + "..."
		}
		if err != nil {
			t.Errorf("%q %s: %v", name, c.Level, err)
			continue
		}
		sum := sha256.Sum256([]byte(code.rows()))
		if code.Version != c.Version || code.Mask != c.Mask || hex.EncodeToString(sum[:]) != c.SHA256 {
			t.Errorf("%q %s: got v%d mask %d, zxing-cpp v%d mask %d (identical %v)", name, c.Level, code.Version, code.Mask, c.Version, c.Mask, hex.EncodeToString(sum[:]) == c.SHA256)
		}
	}
	t.Logf("%d symbols", len(f.Cases))
}

func TestNumericCapacityLimit(t *testing.T) {
	digits := strings.Repeat("7", 7089)
	if _, err := Encode(digits, L); err != nil {
		t.Fatal(err)
	}
	if _, err := Encode(digits+"7", L); err != ErrTooLong {
		t.Fatalf("got %v, want ErrTooLong", err)
	}
}

func TestCapacityBeforeSegmentation(t *testing.T) {
	data := make([]byte, 7090)
	for _, level := range []Level{L, H, Level(99)} {
		enc := Encoder{Level: level}
		want := ErrTooLong
		if level > H {
			want = errInvalid
		}
		if _, err := enc.Encode(data); err != want {
			t.Fatal(level, err)
		}
		if _, err := Encode(string(data), level); err != want {
			t.Fatal(level, err)
		}
	}
}
func BenchmarkRejectOversize(b *testing.B) {
	s := strings.Repeat("a", 65536)
	b.ReportAllocs()
	for b.Loop() {
		_, _ = Encode(s, M)
	}
}
