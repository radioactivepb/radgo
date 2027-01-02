package wavpack_test

import (
	"bytes"
	"encoding/binary"
	"errors"
	"io"
	"testing"

	"git.radon.win/radon/radgo/radlib/media"
	"git.radon.win/radon/radgo/radlib/media/audio"
	"git.radon.win/radon/radgo/radlib/media/matroska"
	"git.radon.win/radon/radgo/radlib/media/wavpack"
)

// unchecked removes the checksums of the blocks, which would stop almost all
// that the fuzzer changes at the door.
func unchecked(b []byte) []byte {
	b = bytes.Clone(b)
	for i := 0; i+32 <= len(b); {
		if string(b[i:i+4]) != "wvpk" {
			i++
			continue
		}
		size := int(binary.LittleEndian.Uint32(b[i+4:])) + 8
		if size < 32 || size > len(b)-i {
			i++
			continue
		}
		b[i+27] &^= 0x10
		for at := i + 32; at+2 <= i+size; {
			id, n, head := b[at], int(b[at+1])*2, 2
			if id&0x80 != 0 && at+4 <= i+size {
				n += int(b[at+2])<<9 | int(b[at+3])<<17
				head = 4
			}
			if id&0x3f == 0x2f {
				b[at] = 0x20 // a part that means nothing
			}
			at += head + n
		}
		i += size
	}
	return b
}

// use reads some of r, seeks, and reads again.
func use(t *testing.T, r *wavpack.Reader, seek int64) {
	f := r.Format()
	if f.Channels < 1 || f.Channels > wavpack.MaxChannels || f.SampleRate <= 0 {
		t.Fatal("format", f)
	}
	buf := make([]float32, 300*f.Channels)
	read := func() {
		total := 0
		for range 2000 {
			n, err := r.ReadFloat32(buf)
			if n%f.Channels != 0 || err != nil && n != 0 || err == nil && n == 0 {
				t.Fatal("a read gave", n, err)
			}
			if err != nil && !errors.Is(err, audio.ErrDamaged) {
				return
			}
			if total += n; total > 1<<22 {
				return
			}
		}
	}
	r.Length()
	read()
	if err := r.SeekFrame(seek); err == nil {
		read()
	}
}

func FuzzDecode(f *testing.F) {
	for _, name := range []string{"s16.wv", "u8.wv", "s24.wv", "s32.wv", "f32.wv", "six.wv", "ff.wv", "hybrid.wv"} {
		b := read(f, name)
		f.Add(b, []byte(nil), int64(700), true)
		f.Add(b[:len(b)/3], []byte(nil), int64(0), false)
	}
	f.Add(read(f, "hybrid.wv"), read(f, "hybrid.wvc"), int64(1500), true)
	f.Fuzz(func(t *testing.T, file, corr []byte, seek int64, plain bool) {
		if plain {
			file, corr = unchecked(file), unchecked(corr)
		}
		opt := &wavpack.Options{CheckMD5: true}
		if len(corr) > 0 {
			opt.Correction = bytes.NewReader(corr)
		}
		r, err := wavpack.NewReader(bytes.NewReader(file), opt)
		if err != nil {
			return
		}
		use(t, r, max(seek, 0))
	})
}

// packets is a track whose packets are cut out of a byte string.
type packets struct {
	rest  []byte
	extra []byte // the Additional of each packet, cut the same way
	n     int
}

func (p *packets) Tracks() []media.Track {
	return []media.Track{{ID: 1, Kind: media.KindAudio, Codec: "A_WAVPACK4", SampleRate: 8000, Channels: 2, Timescale: 1000, CodecPrivate: []byte{0x10, 4}}}
}

func (p *packets) ReadPacket() (media.Packet, error) {
	if len(p.rest) < 2 {
		return media.Packet{}, io.EOF
	}
	n := min(int(binary.LittleEndian.Uint16(p.rest)), len(p.rest)-2)
	data := p.rest[2 : 2+n]
	p.rest = p.rest[2+n:]
	p.n++
	// 64 ms is the length of a block of the test files.
	next := media.Packet{Track: 1, PTS: int64(p.n-1) * 64, Data: data, Pos: -1}
	if len(p.extra) >= 2 {
		n = min(int(binary.LittleEndian.Uint16(p.extra)), len(p.extra)-2)
		next.Additional, p.extra = p.extra[2:2+n], p.extra[2+n:]
	}
	return next, nil
}

func FuzzTrack(f *testing.F) {
	// The blocks of a file, as Matroska holds them.
	for _, name := range []string{"s16.wv", "six.wv", "f32.wv", "hybrid.wv"} {
		file := unchecked(read(f, name))
		var track, one []byte
		at := blocks(file)
		for i, from := range at {
			to := len(file)
			if i+1 < len(at) {
				to = at[i+1]
			}
			b := file[from:to]
			flags := binary.LittleEndian.Uint32(b[24:])
			if binary.LittleEndian.Uint32(b[20:]) == 0 {
				continue
			}
			if flags&0x800 != 0 {
				one = append(one[:0], b[20:24]...)
			}
			one = append(one, b[24:32]...)
			if flags&0x1800 != 0x1800 {
				one = binary.LittleEndian.AppendUint32(one, uint32(len(b)-32))
			}
			one = append(one, b[32:]...)
			if flags&0x1000 != 0 {
				track = binary.LittleEndian.AppendUint16(track, uint16(len(one)))
				track = append(track, one...)
			}
		}
		f.Add(track, []byte(nil), int64(700))
	}
	// A hybrid track with its correction.
	d, err := matroska.NewReader(bytes.NewReader(read(f, "hybrid.mka")))
	if err != nil {
		f.Fatal(err)
	}
	var track, extra []byte
	for {
		p, err := d.ReadPacket()
		if err != nil {
			break
		}
		track = append(binary.LittleEndian.AppendUint16(track, uint16(len(p.Data))), p.Data...)
		extra = append(binary.LittleEndian.AppendUint16(extra, uint16(len(p.Additional))), p.Additional...)
	}
	f.Add(track, extra, int64(1500))
	f.Fuzz(func(t *testing.T, b, extra []byte, seek int64) {
		r, err := wavpack.NewTrackReader(&packets{rest: b, extra: extra}, 0, nil)
		if err != nil {
			return
		}
		use(t, r, max(seek, 0))
	})
}

// The packets that FuzzTrack starts from decode: they are laid out as the
// reader expects.
func TestPackets(t *testing.T) {
	file := read(t, "s16.wv")
	var track []byte
	at := blocks(file)
	for i, from := range at[:len(at)-1] {
		b := file[from:at[i+1]]
		one := append(append(bytes.Clone(b[20:24]), b[24:32]...), b[32:]...)
		track = binary.LittleEndian.AppendUint16(track, uint16(len(one)))
		track = append(track, one...)
	}
	r, err := wavpack.NewTrackReader(&packets{rest: track}, 0, nil)
	if err != nil {
		t.Fatal(err)
	}
	got, damage := raw(t, r)
	want, _ := raw(t, open(t, "testdata/s16.wv", "", false))
	if !bytes.Equal(got, want) || len(damage) != 0 {
		t.Error(len(got), len(want), damage)
	}
}
