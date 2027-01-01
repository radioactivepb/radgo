package mp4

import (
	"bytes"
	"encoding/binary"
	"errors"
	"io"
	"math"
	"os"
	"testing"
	"time"

	"git.radon.win/radon/radgo/radlib/media"
)

// stsd makes a sample description with one audio entry.
func audioStsd(format string, version, channels, bits int, more []byte, boxes ...[]byte) []byte {
	b := make([]byte, 28)
	binary.BigEndian.PutUint16(b[8:], uint16(version))
	binary.BigEndian.PutUint16(b[16:], uint16(channels))
	binary.BigEndian.PutUint16(b[18:], uint16(bits))
	binary.BigEndian.PutUint32(b[24:], 48000<<16)
	b = append(b, more...)
	for _, x := range boxes {
		b = append(b, x...)
	}
	e := binary.BigEndian.AppendUint32(nil, uint32(8+len(b)))
	e = append(append(e, format...), b...)
	return append([]byte{0, 0, 0, 0, 0, 0, 0, 1}, e...)
}

func sampleBox(typ string, body ...byte) []byte {
	b := binary.BigEndian.AppendUint32(nil, uint32(8+len(body)))
	return append(append(b, typ...), body...)
}

// lpcm makes what version 2 of a sound description adds.
func lpcm(channels, bits, flags, bytes, frames int) []byte {
	b := binary.BigEndian.AppendUint32(nil, 72)
	b = binary.BigEndian.AppendUint64(b, math.Float64bits(96000))
	for _, v := range []int{channels, 0x7f000000, bits, flags, bytes, frames} {
		b = binary.BigEndian.AppendUint32(b, uint32(v))
	}
	return b
}

func TestPCMEntries(t *testing.T) {
	v1 := make([]byte, 16)
	le := sampleBox("wave", sampleBox("enda", 0, 1)...)
	type f = media.PCMFormat
	for _, c := range []struct {
		entry []byte
		want  f // the zero value: not understood
	}{
		{audioStsd("sowt", 0, 2, 16, nil), f{BitsPerSample: 16}},
		{audioStsd("sowt", 0, 2, 8, nil), f{BitsPerSample: 8, Signed: true}},
		{audioStsd("twos", 0, 2, 16, nil), f{BitsPerSample: 16, BigEndian: true}},
		{audioStsd("twos", 0, 1, 8, nil), f{BitsPerSample: 8, Signed: true}},
		{audioStsd("raw ", 0, 2, 8, nil), f{BitsPerSample: 8}},
		{audioStsd("NONE", 0, 2, 16, nil), f{BitsPerSample: 16, BigEndian: true}},
		{audioStsd("in24", 1, 2, 16, v1), f{BitsPerSample: 24, BigEndian: true}},
		{audioStsd("in24", 1, 2, 16, v1, le), f{BitsPerSample: 24}},
		{audioStsd("in32", 0, 2, 16, nil, sampleBox("enda", 0, 1)), f{BitsPerSample: 32}},
		{audioStsd("fl32", 1, 2, 16, v1, le), f{BitsPerSample: 32, Float: true}},
		{audioStsd("fl64", 1, 2, 16, v1), f{BitsPerSample: 64, Float: true, BigEndian: true}},
		{audioStsd("lpcm", 2, 3, 16, lpcm(2, 24, 4|8, 6, 1)), f{BitsPerSample: 24}},
		{audioStsd("lpcm", 2, 3, 16, lpcm(2, 32, 1|2|8, 8, 1)), f{BitsPerSample: 32, Float: true, BigEndian: true}},
		{audioStsd("lpcm", 2, 3, 16, lpcm(2, 8, 4|8, 2, 1)), f{BitsPerSample: 8, Signed: true}},
		{audioStsd("lpcm", 2, 3, 16, lpcm(2, 8, 8, 2, 1)), f{BitsPerSample: 8}},
		{audioStsd("lpcm", 2, 3, 16, lpcm(2, 16, 8, 4, 1)), f{}},    // unsigned
		{audioStsd("lpcm", 2, 3, 16, lpcm(2, 24, 4|32, 6, 1)), f{}}, // not interleaved
		{audioStsd("lpcm", 2, 3, 16, lpcm(2, 20, 4, 6, 1)), f{}},    // bits in wider bytes
		{audioStsd("lpcm", 2, 3, 16, lpcm(2, 24, 4|8, 8, 1)), f{}},  // padded
		{audioStsd("lpcm", 1, 2, 16, v1), f{}},                      // says nothing
		{audioStsd("ipcm", 0, 2, 16, nil, sampleBox("pcmC", 0, 0, 0, 0, 1, 24)), f{BitsPerSample: 24}},
		{audioStsd("ipcm", 0, 2, 16, nil, sampleBox("pcmC", 0, 0, 0, 0, 0, 16)), f{BitsPerSample: 16, BigEndian: true}},
		{audioStsd("fpcm", 0, 2, 16, nil, sampleBox("pcmC", 0, 0, 0, 0, 1, 64)), f{BitsPerSample: 64, Float: true}},
		{audioStsd("fpcm", 0, 2, 16, nil, sampleBox("pcmC", 0, 0, 0, 0, 1, 16)), f{}},
		{audioStsd("ipcm", 0, 2, 16, nil), f{}},
	} {
		track := media.Track{Kind: media.KindAudio}
		if err := parseStsd(&track, c.entry); err != nil {
			t.Fatal(err)
		}
		format := string(c.entry[12:16])
		if c.want == (f{}) {
			if track.Codec != format {
				t.Errorf("%s: codec %q %+v", format, track.Codec, track.PCM)
			}
			continue
		}
		if track.Codec != media.CodecPCM || track.PCM != c.want {
			t.Errorf("%s: codec %q, %+v, not %+v", format, track.Codec, track.PCM, c.want)
		}
	}
	// Video has a "raw " codec of its own.
	track := media.Track{Kind: media.KindVideo}
	entry := audioStsd("raw ", 0, 0, 0, make([]byte, 50))
	if err := parseStsd(&track, entry); err != nil || track.Codec != "raw " {
		t.Fatal(track.Codec, err)
	}
}

// A file counts every frame of uncompressed sound as a sample; they are read
// many to a packet.
func TestPCMPackets(t *testing.T) {
	b, err := os.ReadFile("../wav/testdata/s24be.mov")
	if err != nil {
		t.Fatal(err)
	}
	const frames, size = 4800, 6
	for _, c := range []struct {
		opt   *ReaderOptions
		group int
	}{{nil, 1024}, {&ReaderOptions{MaxPacket: 100}, 16}, {&ReaderOptions{MaxSamples: 5}, 1024}, {&ReaderOptions{MaxPacket: -1, MaxSamples: -1}, 1024}} {
		d, err := NewReaderOptions(bytes.NewReader(b), c.opt)
		if err != nil {
			t.Fatal(c.opt, err)
		}
		var at, pos int64
		for {
			p, err := d.ReadPacket()
			if err == io.EOF {
				break
			}
			if err != nil {
				t.Fatal(err)
			}
			n := int64(len(p.Data) / size)
			if p.PTS != at || p.DTS != at || p.Duration != n || !p.Key || n != min(int64(c.group), frames-at) || pos != 0 && p.Pos != pos {
				t.Fatalf("%+v: packet of %d frames at %d, %d", c.opt, n, p.PTS, at)
			}
			at, pos = at+n, p.Pos+int64(len(p.Data))
		}
		if at != frames {
			t.Fatal(c.opt, at, "frames")
		}
		if err := d.Seek(0, 3000*time.Second/48000); err != nil {
			t.Fatal(err)
		}
		if p, err := d.ReadPacket(); err != nil || p.PTS != int64(3000/c.group*c.group) {
			t.Fatal(c.opt, p.PTS, err)
		}
	}
	// The limit counts packets, of which there are 5.
	if _, err := NewReaderOptions(bytes.NewReader(b), &ReaderOptions{MaxSamples: 4}); !errors.Is(err, ErrTooLarge) {
		t.Fatal(err)
	}
}

// zeros is a file that begins with head and goes on with zeros up to size.
type zeros struct {
	head      []byte
	size, pos int64
}

func (z *zeros) Read(p []byte) (int, error) {
	if z.pos >= z.size {
		return 0, io.EOF
	}
	n := int(min(int64(len(p)), z.size-z.pos))
	clear(p[:n])
	if z.pos < int64(len(z.head)) {
		copy(p[:n], z.head[z.pos:])
	}
	z.pos += int64(n)
	return n, nil
}

func (z *zeros) Seek(off int64, whence int) (int64, error) {
	switch whence {
	case io.SeekCurrent:
		off += z.pos
	case io.SeekEnd:
		off += z.size
	}
	z.pos = off
	return off, nil
}

// An hour of uncompressed sound has more frames than DefaultMaxSamples, and
// opens all the same, since the limit counts packets.
func TestPCMHour(t *testing.T) {
	const rate, frames, offset = 48000, 3600 * 48000, 1 << 15
	var w buf
	w.box("ftyp", func(w *buf) { w.str("isom"); w.u32(0) })
	w.box("moov", func(w *buf) {
		w.box("trak", func(w *buf) {
			w.full("tkhd", 0, 0, func(w *buf) {
				w.u32(0)
				w.u32(0)
				w.u32(1)
				w.zeros(8 + 8 + 8 + 36 + 8)
			})
			w.box("mdia", func(w *buf) {
				w.full("mdhd", 0, 0, func(w *buf) {
					w.u32(0)
					w.u32(0)
					w.u32(rate)
					w.u32(frames)
					w.u32(0)
				})
				w.full("hdlr", 0, 0, func(w *buf) { w.u32(0); w.str("soun"); w.zeros(12) })
				w.box("minf", func(w *buf) {
					w.box("stbl", func(w *buf) {
						w.full("stsd", 0, 0, func(w *buf) { w.raw(audioStsd("sowt", 0, 2, 16, nil)[4:]) })
						w.full("stts", 0, 0, func(w *buf) { w.u32(1); w.u32(frames); w.u32(1) })
						w.full("stsz", 0, 0, func(w *buf) { w.u32(4); w.u32(frames) })
						w.full("stsc", 0, 0, func(w *buf) { w.u32(1); w.u32(1); w.u32(rate); w.u32(1) })
						w.full("stco", 0, 0, func(w *buf) {
							w.u32(3600)
							for i := range 3600 {
								w.u32(uint32(offset + i*rate*4))
							}
						})
					})
				})
			})
		})
	})
	if len(w.b) > offset-8 {
		t.Fatal("the header is longer than expected", len(w.b))
	}
	head := make([]byte, offset)
	copy(head, w.b)
	// What is between the moov box and the samples is a box of its own.
	binary.BigEndian.PutUint32(head[len(w.b):], uint32(offset-len(w.b)))
	copy(head[len(w.b)+4:], "free")
	d, err := NewReader(&zeros{head: head, size: offset + frames*4})
	if err != nil {
		t.Fatal(err)
	}
	// Each chunk of one second is 47 packets.
	if d.ti[0].count != 3600*47 {
		t.Fatal(d.ti[0].count, "packets")
	}
	if err := d.Seek(0, time.Hour-time.Second/2); err != nil {
		t.Fatal(err)
	}
	p, err := d.ReadPacket()
	if err != nil || p.PTS > frames-rate/2 || p.PTS+p.Duration <= frames-rate/2 {
		t.Fatal(p.PTS, p.Duration, err)
	}
}
