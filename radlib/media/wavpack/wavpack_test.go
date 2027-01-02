package wavpack_test

import (
	"bytes"
	"crypto/sha256"
	"encoding/binary"
	"errors"
	"fmt"
	"io"
	"math"
	"os"
	"slices"
	"testing"

	"git.radon.win/radon/radgo/radlib/media"
	"git.radon.win/radon/radgo/radlib/media/audio"
	"git.radon.win/radon/radgo/radlib/media/matroska"
	"git.radon.win/radon/radgo/radlib/media/wavpack"
)

// The files of testdata, made by testdata/gen.sh. sum is the start of the
// SHA-256 of what wvunpack 5.6.0 makes of them.
var files = []struct {
	name, corr, sum string
	format          audio.Format
	frames          int
	lossy           bool
}{
	{"s16.wv", "", "9a8fd50dee4cbf4e", audio.Format{SampleRate: 8000, Channels: 2, Layout: audio.Stereo, BitsPerSample: 16}, 4000, false},
	{"u8.wv", "", "17cfad0af5bd9629", audio.Format{SampleRate: 8000, Channels: 1, Layout: audio.Mono, BitsPerSample: 8}, 2000, false},
	{"s24.wv", "", "5e8197a2ea7ce7dd", audio.Format{SampleRate: 48000, Channels: 2, Layout: audio.Stereo, BitsPerSample: 24}, 2400, false},
	{"s32.wv", "", "cd04d9cc5cfb85c5", audio.Format{SampleRate: 48000, Channels: 2, Layout: audio.Stereo, BitsPerSample: 32}, 2400, false},
	{"f32.wv", "", "e9ff7a57ea9f7d86", audio.Format{SampleRate: 44100, Channels: 2, Layout: audio.Stereo, BitsPerSample: 32, Float: true}, 2205, false},
	{"six.wv", "", "783e647a9831eee5", audio.Format{SampleRate: 44100, Channels: 6, Layout: audio.Surround51, BitsPerSample: 16}, 1764, false},
	{"ff.wv", "", "9a8fd50dee4cbf4e", audio.Format{SampleRate: 8000, Channels: 2, Layout: audio.Stereo, BitsPerSample: 16}, 4000, false},
	{"hybrid.wv", "hybrid.wvc", "9a8fd50dee4cbf4e", audio.Format{SampleRate: 8000, Channels: 2, Layout: audio.Stereo, BitsPerSample: 16}, 4000, false},
	{"hybrid.wv", "", "d13db82e1a4b33c1", audio.Format{SampleRate: 8000, Channels: 2, Layout: audio.Stereo, BitsPerSample: 16}, 4000, true},
}

// raw returns the samples of a file as the original stored them.
func raw(t testing.TB, r *wavpack.Reader) (out []byte, damage []error) {
	t.Helper()
	f := r.Format()
	width := f.BitsPerSample / 8
	ints := make([]int32, 500*f.Channels)
	floats := make([]float32, 500*f.Channels)
	for {
		var n int
		var err error
		if f.Float {
			n, err = r.ReadFloat32(floats)
			for _, v := range floats[:n] {
				out = binary.LittleEndian.AppendUint32(out, math.Float32bits(v))
			}
		} else {
			n, err = r.ReadInt32(ints)
			for _, v := range ints[:n] {
				if width == 1 {
					v += 128
				}
				for i := range width {
					out = append(out, byte(v>>(8*i)))
				}
			}
		}
		switch {
		case err == io.EOF:
			return out, damage
		case errors.Is(err, audio.ErrDamaged):
			damage = append(damage, err)
		case err != nil:
			t.Fatal(err)
		}
		if len(damage) > 1000 {
			t.Fatal("no end of damage", damage[0])
		}
	}
}

func open(t testing.TB, path, corr string, check bool) *wavpack.Reader {
	t.Helper()
	b, err := os.ReadFile(path)
	if err != nil {
		t.Fatal(err)
	}
	opt := &wavpack.Options{CheckMD5: check}
	if corr != "" {
		c, err := os.ReadFile(corr)
		if err != nil {
			t.Fatal(err)
		}
		opt.Correction = bytes.NewReader(c)
	}
	r, err := wavpack.NewReader(bytes.NewReader(b), opt)
	if err != nil {
		t.Fatal(err)
	}
	return r
}

func read(t testing.TB, name string) []byte {
	t.Helper()
	b, err := os.ReadFile("testdata/" + name)
	if err != nil {
		t.Fatal(err)
	}
	return b
}

// onlyReader hides Seek.
type onlyReader struct{ io.Reader }

// oneByte gives one byte for each call.
type oneByte struct{ r io.Reader }

func (o oneByte) Read(p []byte) (int, error) { return o.r.Read(p[:min(len(p), 1)]) }

func TestDecode(t *testing.T) {
	for _, c := range files {
		t.Run(c.name+c.corr, func(t *testing.T) {
			opt := func() *wavpack.Options {
				o := &wavpack.Options{CheckMD5: true}
				if c.corr != "" {
					o.Correction = bytes.NewReader(read(t, c.corr))
				}
				return o
			}
			file := read(t, c.name)
			r, err := wavpack.NewReader(bytes.NewReader(file), opt())
			if err != nil {
				t.Fatal(err)
			}
			if f := r.Format(); f != c.format {
				t.Errorf("format %+v, want %+v", f, c.format)
			}
			if r.Lossy() != c.lossy || r.Length() != int64(c.frames) {
				t.Error("lossy", r.Lossy(), "length", r.Length())
			}
			got, damage := raw(t, r)
			if sum := fmt.Sprintf("%x", sha256.Sum256(got))[:16]; sum != c.sum || len(damage) != 0 {
				t.Fatal("sum", sum, damage)
			}
			frame := len(got) / c.frames
			for _, at := range []int{c.frames / 2, 0, 1, c.frames - 1, 511, 512, c.frames, c.frames + 1000} {
				if err := r.SeekFrame(int64(at)); err != nil {
					t.Fatal(err)
				}
				part, damage := raw(t, r)
				if !bytes.Equal(part, got[min(at, c.frames)*frame:]) || len(damage) != 0 {
					t.Error("seek to", at, "gave", len(part)/frame, "frames", damage)
				}
			}

			// Without Seek, and a byte at a time.
			o := opt()
			if c.corr != "" {
				o.Correction = oneByte{o.Correction}
			}
			r, err = wavpack.NewReader(oneByte{bytes.NewReader(file)}, o)
			if err != nil {
				t.Fatal(err)
			}
			if again, damage := raw(t, r); !bytes.Equal(again, got) || len(damage) != 0 {
				t.Error("a byte at a time:", len(again)/frame, damage)
			}
			if err := r.SeekFrame(0); !errors.Is(err, audio.ErrNotSeekable) {
				t.Error("seek without Seek:", err)
			}
		})
	}
}

func TestFloats(t *testing.T) {
	r, err := wavpack.NewReader(bytes.NewReader(read(t, "f32.wv")), nil)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := r.ReadInt32(make([]int32, 10)); !errors.Is(err, wavpack.ErrUnsupported) || !errors.Is(err, errors.ErrUnsupported) {
		t.Error("ReadInt32 of floats:", err)
	}
	r, err = wavpack.NewReader(bytes.NewReader(read(t, "s24.wv")), nil)
	if err != nil {
		t.Fatal(err)
	}
	ints := make([]int32, 100)
	if _, err := r.ReadInt32(ints); err != nil {
		t.Fatal(err)
	}
	if err := r.SeekFrame(0); err != nil {
		t.Fatal(err)
	}
	floats := make([]float32, 100)
	if _, err := r.ReadFloat32(floats); err != nil {
		t.Fatal(err)
	}
	for i, v := range ints {
		if want := float32(v) / (1 << 23); floats[i] != want {
			t.Fatal(i, floats[i], want)
		}
	}
	if _, err := r.ReadFloat32(floats[:1]); err != io.ErrShortBuffer {
		t.Error("a buffer under a frame:", err)
	}
}

// blocks returns where the blocks of a file begin.
func blocks(file []byte) (at []int) {
	for i := 0; i+8 <= len(file) && string(file[i:i+4]) == "wvpk"; i += 8 + int(binary.LittleEndian.Uint32(file[i+4:])) {
		at = append(at, i)
	}
	return at
}

// A damaged block is silence of its length, and the rest is exact. A missing
// one is too.
func TestDamage(t *testing.T) {
	file := read(t, "s16.wv")
	r, err := wavpack.NewReader(bytes.NewReader(file), nil)
	if err != nil {
		t.Fatal(err)
	}
	want, _ := raw(t, r)
	at := blocks(file)
	if len(at) < 8 {
		t.Fatal(len(at), "blocks")
	}
	const frame = 4
	silent := slices.Clone(want)
	clear(silent[3*512*frame : 4*512*frame])
	flipped := slices.Clone(file)
	flipped[at[3]+(at[4]-at[3])/2] ^= 0x10
	header := slices.Clone(file)
	header[at[3]] = 'x'
	for name, bad := range map[string][]byte{
		"a bit":     flipped,
		"a header":  header,
		"a block":   slices.Concat(file[:at[3]], file[at[4]:]),
		"junk over": slices.Concat(file[:at[3]], bytes.Repeat([]byte("wvpk junk "), 100), file[at[4]:]),
	} {
		r, err := wavpack.NewReader(bytes.NewReader(bad), &wavpack.Options{CheckMD5: true})
		if err != nil {
			t.Fatal(name, err)
		}
		got, damage := raw(t, r)
		if !bytes.Equal(got, silent) {
			t.Error(name, len(got)/frame, "frames, not as expected")
		}
		// The block, and at the end the MD5 sum.
		if len(damage) != 2 || !errors.Is(damage[1], wavpack.ErrMD5) {
			t.Error(name, damage)
		}
	}

	// A cut file ends early, without an error.
	r, err = wavpack.NewReader(bytes.NewReader(file[:at[5]+40]), nil)
	if err != nil {
		t.Fatal(err)
	}
	if got, damage := raw(t, r); !bytes.Equal(got, want[:5*512*frame]) || len(damage) != 0 {
		t.Error("cut:", len(got)/frame, damage)
	}

	// Sound between blocks that were never made: the first block is gone.
	r, err = wavpack.NewReader(bytes.NewReader(file[at[1]:]), nil)
	if err != nil {
		t.Fatal(err)
	}
	if got, damage := raw(t, r); !bytes.Equal(got, want[512*frame:]) || len(damage) != 0 {
		t.Error("from the second block:", len(got)/frame, damage)
	}
}

// A missing or damaged correction leaves the lossy sound, and says so.
func TestCorrectionDamage(t *testing.T) {
	file, corr := read(t, "hybrid.wv"), read(t, "hybrid.wvc")
	at := blocks(corr)
	opt := &wavpack.Options{Correction: bytes.NewReader(slices.Concat(corr[:at[1]], corr[at[2]:]))}
	r, err := wavpack.NewReader(bytes.NewReader(file), opt)
	if err != nil {
		t.Fatal(err)
	}
	got, damage := raw(t, r)
	if len(got) != 16000 || len(damage) != 1 {
		t.Fatal(len(got), damage)
	}
	exact, _ := raw(t, open(t, "testdata/s16.wv", "", false))
	lossy, _ := raw(t, open(t, "testdata/hybrid.wv", "", false))
	want := slices.Concat(exact[:4000], lossy[4000:8000], exact[8000:])
	if !bytes.Equal(got, want) {
		t.Error("not exact outside the block and lossy in it")
	}
}

func TestMD5(t *testing.T) {
	file := read(t, "s16.wv")
	// The sum is in a part of the last block.
	i := bytes.LastIndex(file, []byte{0x26, 8})
	if i < 0 {
		t.Fatal("no MD5 part")
	}
	bad := slices.Clone(file)
	bad[i+5] ^= 1
	resum(t, bad[blocks(file)[len(blocks(file))-1]:])
	for _, check := range []bool{false, true} {
		r, err := wavpack.NewReader(bytes.NewReader(bad), &wavpack.Options{CheckMD5: check})
		if err != nil {
			t.Fatal(err)
		}
		_, damage := raw(t, r)
		if check != (len(damage) == 1 && errors.Is(damage[0], wavpack.ErrMD5) && errors.Is(damage[0], audio.ErrDamaged)) {
			t.Error("check", check, damage)
		}
	}
}

// resum puts the right checksum on a block whose last part is a checksum of
// 4 bytes.
func resum(t *testing.T, block []byte) {
	t.Helper()
	at := len(block) - 6
	if block[at] != 0x2f || block[at+1] != 2 {
		t.Fatalf("no checksum at the end: % x", block[at:])
	}
	sum := uint32(math.MaxUint32)
	for b := block[:at]; len(b) > 0; b = b[2:] {
		sum = sum*3 + uint32(b[0]) + uint32(b[1])<<8
	}
	binary.LittleEndian.PutUint32(block[at+2:], sum)
}

// block makes a block header.
func block(frames, flags uint32, body ...byte) []byte {
	b := []byte("wvpk")
	b = binary.LittleEndian.AppendUint32(b, uint32(24+len(body)))
	b = binary.LittleEndian.AppendUint16(b, 0x410)
	b = append(b, 0, 0)
	for _, v := range []uint32{math.MaxUint32, 0, frames, flags, 0} {
		b = binary.LittleEndian.AppendUint32(b, v)
	}
	return append(b, body...)
}

func TestErrors(t *testing.T) {
	const stereo16 = 1 | 9<<23 | 0x1800
	many := block(1000, stereo16, 0x0d, 3, 0xff, 0, 0x0f, 0, 0, 0) // channels 4096
	for _, c := range []struct {
		name string
		file []byte
		want error
	}{
		{"empty", nil, wavpack.ErrFormat},
		{"another format", []byte("RIFF....WAVEfmt "), wavpack.ErrFormat},
		{"a mark alone", []byte("wvpk"), wavpack.ErrFormat},
		{"no whole block", read(t, "s16.wv")[:100], wavpack.ErrFormat},
		{"DSD", block(1000, stereo16|1<<31), wavpack.ErrUnsupported},
		{"DSD", block(1000, stereo16|1<<31), media.ErrUnsupported},
		{"too many channels", many, media.ErrTooLarge},
		{"no rate", block(1000, 1|15<<23|0x1800), wavpack.ErrFormat},
	} {
		if _, err := wavpack.NewReader(bytes.NewReader(c.file), nil); !errors.Is(err, c.want) {
			t.Error(c.name, err)
		}
	}
	// A file of one header without sound.
	r, err := wavpack.NewReader(bytes.NewReader(block(0, stereo16)), nil)
	if err != nil {
		t.Fatal(err)
	}
	if n, err := r.ReadFloat32(make([]float32, 100)); n != 0 || err != io.EOF || r.Length() != 0 {
		t.Error("no sound:", n, err, r.Length())
	}
	broken := errors.New("broken pipe")
	file := read(t, "s16.wv")
	r, err = wavpack.NewReader(io.MultiReader(bytes.NewReader(file[:len(file)/2]), &failing{broken}), nil)
	if err != nil {
		t.Fatal(err)
	}
	for {
		_, err = r.ReadFloat32(make([]float32, 100))
		if err != nil {
			break
		}
	}
	if !errors.Is(err, broken) {
		t.Error("the input's error:", err)
	}
}

type failing struct{ err error }

func (f *failing) Read([]byte) (int, error) { return 0, f.err }

// A few bytes must not stand for hours of silence.
func TestHugeGap(t *testing.T) {
	file := slices.Clone(read(t, "s16.wv"))
	at := blocks(file)
	for _, i := range at[3:] {
		file[i+10] = 1 // 2 to the 32 frames further on
		binary.LittleEndian.PutUint32(file[i+24:], binary.LittleEndian.Uint32(file[i+24:])&^0x10000000)
	}
	r, err := wavpack.NewReader(bytes.NewReader(file), nil)
	if err != nil {
		t.Fatal(err)
	}
	got, damage := raw(t, r)
	if len(got) > 1<<20 || len(damage) == 0 {
		t.Error(len(got), damage)
	}
}

func TestTrack(t *testing.T) {
	d, err := matroska.NewReader(bytes.NewReader(read(t, "s16.mka")))
	if err != nil {
		t.Fatal(err)
	}
	r, err := wavpack.NewTrackReader(d, 0, nil)
	if err != nil {
		t.Fatal(err)
	}
	if f := r.Format(); f != files[0].format || r.Lossy() {
		t.Error(f, r.Lossy())
	}
	got, damage := raw(t, r)
	if sum := fmt.Sprintf("%x", sha256.Sum256(got))[:16]; sum != files[0].sum || len(damage) != 0 {
		t.Fatal("sum", sum, len(got), damage)
	}
	for _, at := range []int{2000, 0, 511, 512, 3999, 4000} {
		if err := r.SeekFrame(int64(at)); err != nil {
			t.Fatal(err)
		}
		part, damage := raw(t, r)
		if !bytes.Equal(part, got[at*4:]) || len(damage) != 0 {
			t.Error("seek to", at, "gave", len(part)/4, damage)
		}
	}
	if _, err := wavpack.NewTrackReader(d, 99, nil); !errors.Is(err, wavpack.ErrFormat) {
		t.Error("no such track:", err)
	}
}

// mkvPackets gives the packets of a Matroska file from memory.
type mkvPackets struct {
	tracks []media.Track
	list   []media.Packet
}

func (p *mkvPackets) Tracks() []media.Track { return p.tracks }

func (p *mkvPackets) ReadPacket() (media.Packet, error) {
	if len(p.list) == 0 {
		return media.Packet{}, io.EOF
	}
	next := p.list[0]
	p.list = p.list[1:]
	return next, nil
}

// hybridPackets are those of hybrid.mka, which mkvmerge made of hybrid.wv
// and hybrid.wvc.
func hybridPackets(t *testing.T) *mkvPackets {
	t.Helper()
	d, err := matroska.NewReader(bytes.NewReader(read(t, "hybrid.mka")))
	if err != nil {
		t.Fatal(err)
	}
	p := &mkvPackets{tracks: d.Tracks()}
	for {
		next, err := d.ReadPacket()
		if err == io.EOF {
			return p
		}
		if err != nil {
			t.Fatal(err)
		}
		p.list = append(p.list, next)
	}
}

// TestTrackCorrection decodes a hybrid Matroska track, whose correction is
// beside its packets.
func TestTrackCorrection(t *testing.T) {
	exact, _ := raw(t, open(t, "testdata/hybrid.wv", "testdata/hybrid.wvc", false))
	lossy, _ := raw(t, open(t, "testdata/hybrid.wv", "", false))
	if bytes.Equal(exact, lossy) {
		t.Fatal("the correction changes nothing")
	}
	track := func(p *mkvPackets) *wavpack.Reader {
		t.Helper()
		r, err := wavpack.NewTrackReader(p, 0, nil)
		if err != nil {
			t.Fatal(err)
		}
		return r
	}

	d, err := matroska.NewReader(bytes.NewReader(read(t, "hybrid.mka")))
	if err != nil {
		t.Fatal(err)
	}
	r, err := wavpack.NewTrackReader(d, 0, nil)
	if err != nil {
		t.Fatal(err)
	}
	got, damage := raw(t, r)
	if r.Lossy() || !bytes.Equal(got, exact) || len(damage) != 0 {
		t.Fatal("with the correction: lossy", r.Lossy(), len(got), len(exact), damage)
	}
	for _, at := range []int{2500, 0, 3999} {
		if err := r.SeekFrame(int64(at)); err != nil {
			t.Fatal(err)
		}
		if part, damage := raw(t, r); !bytes.Equal(part, exact[at*4:]) || len(damage) != 0 {
			t.Error("seek to", at, "gave", len(part)/4, damage)
		}
	}

	p := hybridPackets(t)
	for i := range p.list {
		p.list[i].Additional = nil
	}
	r = track(p)
	if got, damage := raw(t, r); !r.Lossy() || !bytes.Equal(got, lossy) || len(damage) != 0 {
		t.Error("without the correction: lossy", r.Lossy(), len(got), damage)
	}

	// Two packets in the middle without it keep their lossy sound. Each holds
	// 1000 frames of 4 bytes.
	p = hybridPackets(t)
	p.list[1].Additional, p.list[2].Additional = nil, nil
	got, damage = raw(t, track(p))
	want := slices.Concat(exact[:4000], lossy[4000:12000], exact[12000:])
	if !bytes.Equal(got, want) || len(damage) != 1 || !errors.Is(damage[0], audio.ErrDamaged) {
		t.Error("two packets without:", len(got), damage)
	}

	// Damaged correction data costs its packet only.
	for _, bad := range [][]byte{{1}, {1, 2, 3, 4}, bytes.Repeat([]byte{0xff}, 100)} {
		p = hybridPackets(t)
		p.list[1].Additional = bad
		got, damage = raw(t, track(p))
		if len(got) != len(exact) || len(damage) != 1 || !bytes.Equal(got[8000:], exact[8000:]) {
			t.Error("bad correction", bad[0], len(got), damage)
		}
	}
}
