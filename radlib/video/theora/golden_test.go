package theora

import (
	"bytes"
	"crypto/md5"
	"encoding/binary"
	"encoding/hex"
	"fmt"
	"os"
	"os/exec"
	"strings"
	"testing"

	"git.radon.win/radon/radgo/radlib/media/ogg"
)

// digest returns one checksum for those of the frames.
func digest(sums []string) string {
	h := md5.Sum([]byte(strings.Join(sums, "\n")))
	return hex.EncodeToString(h[:])
}

// TestGolden compares all samples of the frames with those of libtheora, whose checksums are in testdata/sums.txt.
func TestGolden(t *testing.T) {
	file, err := os.ReadFile("testdata/sums.txt")
	if err != nil {
		t.Fatal(err)
	}
	want := map[string]string{}
	for _, line := range strings.Split(strings.TrimSpace(string(file)), "\n") {
		name, sum, _ := strings.Cut(line, " ")
		want[name] = sum
	}
	names, all := streams(t)
	for i, name := range names {
		threads := []int{1, 2, 7}
		if strings.HasPrefix(name, "random") {
			threads = threads[i%3:][:1]
		}
		for _, n := range threads {
			sums, damaged := decodeAll(t, all[name].decoder(t, n), all[name].packets)
			if got := digest(sums); got != want[name] || damaged > 0 {
				t.Errorf("%s with %d threads: %s, want %s (%d frames, %d damaged)", name, n, got, want[name], len(sums), damaged)
			}
		}
	}
}

// TestReference decodes the streams with libtheora too, by the program
// testdata/reference.c whose path RADLIB_THEORA_REF has, and compares its
// frames with those here. With RADLIB_THEORA_UPDATE=1 it writes
// testdata/sums.txt from them. FFmpeg isn't used: 6.1 reads some headers in
// another way than the specification.
func TestReference(t *testing.T) {
	program := os.Getenv("RADLIB_THEORA_REF")
	if program == "" {
		t.Skip("RADLIB_THEORA_REF is not set")
	}
	names, all := streams(t)
	var file strings.Builder
	for _, name := range names {
		s := all[name]
		headers, err := ogg.XiphUnlace(s.private)
		if err != nil {
			t.Fatal(err)
		}
		var in []byte
		for _, p := range append(headers, s.packets...) {
			in = append(binary.LittleEndian.AppendUint32(in, uint32(len(p))), p...)
		}
		cmd := exec.Command(program)
		cmd.Stdin = bytes.NewReader(in)
		out, err := cmd.Output()
		if err != nil {
			t.Fatalf("%s: %v", name, err)
		}
		got, _ := decodeAll(t, s.decoder(t, 0), s.packets)
		size := len(out) / len(got)
		var want []string
		for i := range got {
			h := md5.Sum(out[i*size:][:size])
			if want = append(want, hex.EncodeToString(h[:])); got[i] != want[i] {
				t.Errorf("%s: frame %d differs", name, i)
				break
			}
		}
		fmt.Fprintln(&file, name, digest(want))
	}
	if os.Getenv("RADLIB_THEORA_UPDATE") != "" {
		if err := os.WriteFile("testdata/sums.txt", []byte(file.String()), 0o644); err != nil {
			t.Fatal(err)
		}
	}
}

func BenchmarkPush(b *testing.B) {
	path := os.Getenv("RADLIB_THEORA_BENCH")
	s := clip(b, "420.ogv")
	if path != "" {
		s = clipAt(b, path)
	}
	for _, threads := range []int{1, 0} {
		b.Run(fmt.Sprintf("threads=%d", threads), func(b *testing.B) {
			d := s.decoder(b, threads)
			for i := range b.N {
				frames, err := d.Push(s.packets[i%len(s.packets)], 0)
				if err != nil {
					b.Fatal(err)
				}
				for _, f := range frames {
					f.Release()
				}
			}
			d.Drain()
			b.ReportMetric(float64(b.N)/b.Elapsed().Seconds(), "frames/s")
		})
	}
}
