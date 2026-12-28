package vp9

import (
	"bytes"
	"encoding/binary"
	"os"
	"path/filepath"
	"testing"

	"git.radon.win/radon/radgo/radlib/media/matroska"
)

// TestInvalidFiles decodes the libvpx project's damaged files, which must end
// in errors at most, never in a panic. RADLIB_VPX_INVALID is a folder with
// them; the names are in libvpx's test/invalid_file_test.cc and the files at
// https://storage.googleapis.com/downloads.webmproject.org/test_data/libvpx/.
func TestInvalidFiles(t *testing.T) {
	dir := os.Getenv("RADLIB_VPX_INVALID")
	if dir == "" {
		t.Skip("RADLIB_VPX_INVALID is not set")
	}
	paths, _ := filepath.Glob(filepath.Join(dir, "invalid-*"))
	if len(paths) == 0 {
		t.Fatalf("no files in %s", dir)
	}
	for _, path := range paths {
		t.Run(filepath.Base(path), func(t *testing.T) {
			packets := damagedPackets(t, path)
			for _, threads := range []int{1, 4} {
				frames, failed := 0, 0
				d := Decoder{Threads: threads}
				take := func(fs []*Frame, err error) {
					if err != nil {
						failed++
					}
					for _, f := range fs {
						frames++
						f.Release()
					}
				}
				for _, p := range packets {
					take(d.Push(p, 0))
				}
				take(d.Drain())
				t.Logf("%d threads: %d packets, %d frames, %d errors", threads, len(packets), frames, failed)
			}
		})
	}
}

// damagedPackets returns the packets of a WebM or IVF file as far as they can
// be read.
func damagedPackets(t *testing.T, path string) (packets [][]byte) {
	data, err := os.ReadFile(path)
	if err != nil {
		t.Fatal(err)
	}
	if filepath.Ext(path) == ".ivf" {
		for p := data[min(32, len(data)):]; len(p) >= 12; {
			n := min(int(binary.LittleEndian.Uint32(p)), len(p)-12)
			packets = append(packets, p[12:12+n])
			p = p[12+n:]
		}
		return packets
	}
	r, err := matroska.NewReader(bytes.NewReader(data))
	if err != nil {
		t.Logf("not a WebM file: %v", err)
		return nil
	}
	for {
		p, err := r.ReadPacket()
		if err != nil {
			return packets
		}
		packets = append(packets, bytes.Clone(p.Data))
	}
}
