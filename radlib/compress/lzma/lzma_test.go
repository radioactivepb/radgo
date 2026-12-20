package lzma

import (
	"bytes"
	"errors"
	"io"
	"math/rand"
	"os"
	"os/exec"
	"path/filepath"
	"strconv"
	"strings"
	"testing"
	"testing/iotest"

	"git.radon.win/radon/radgo/radlib/internal/lzmaopt"
	"git.radon.win/radon/radgo/radlib/internal/testutil"
)

func rawFor(t *testing.T, f string) []byte {
	base := filepath.Base(f)
	raw, err := os.ReadFile("testdata/" + base[:strings.IndexByte(base, '-')] + ".raw")
	if err != nil {
		t.Fatal(err)
	}
	return raw
}

func decodeFile(f string, comp []byte, wrap func(io.Reader) io.Reader) ([]byte, error) {
	var r io.Reader = bytes.NewReader(comp)
	if wrap != nil {
		r = wrap(r)
	}
	if strings.HasSuffix(f, ".lzma2") {
		return io.ReadAll(NewReader2(r, 64<<20))
	}
	z, err := NewReader(r)
	if err != nil {
		return nil, err
	}
	return io.ReadAll(z)
}

// testdata/*.lzma and *.lzma2 come from xz 5 (liblzma): presets 0 to 9e,
// unusual lc/lp/pb, 4 KiB and 8 KiB dictionaries (so the window wraps),
// end markers (.lzma written from a pipe) and uncompressed LZMA2 chunks.
func TestReferenceStreams(t *testing.T) {
	files, _ := filepath.Glob("testdata/*.lzma*")
	if len(files) < 10 {
		t.Fatal("missing testdata")
	}
	for _, f := range files {
		comp, _ := os.ReadFile(f)
		raw := rawFor(t, f)
		got, err := decodeFile(f, comp, nil)
		if err != nil || !bytes.Equal(got, raw) {
			t.Fatalf("%s: err=%v len=%d/%d", f, err, len(got), len(raw))
		}
		got, err = decodeFile(f, comp, iotest.OneByteReader)
		if err != nil || !bytes.Equal(got, raw) {
			t.Fatalf("%s one byte: %v", f, err)
		}
		for i := 0; i < len(comp); i += 1 + len(comp)/30 {
			if _, err := decodeFile(f, comp[:i], nil); err == nil {
				t.Fatalf("%s truncated at %d: no error", f, i)
			}
		}
	}
}

func corpus() map[string][]byte {
	m := map[string][]byte{"empty": {}, "one": {'z'}, "short": []byte("abracadabra abracadabra")}
	for _, n := range []string{"text", "mixed", "rnd"} {
		b, _ := os.ReadFile("testdata/" + n + ".raw")
		m[n] = b
	}
	m["zeros"] = make([]byte, 3<<20)
	big := bytes.Repeat(m["mixed"], 10) // 3 MiB: several LZMA2 chunks, window slides
	m["big"] = big
	return m
}

func TestRoundTrip(t *testing.T) {
	for name, data := range corpus() {
		opts := []WriterOptions{{Level: 1}, {}, {Level: 9}, {Level: 3, DictSize: 4096}, {SetLCLPPB: true, LC: 0, LP: 2, PB: 0}}
		if strconv.IntSize == 32 || testing.Short() {
			// Level 9 asks for a 64 MiB dictionary, about 580 MiB of encoder
			// memory: too much for a 32-bit address space (#186) and slow
			// to allocate under -short. Same code paths with 8 MiB.
			opts[2] = WriterOptions{Level: 9, DictSize: 8 << 20}
		}
		if testutil.RaceEnabled && len(data) > 1<<20 {
			// Under -race the 3 MiB inputs at levels above 1 took over 6 of
			// this package's 7 minutes (#143), so they run only at the
			// cheapest match finder. Level 1 still splits LZMA2 chunks at
			// both the 2 MiB unpacked and the 64 KiB packed limit, and
			// level 1 with a 4 KiB dictionary keeps the case where an
			// LZMA2 chunk starts further back than the window, so slide
			// must keep history from the chunk start. The other option
			// sets (default, 9, lc/lp/pb) run on these inputs only
			// without -race; they still run on text, mixed and rnd here.
			opts = []WriterOptions{{Level: 1}, {Level: 1, DictSize: 4096}}
		}
		for _, o := range opts {
			for _, kind := range []string{"lzma", "lzma2", "sized"} {
				var buf bytes.Buffer
				var w *Writer
				var err error
				switch kind {
				case "lzma":
					w, err = NewWriter(&buf, &o)
				case "sized":
					o2 := o
					o2.Size = int64(len(data))
					w, err = NewWriter(&buf, &o2)
				default:
					w, err = NewWriter2(&buf, &o)
				}
				if err != nil {
					t.Fatal(err)
				}
				for p := data; len(p) > 0; {
					n := min(len(p), 1+len(p)%100003)
					w.Write(p[:n])
					p = p[n:]
				}
				if err := w.Close(); err != nil {
					t.Fatal(err)
				}
				comp := buf.Bytes()
				var r *Reader
				if kind == "lzma2" {
					r = NewReader2(bytes.NewReader(comp), w.Props().DictSize)
				} else {
					r, err = NewReader(bytes.NewReader(comp))
					if err != nil {
						t.Fatalf("%s %s %+v: %v", name, kind, o, err)
					}
				}
				got, err := io.ReadAll(r)
				if err != nil || !bytes.Equal(got, data) {
					t.Fatalf("%s %s %+v: err=%v len=%d/%d", name, kind, o, err, len(got), len(data))
				}
			}
		}
	}
}

// If xz is installed, it must decode what we write.
func TestXZCommandDecodes(t *testing.T) {
	if _, err := exec.LookPath("xz"); err != nil {
		t.Skip("xz not installed")
	}
	data := corpus()["mixed"]
	for _, lvl := range []int{1, 6} {
		var a, b bytes.Buffer
		w, _ := NewWriter(&a, &WriterOptions{Level: lvl})
		w.Write(data)
		w.Close()
		w2, _ := NewWriter2(&b, &WriterOptions{Level: lvl})
		w2.Write(data)
		w2.Close()
		for _, c := range []struct {
			args []string
			in   []byte
		}{
			{[]string{"-d", "--format=lzma", "-c"}, a.Bytes()},
			{[]string{"-d", "--format=raw", "--lzma2=dict=8MiB", "-c"}, b.Bytes()},
		} {
			cmd := exec.Command("xz", c.args...)
			cmd.Stdin = bytes.NewReader(c.in)
			out, err := cmd.Output()
			if err != nil || !bytes.Equal(out, data) {
				t.Fatalf("level %d xz %v: %v", lvl, c.args, err)
			}
		}
	}
}

func TestCorruptNoPanic(t *testing.T) {
	files, _ := filepath.Glob("testdata/*.lzma*")
	rng := rand.New(rand.NewSource(1))
	for _, f := range files {
		c, _ := os.ReadFile(f)
		for k := 0; k < 60; k++ {
			m := append([]byte(nil), c...)
			m[rng.Intn(len(m))] ^= byte(1 << rng.Intn(8))
			decodeFile(f, m, nil)
		}
	}
}

// A header claiming a 4 GiB dictionary must not allocate it. Since #432
// such a stream needs ReaderOptions.MaxDictSize unless it states a size.
func TestHugeDictHeader(t *testing.T) {
	var buf bytes.Buffer
	w, _ := NewWriter(&buf, &WriterOptions{Level: 1})
	w.Write([]byte("small"))
	w.Close()
	b := buf.Bytes()
	b[1], b[2], b[3], b[4] = 0xff, 0xff, 0xff, 0xff
	if _, err := NewReader(bytes.NewReader(b)); !errors.Is(err, ErrDictTooLarge) {
		t.Fatalf("default limit: %v", err)
	}
	r, err := NewReaderOptions(bytes.NewReader(b), &ReaderOptions{MaxDictSize: -1})
	if err != nil {
		t.Fatal(err)
	}
	got, err := io.ReadAll(r)
	if err != nil || string(got) != "small" || cap(r.w.buf) > 1<<20 {
		t.Fatalf("%q %v cap=%d", got, err, cap(r.w.buf))
	}
}

func FuzzDecode(f *testing.F) {
	files, _ := filepath.Glob("testdata/*.lzma")
	for _, name := range files {
		if c, err := os.ReadFile(name); err == nil && len(c) < 1<<13 {
			f.Add(c)
		}
	}
	f.Fuzz(func(t *testing.T, b []byte) {
		if r, err := NewReader(bytes.NewReader(b)); err == nil {
			io.Copy(io.Discard, io.LimitReader(r, 4<<20))
		}
		io.Copy(io.Discard, io.LimitReader(NewReader2(bytes.NewReader(b), 1<<20), 4<<20))
	})
}

func BenchmarkDecode(b *testing.B) {
	data := corpus()["text"]
	var buf bytes.Buffer
	w, _ := NewWriter2(&buf, nil)
	w.Write(data)
	w.Close()
	b.SetBytes(int64(len(data)))
	for i := 0; i < b.N; i++ {
		io.Copy(io.Discard, NewReader2(bytes.NewReader(buf.Bytes()), 8<<20))
	}
}

func FuzzRoundTrip(f *testing.F) {
	f.Add([]byte("hello hello hello hello, abcabcabcabd"), uint8(6), false)
	f.Add(bytes.Repeat([]byte{0, 1, 2}, 400), uint8(9), true)
	f.Fuzz(func(t *testing.T, b []byte, level uint8, two bool) {
		if len(b) > 1<<16 {
			return
		}
		opt := &WriterOptions{Level: int(level%9) + 1, DictSize: 1 << 16}
		var buf bytes.Buffer
		var w *Writer
		var err error
		if two {
			w, err = NewWriter2(&buf, opt)
		} else {
			w, err = NewWriter(&buf, opt)
		}
		if err != nil {
			t.Fatal(err)
		}
		for i := 0; i < len(b); i += 1000 {
			w.Write(b[i:min(i+1000, len(b))])
		}
		if err := w.Close(); err != nil {
			t.Fatal(err)
		}
		var r io.Reader
		if two {
			r = NewReader2(bytes.NewReader(buf.Bytes()), 1<<16)
		} else {
			r, err = NewReader(bytes.NewReader(buf.Bytes()))
			if err != nil {
				t.Fatal(err)
			}
		}
		got, err := io.ReadAll(r)
		if err != nil || !bytes.Equal(got, b) {
			t.Fatalf("level %d lzma2 %v: %v", opt.Level, two, err)
		}
	})
}

func TestDictLimit32(t *testing.T) {
	_, _, err := (&WriterOptions{DictSize: 64 << 20}).resolve(false)
	if strconv.IntSize == 32 {
		if err == nil {
			t.Fatal("64 MiB dictionary accepted on 32-bit")
		}
		p, _, err := (&WriterOptions{Level: 9}).resolve(false)
		if err != nil || p.DictSize != maxDict32 {
			t.Fatalf("level 9 on 32-bit: %v %d", err, p.DictSize)
		}
	} else if err != nil {
		t.Fatal(err)
	}
}

// The options check in internal/lzmaopt carries its own copy of the level
// dictionary sizes; it must agree with the encoder's level table.
func TestLevelDictMatchesLzmaopt(t *testing.T) {
	for i := 1; i <= 9; i++ {
		if levels[i].dict != lzmaopt.LevelDict[i] {
			t.Errorf("level %d: dict %d here, %d in lzmaopt", i, levels[i].dict, lzmaopt.LevelDict[i])
		}
	}
}
