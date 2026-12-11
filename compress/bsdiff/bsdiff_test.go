package bsdiff

import (
	"bytes"
	"math/rand"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"
)

// edit returns a copy of b with scattered changes, insertions and
// deletions, like a rebuilt binary.
func edit(r *rand.Rand, b []byte) []byte {
	out := append([]byte(nil), b...)
	for k := 0; k < 20 && len(out) > 0; k++ {
		i := r.Intn(len(out))
		switch r.Intn(3) {
		case 0:
			out[i] ^= byte(r.Intn(255) + 1)
		case 1:
			ins := make([]byte, r.Intn(64))
			r.Read(ins)
			out = append(out[:i], append(ins, out[i:]...)...)
		case 2:
			j := min(len(out), i+r.Intn(64))
			out = append(out[:i], out[j:]...)
		}
	}
	return out
}

func corpus(t *testing.T) [][2][]byte {
	r := rand.New(rand.NewSource(1))
	exe, err := os.ReadFile("/bin/ls")
	if err != nil || len(exe) > 1<<20 {
		exe = make([]byte, 100000)
		r.Read(exe)
	}
	text := bytes.Repeat([]byte("the quick brown fox jumps over the lazy dog\n"), 2000)
	rnd := make([]byte, 5000)
	r.Read(rnd)
	return [][2][]byte{
		{nil, nil},
		{nil, []byte("hello")},
		{[]byte("hello"), nil},
		{[]byte("a"), []byte("a")},
		{text, edit(r, text)},
		{rnd, edit(r, rnd)},
		{rnd, rnd},
		{make([]byte, 10000), make([]byte, 12000)},
		{exe, edit(r, exe)},
		{rnd, text},
	}
}

func TestRoundTrip(t *testing.T) {
	for i, c := range corpus(t) {
		p, err := Diff(c[0], c[1])
		if err != nil {
			t.Fatal(err)
		}
		got, err := Patch(c[0], p)
		if err != nil {
			t.Fatalf("case %d: %v", i, err)
		}
		if !bytes.Equal(got, c[1]) {
			t.Fatalf("case %d: patch output differs", i)
		}
		if n, _ := NewSize(p); n != int64(len(c[1])) {
			t.Fatalf("case %d: NewSize %d", i, n)
		}
		if i == 8 && len(p) > len(c[1])/10 {
			t.Errorf("executable patch is %d bytes for %d", len(p), len(c[1]))
		}
	}
}

// TestInterop checks patches against the reference bsdiff and bspatch.
func TestInterop(t *testing.T) {
	bsd, err1 := exec.LookPath("bsdiff")
	bsp, err2 := exec.LookPath("bspatch")
	if err1 != nil || err2 != nil {
		t.Skip("bsdiff/bspatch not installed")
	}
	dir := t.TempDir()
	for i, c := range corpus(t) {
		if len(c[0]) == 0 || len(c[1]) == 0 {
			continue
		}
		oldF, newF := filepath.Join(dir, "old"), filepath.Join(dir, "new")
		patchF, outF := filepath.Join(dir, "patch"), filepath.Join(dir, "out")
		os.WriteFile(oldF, c[0], 0o644)
		os.WriteFile(newF, c[1], 0o644)
		// ours -> bspatch
		p, _ := Diff(c[0], c[1])
		os.WriteFile(patchF, p, 0o644)
		if out, err := exec.Command(bsp, oldF, outF, patchF).CombinedOutput(); err != nil {
			t.Fatalf("case %d: bspatch: %v %s", i, err, out)
		}
		if got, _ := os.ReadFile(outF); !bytes.Equal(got, c[1]) {
			t.Fatalf("case %d: bspatch output differs", i)
		}
		// bsdiff -> ours
		if out, err := exec.Command(bsd, oldF, newF, patchF).CombinedOutput(); err != nil {
			t.Fatalf("case %d: bsdiff: %v %s", i, err, out)
		}
		ref, _ := os.ReadFile(patchF)
		got, err := Patch(c[0], ref)
		if err != nil || !bytes.Equal(got, c[1]) {
			t.Fatalf("case %d: applying bsdiff's patch: %v", i, err)
		}
		t.Logf("case %d: ours %d bytes, bsdiff %d", i, len(p), len(ref))
	}
}

func TestCorrupt(t *testing.T) {
	old := []byte("some old content here")
	p, _ := Diff(old, []byte("some new content there"))
	for _, bad := range [][]byte{nil, []byte("BSDIFF41"), p[:31], p[:40], p[:len(p)-3]} {
		if _, err := Patch(old, bad); err == nil {
			t.Errorf("accepted %d-byte corrupt patch", len(bad))
		}
	}
}

// A control stream of entries that produce nothing compresses about a
// million to one; Patch must refuse a long run instead of reading it all.
func TestEmptyControlRun(t *testing.T) {
	build := func(emptyEntries int) []byte {
		c := make([]byte, 24*(emptyEntries+1))
		offtout(c[len(c)-16:], 1) // last entry: one extra byte
		ctrl, err := bz(c)
		if err != nil {
			t.Fatal(err)
		}
		diff, _ := bz(nil)
		extra, _ := bz([]byte{'x'})
		p := make([]byte, 32)
		copy(p, magic)
		offtout(p[8:], int64(len(ctrl)))
		offtout(p[16:], int64(len(diff)))
		offtout(p[24:], 1)
		return append(append(append(p, ctrl...), diff...), extra...)
	}
	if out, err := Patch(nil, build(maxEmpty)); err != nil || string(out) != "x" {
		t.Fatalf("short run: %q, %v", out, err)
	}
	if _, err := Patch(nil, build(maxEmpty+1)); err != ErrCorrupt {
		t.Fatalf("long run: err = %v, want ErrCorrupt", err)
	}
}

func FuzzPatch(f *testing.F) {
	old := []byte("fuzzing old data, fuzzing old data")
	p, _ := Diff(old, []byte("fuzzing new data, fuzzing old data!"))
	f.Add(p)
	f.Fuzz(func(t *testing.T, patch []byte) {
		if n, err := NewSize(patch); err != nil || n > 1<<20 {
			return
		}
		Patch(old, patch)
	})
}

// TestOldSizeLimit checks the old-file size limit at its boundary, and
// that the error says what the check does. The suffix array has
// len(old)+1 int32 entries indexed by int32, so 2^31-2 bytes is the
// largest old file; the patch format itself has 63-bit sizes.
func TestOldSizeLimit(t *testing.T) {
	if err := checkOldSize(1<<31 - 2); err != nil {
		t.Errorf("2^31-2 bytes: %v", err)
	}
	for _, n := range []int64{1<<31 - 1, 1 << 31, 1 << 40} {
		err := checkOldSize(n)
		if err == nil {
			t.Fatalf("%d bytes: accepted", n)
		}
		if !strings.Contains(err.Error(), "2^31-1 bytes or more") {
			t.Errorf("%d bytes: error %q does not match the check (2^31-1 bytes or more)", n, err)
		}
	}
}
