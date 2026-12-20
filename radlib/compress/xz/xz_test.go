package xz

import (
	"bytes"
	"encoding/binary"
	"io"
	"math/rand"
	"os"
	"os/exec"
	"path/filepath"
	"strconv"
	"strings"
	"testing"
	"testing/iotest"

	"git.radon.win/radon/radgo/radlib/compress/bcj"
)

func rawFor(f string) []byte {
	base := filepath.Base(f)
	raw, _ := os.ReadFile("testdata/" + base[:strings.IndexByte(base, '-')] + ".raw")
	return raw
}

// testdata/*.xz were written by xz 5: every check type, presets 0 to 9e,
// several blocks (including multithreaded output with sizes in the block
// headers), every BCJ filter, a BCJ start offset and Delta+x86 chains.
func TestReferenceFiles(t *testing.T) {
	files, _ := filepath.Glob("testdata/*.xz")
	if len(files) < 10 {
		t.Fatal("missing testdata")
	}
	for _, f := range files {
		comp, _ := os.ReadFile(f)
		raw := rawFor(f)
		got, err := Decode(comp)
		if err != nil || !bytes.Equal(got, raw) {
			t.Fatalf("%s: %v (len %d/%d)", f, err, len(got), len(raw))
		}
		z, err := NewReader(iotest.OneByteReader(bytes.NewReader(comp)))
		if err != nil {
			t.Fatal(err)
		}
		got, err = io.ReadAll(z)
		if err != nil || !bytes.Equal(got, raw) {
			t.Fatalf("%s one byte: %v", f, err)
		}
		for i := 0; i < len(comp); i += 1 + len(comp)/40 {
			if _, err := Decode(comp[:i]); err == nil {
				t.Fatalf("%s truncated at %d: no error", f, i)
			}
		}
	}
}

func TestConcatenated(t *testing.T) {
	a, _ := os.ReadFile("testdata/small-default.xz")
	b, _ := os.ReadFile("testdata/exe-x86.xz")
	raw := append(rawFor("small-"), rawFor("exe-")...)
	all := append(append(append([]byte{}, a...), 0, 0, 0, 0), b...)
	got, err := Decode(all)
	if err != nil || !bytes.Equal(got, raw) {
		t.Fatal(err)
	}
	bad := append(append(append([]byte{}, a...), 0, 0), b...)
	if _, err := Decode(bad); err == nil {
		t.Fatal("padding not a multiple of 4 accepted")
	}
	// Flipping any byte of the check, index or footer must be caught.
	for i := len(a) - 40; i < len(a); i++ {
		m := append([]byte{}, a...)
		m[i] ^= 1
		if _, err := Decode(m); err == nil {
			t.Fatalf("flip at %d of %d not detected", i, len(a))
		}
	}
}

func TestRoundTrip(t *testing.T) {
	data := append(rawFor("small-"), rawFor("exe-")...)
	for i, o := range []WriterOptions{
		{},
		{Level: 1, Check: CheckCRC32},
		{Check: CheckSHA256, BlockSize: 10000},
		{NoCheck: true, BCJ: bcj.X86},
		{Delta: 2, BCJ: bcj.ARM64, Level: 3},
		{BCJ: bcj.RISCV, Level: 1},
	} {
		t.Run(strconv.Itoa(i), func(t *testing.T) {
			enc, err := Encode(data, &o)
			if err != nil {
				t.Fatal(err)
			}
			got, err := Decode(enc)
			if err != nil || !bytes.Equal(got, data) {
				t.Fatalf("%+v: %v", o, err)
			}
			if findXZ() == "" {
				return
			}
			// The filters came in xz 5.4 (ARM64) and 5.6 (RISC-V).
			major, minor := 0, 0
			switch o.BCJ {
			case bcj.ARM64:
				major, minor = 5, 4
			case bcj.RISCV:
				major, minor = 5, 6
			}
			cmd := exec.Command(needXZ(t, major, minor), "-d", "-c")
			cmd.Stdin = bytes.NewReader(enc)
			var stderr bytes.Buffer
			cmd.Stderr = &stderr
			out, err := cmd.Output()
			if err != nil && xzTooOld(stderr.Bytes()) {
				t.Skipf("%+v: the installed xz does not know the filter: %s", o, bytes.TrimSpace(stderr.Bytes()))
			}
			if err != nil || !bytes.Equal(out, data) {
				t.Fatalf("%+v: xz -d: %v %s", o, err, stderr.Bytes())
			}
		})
	}
}

func TestCorruptNoPanic(t *testing.T) {
	files, _ := filepath.Glob("testdata/*.xz")
	rng := rand.New(rand.NewSource(1))
	for _, f := range files {
		c, _ := os.ReadFile(f)
		for k := 0; k < 40; k++ {
			m := append([]byte(nil), c...)
			m[rng.Intn(len(m))] ^= byte(1 << rng.Intn(8))
			Decode(m)
		}
	}
}

func FuzzDecode(f *testing.F) {
	for _, name := range []string{"testdata/small-crc32.xz", "testdata/exe-arm.xz"} {
		if c, err := os.ReadFile(name); err == nil {
			f.Add(c)
		}
	}
	f.Fuzz(func(t *testing.T, b []byte) {
		if z, err := NewReader(bytes.NewReader(b)); err == nil {
			io.Copy(io.Discard, io.LimitReader(z, 4<<20))
		}
	})
}

// TestXZRISCV decodes what xz's own RISC-V filter (xz 5.6 and later) makes
// from bytes dense with JAL and AUIPC patterns.
func TestXZRISCV(t *testing.T) {
	if _, err := exec.LookPath("xz"); err != nil {
		t.Skip("xz not installed")
	}
	data := riscvLike(1 << 18)
	cmd := exec.Command("xz", "-c", "--riscv", "--lzma2=preset=1")
	cmd.Stdin = bytes.NewReader(data)
	enc, err := cmd.Output()
	if err != nil {
		t.Skipf("this xz has no RISC-V filter: %v", err)
	}
	got, err := Decode(enc)
	if err != nil || !bytes.Equal(got, data) {
		t.Fatalf("decoding xz --riscv: %v", err)
	}
	// And the other way: xz decodes this package's RISC-V filter.
	ours, err := Encode(data, &WriterOptions{BCJ: bcj.RISCV, Level: 1})
	if err != nil {
		t.Fatal(err)
	}
	cmd = exec.Command("xz", "-d", "-c")
	cmd.Stdin = bytes.NewReader(ours)
	if out, err := cmd.Output(); err != nil || !bytes.Equal(out, data) {
		t.Fatalf("xz -d of our RISC-V stream: %v", err)
	}
}

// riscvLike is random bytes with many JAL opcodes and AUIPC pairs whose
// second instruction uses the AUIPC's register, the shapes the RISC-V
// filter converts, including rd = x0 and x2.
func riscvLike(n int) []byte {
	rng := rand.New(rand.NewSource(11))
	b := make([]byte, n)
	rng.Read(b)
	for i := 0; i+8 <= n; i += 2 * (1 + rng.Intn(8)) {
		switch rng.Intn(3) {
		case 0:
			b[i] = 0xEF
			b[i+1] &^= 0x0D
		case 1, 2:
			rd := uint32(rng.Intn(32))
			auipc := uint32(rng.Uint32())&0xFFFFF000 | rd<<7 | 0x17
			inst2 := uint32(rng.Uint32())&^(0x1F<<15) | rd<<15
			inst2 = inst2&^3 | 3
			binary.LittleEndian.PutUint32(b[i:], auipc)
			binary.LittleEndian.PutUint32(b[i+4:], inst2)
		}
	}
	return b
}

// Bad LZMA2 options fail in NewWriter, not at the first Write (#197).
func TestNewWriterChecksOptions(t *testing.T) {
	bad := []WriterOptions{{Level: 10}, {Level: -1}, {DictSize: 1<<30 + 1}}
	if strconv.IntSize == 32 {
		bad = append(bad, WriterOptions{DictSize: 64 << 20})
	}
	for _, opt := range bad {
		var buf bytes.Buffer
		if _, err := NewWriter(&buf, &opt); err == nil {
			t.Errorf("%+v: no error from NewWriter", opt)
		}
		if buf.Len() != 0 {
			t.Errorf("%+v: wrote %d bytes before failing", opt, buf.Len())
		}
	}
	if _, err := NewWriter(io.Discard, &WriterOptions{Level: 9, DictSize: 4096}); err != nil {
		t.Errorf("good options: %v", err)
	}
}
