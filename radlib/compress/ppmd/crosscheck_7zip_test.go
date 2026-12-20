package ppmd

import (
	"archive/zip"
	"bytes"
	"encoding/binary"
	"fmt"
	"io"
	"os"
	"os/exec"
	"path/filepath"
	"regexp"
	"strconv"
	"testing"
)

// The cross-checks run the installed 7-Zip (7zz, else 7z) and compare its
// PPMd streams with this package's, byte for byte, in both formats that use
// PPMd: 7z (variant H) and ZIP (variant I revision 1).

func sevenZip(t *testing.T) string {
	t.Helper()
	for _, name := range []string{"7zz", "7z"} {
		if p, err := exec.LookPath(name); err == nil {
			return p
		}
	}
	t.Skip("7-Zip not installed")
	return ""
}

func run7z(t *testing.T, exe string, args ...string) {
	t.Helper()
	if out, err := exec.Command(exe, args...).CombinedOutput(); err != nil {
		t.Fatalf("7z %v: %v\n%s", args, err, out)
	}
}

// crossInputs are smaller than testInputs so a few dozen 7-Zip runs stay
// quick, but still large enough to restart small models.
func crossInputs() map[string][]byte {
	in := testInputs()
	out := map[string][]byte{}
	for _, k := range []string{"one", "text", "skew", "mixed"} {
		out[k] = in[k]
	}
	out["zeros"] = in["zeros"][:50000]
	out["random"] = in["random"][:30000]
	return out
}

// 7-Zip's encoder takes orders up to 32 (its decoder, like this one, up
// to 64) and memory from 64 KiB.
func TestCross7zFormat(t *testing.T) {
	exe := sevenZip(t)
	dir := t.TempDir()
	for name, src := range crossInputs() {
		in := filepath.Join(dir, name)
		os.WriteFile(in, src, 0o644)
		for _, c := range []struct {
			order int
			mem   uint32
		}{{2, 1 << 16}, {4, 1 << 17}, {6, 1 << 16}, {8, 100000}, {16, 1 << 20}, {24, 1 << 22}, {32, 1 << 24}} {
			arc := filepath.Join(dir, fmt.Sprintf("%s-o%d-m%d.7z", name, c.order, c.mem))
			run7z(t, exe, "a", "-t7z", "-bd", "-mhc=off", "-ms=off", "-mtm=off", "-mtc=off", "-mta=off",
				fmt.Sprintf("-m0=PPMd:o=%d:mem=%db", c.order, c.mem), arc, in)
			b, err := os.ReadFile(arc)
			if err != nil {
				t.Fatal(err)
			}
			// One uncompressed header and one packed stream: the stream
			// runs from the end of the 32-byte start header to the
			// header, whose offset the start header gives.
			next := binary.LittleEndian.Uint64(b[12:])
			packed := b[32 : 32+next]
			// 7-Zip shrinks the model for small inputs; it reports the
			// settings it used.
			order, mem := methodProps(t, exe, arc)
			if order != c.order || mem > c.mem {
				t.Errorf("%s: 7-Zip used order %d, memory %d", arc, order, mem)
			}
			got, err := Decode(packed, order, mem, int64(len(src)))
			if err != nil || !bytes.Equal(got, src) {
				t.Errorf("%s: decoding 7-Zip's stream: %v", arc, err)
			}
			enc, _, err := Encode(src, &WriterOptions{Order: order, MemSize: mem})
			if err != nil {
				t.Fatal(err)
			}
			if !bytes.Equal(enc, packed) {
				t.Errorf("%s: encoder output differs from 7-Zip's (%d vs %d bytes)", arc, len(enc), len(packed))
			}
		}
	}
}

func TestCrossZipFormat(t *testing.T) {
	exe := sevenZip(t)
	dir := t.TempDir()
	for name, src := range crossInputs() {
		in := filepath.Join(dir, name)
		os.WriteFile(in, src, 0o644)
		for _, c := range []struct {
			order  int
			memMB  int
			level  int // 7-Zip uses the cut-off restore method from -mx=7
			restor int
		}{{2, 1, 5, RestoreRestart}, {8, 1, 5, RestoreRestart}, {16, 2, 5, RestoreRestart}, {6, 1, 9, RestoreCutOff}, {16, 1, 9, RestoreCutOff}} {
			arc := filepath.Join(dir, fmt.Sprintf("%s-o%d-m%d-x%d.zip", name, c.order, c.memMB, c.level))
			run7z(t, exe, "a", "-tzip", "-bd", "-mm=PPMd", fmt.Sprintf("-mx=%d", c.level),
				fmt.Sprintf("-mo=%d", c.order), fmt.Sprintf("-mmem=%dm", c.memMB), arc, in)
			z, err := zip.OpenReader(arc)
			if err != nil {
				t.Fatal(err)
			}
			if z.File[0].Method != 98 {
				z.Close() // 7-Zip stored it: PPMd would not have been smaller
				continue
			}
			rc, err := z.File[0].OpenRaw()
			if err != nil {
				t.Fatal(err)
			}
			raw, _ := io.ReadAll(rc)
			z.Close()
			props := binary.LittleEndian.Uint16(raw)
			order, mem, restore := int(props&15)+1, uint32(props>>4&0xff+1)<<20, int(props>>12)
			// 7-Zip shrinks the model for small inputs.
			if order != c.order || mem > uint32(c.memMB)<<20 || restore != c.restor {
				t.Errorf("%s: props order %d mem %d restore %d", arc, order, mem, restore)
			}
			got, err := DecodeI(raw[2:], order, mem, restore, int64(len(src)))
			if err != nil || !bytes.Equal(got, src) {
				t.Errorf("%s: decoding 7-Zip's stream: %v", arc, err)
			}
			enc, err := EncodeI(src, &WriterIOptions{Order: order, MemSize: mem, Restore: restore})
			if err != nil {
				t.Fatal(err)
			}
			if !bytes.Equal(enc, raw[2:]) {
				t.Errorf("%s: encoder output differs from 7-Zip's (%d vs %d bytes)", arc, len(enc), len(raw)-2)
			}
		}
	}
}

// methodProps reads the PPMd order and memory size of the archive's only
// file from 7-Zip's listing ("PPMD:o32:mem22", "PPMD:o8:mem100000b").
func methodProps(t *testing.T, exe, arc string) (int, uint32) {
	t.Helper()
	out, err := exec.Command(exe, "l", "-slt", arc).Output()
	if err != nil {
		t.Fatal(err)
	}
	m := regexp.MustCompile(`Method = PPMD:o(\d+):mem(\d+)([bkmg]?)`).FindSubmatch(out)
	if m == nil {
		t.Fatalf("%s: no PPMd method in listing:\n%s", arc, out)
	}
	order, _ := strconv.Atoi(string(m[1]))
	n, _ := strconv.ParseUint(string(m[2]), 10, 32)
	switch string(m[3]) {
	case "":
		n = 1 << n
	case "k":
		n <<= 10
	case "m":
		n <<= 20
	case "g":
		n <<= 30
	}
	return order, uint32(n)
}
