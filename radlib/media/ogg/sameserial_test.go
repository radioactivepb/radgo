package ogg

import (
	"bytes"
	"encoding/binary"
	"fmt"
	"io"
	"testing"
	"time"

	"git.radon.win/radon/radgo/radlib/media"
)

// sameSerial joins Ogg files, giving all their pages the serial number of
// the first.
func sameSerial(t *testing.T, files ...[]byte) []byte {
	t.Helper()
	var f bytes.Buffer
	serial := binary.LittleEndian.Uint32(files[0][14:])
	pw := NewPageWriter(&f)
	for _, b := range files {
		pr := NewPageReader(bytes.NewReader(b))
		for {
			pg, err := pr.ReadPage()
			if err == io.EOF {
				break
			}
			if err != nil {
				t.Fatal(err)
			}
			pg.Serial = serial
			if err := pw.WritePage(pg); err != nil {
				t.Fatal(err)
			}
		}
	}
	return f.Bytes()
}

// Issue #156: before the next group of a chained file was read, one that
// uses the same serial number gave its length to the track of the first
// group, and Seek could land in it. Each packet is 20 ms and about 400
// bytes.
func TestSameSerialUnread(t *testing.T) {
	for _, packets := range [][]int{
		{2000, 500},        // the second group is shorter
		{2000, 2000},       // as long
		{500, 6000},        // much longer
		{100, 3000},        // the first ends before the first probe
		{3000, 50},         // the second is within the last 64 KiB
		{5000, 3000},       // both long
		{700, 9000, 800},   // three groups
		{2000, 2000, 2000}, // three of a length
		{9000, 1000},
	} {
		t.Run(fmt.Sprint(packets), func(t *testing.T) {
			var files [][]byte
			for i, n := range packets {
				files = append(files, opusFile(t, n, byte(i+1)))
			}
			f := sameSerial(t, files...)
			n := packets[0]
			length := time.Duration(n) * 20 * time.Millisecond
			r := fresh(t, f)
			// The pre-skip is not part of the length.
			if d := media.ToDuration(r.Tracks()[0].Duration, 48000); d > length || d < length-20*time.Millisecond || r.Duration != d {
				t.Errorf("track %v, Duration %v, want %v", d, r.Duration, length)
			}
			for _, at := range []int{n / 4, n / 2, n - 30, n - 1, n + 100, 100000} {
				r := fresh(t, f)
				if err := r.Seek(1, time.Duration(at)*20*time.Millisecond); err != nil {
					t.Fatal(err)
				}
				p := first(t, r)
				i := int(p.Data[1]) | int(p.Data[2])<<8
				if at >= n { // past the end, the second group follows
					if p.Data[3] != 2 || p.Track != 2 || i != 0 {
						t.Errorf("Seek(packet %d): packet %d of group %d on track %d", at, i, p.Data[3], p.Track)
					}
				} else if p.Data[3] != 1 || p.Track != 1 || i > at || i < at-60 {
					t.Errorf("Seek(packet %d): packet %d of group %d on track %d", at, i, p.Data[3], p.Track)
				}
			}
		})
	}
}

type countReader struct {
	*bytes.Reader
	n int
}

func (c *countReader) Read(p []byte) (int, error) {
	n, err := c.Reader.Read(p)
	c.n += n
	return n, err
}

// The search for a group that uses a serial number again reads a few
// pieces of the file, not all of it.
func TestSameSerialBounded(t *testing.T) {
	one := opusFile(t, 40000, 1) // 16 MiB
	two := opusFile(t, 20000, 2)
	for name, f := range map[string][]byte{
		"one group":         one,
		"same serial":       sameSerial(t, one, two),
		"other serial":      append(bytes.Clone(one), two...),
		"garbage after":     append(bytes.Clone(one), make([]byte, 16<<20)...),
		"garbage, then BOS": append(append(sameSerial(t, one), make([]byte, 16<<20)...), sameSerial(t, one, two)...),
	} {
		src := &countReader{Reader: bytes.NewReader(f)}
		r, err := NewReader(src)
		if err != nil {
			t.Fatal(name, err)
		}
		// Without the search, up to 5.3 MiB are read for the durations.
		limit := 4 << 20
		if name != "one group" && name != "same serial" {
			limit = 9 << 20
		}
		t.Logf("%s: %d bytes read to open a file of %d", name, src.n, len(f))
		if src.n > limit {
			t.Errorf("%s: %d bytes read to open", name, src.n)
		}
		src.n = 0
		if err := r.Seek(1, 100*time.Second); err != nil {
			t.Fatal(name, err)
		}
		t.Logf("%s: %d bytes read to seek", name, src.n)
		if p := first(t, r); p.Data[3] != 1 || p.Track != 1 {
			t.Errorf("%s: Seek gives group %d on track %d", name, p.Data[3], p.Track)
		}
	}
}

// Groups of two tracks with the same serial numbers, and a later group of
// much smaller packets, so more pages to a byte. The source does not
// stand at its start.
func TestSameSerialTracks(t *testing.T) {
	group := func(n, size int, tag byte) []byte {
		p := newRawPages(t)
		p.page(FlagBOS, 1, 0, opusHead1())
		p.page(FlagBOS, 2, 0, opusHead1())
		p.page(0, 1, 0, opusTags())
		p.page(0, 2, 0, opusTags())
		for i := 1; i <= n; i++ {
			flags := uint8(0)
			if i == n {
				flags = FlagEOS
			}
			for serial := uint32(1); serial <= 2; serial++ {
				pkt := make([]byte, size)
				pkt[0], pkt[1], pkt[2], pkt[3] = 0xf8, byte(i-1), byte((i-1)>>8), tag
				p.page(flags, serial, int64(i)*960, pkt)
			}
		}
		return p.buf.Bytes()
	}
	front := []byte("not Ogg")
	for k, f := range [][]byte{
		append(group(1500, 400, 1), group(1500, 400, 2)...),
		append(group(1500, 1000, 1), group(9000, 10, 2)...),
		append(group(1500, 10, 1), group(1500, 1000, 2)...),
	} {
		src := bytes.NewReader(append(bytes.Clone(front), f...))
		src.Seek(int64(len(front)), io.SeekStart)
		r, err := NewReader(src)
		if err != nil {
			t.Fatal(err)
		}
		for _, tr := range r.Tracks() {
			if tr.Duration != 1500*960 {
				t.Errorf("track %d: %d samples, want %d", tr.ID, tr.Duration, 1500*960)
			}
		}
		if err := r.Seek(2, 29*time.Second); err != nil {
			t.Fatal(err)
		}
		for {
			p := first(t, r)
			if p.Data[3] != 1 {
				t.Fatalf("case %d: Seek gives group %d on track %d", k, p.Data[3], p.Track)
			}
			if p.Track == 2 {
				break
			}
		}
	}
}
