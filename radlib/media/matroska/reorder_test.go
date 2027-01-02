package matroska

import (
	"bytes"
	"encoding/binary"
	"fmt"
	"io"
	"slices"
	"testing"

	"git.radon.win/radon/radgo/radlib/media"
)

// picture is a packet of MPEG-4 with one picture of a kind: I, P or B.
func picture(kind byte) []byte {
	return []byte{0, 0, 1, 0xb6, map[byte]byte{'I': 0x10, 'P': 0x50, 'B': 0x90}[kind], 1}
}

type shown struct {
	kind byte // 'a' for a packet of the sound
	ms   int64
}

// retimed writes the packets to a file of an MPEG-4 track and a sound, and
// returns them as they are read again.
func retimed(t *testing.T, flush bool, in []media.Packet) []string {
	t.Helper()
	var b bytes.Buffer
	w := NewWriter(&b)
	for _, tr := range []media.Track{{Codec: media.CodecMPEG4, Width: 16, Height: 16}, {Codec: media.CodecMP3, SampleRate: 44100, Channels: 2}} {
		tr.Timescale = 1000
		if _, err := w.AddTrack(tr); err != nil {
			t.Fatal(err)
		}
	}
	data := []byte(nil)
	for _, p := range in {
		// The Writer may not keep the program's buffer.
		data = append(data[:0], p.Data...)
		p.Data = data
		if err := w.WritePacket(p); err != nil {
			t.Fatal(err)
		}
		if flush {
			if err := w.Flush(); err != nil {
				t.Fatal(err)
			}
		}
	}
	if err := w.Close(); err != nil {
		t.Fatal(err)
	}
	r, err := NewReader(bytes.NewReader(b.Bytes()))
	if err != nil {
		t.Fatal(err)
	}
	var out []string
	for {
		p, err := r.ReadPacket()
		if err == io.EOF {
			return out
		}
		if err != nil {
			t.Fatal(err)
		}
		kind := "a"
		if p.Track == 1 {
			kind = map[byte]string{0x10: "I", 0x50: "P", 0x90: "B"}[p.Data[4]]
		}
		out = append(out, fmt.Sprint(kind, media.ToDuration(p.PTS, r.Tracks()[p.Track-1].Timescale).Milliseconds()))
	}
}

// packets makes those of kinds, one every 40 ms unless a time is given.
func packets(kinds string, times ...int64) []media.Packet {
	var out []media.Packet
	video := 0
	for _, k := range []byte(kinds) {
		p := media.Packet{Track: 1, PTS: int64(video) * 40, Key: k == 'I', Data: picture(k)}
		if k == 'a' {
			p.Track, p.PTS, p.Data = 2, int64(max(video-1, 0))*40, []byte{0xff, 0xfb}
		} else {
			if len(times) > 0 {
				p.PTS = times[video]
			}
			video++
		}
		p.DTS = p.PTS
		out = append(out, p)
	}
	return out
}

func TestMPEG4Times(t *testing.T) {
	packed := packets("IPBP")
	packed[1].Data = append(picture('P'), picture('B')...)
	for _, c := range []struct {
		name  string
		flush bool
		in    []media.Packet
		want  []string
	}{
		{"in the order of decoding", false, packets("IaPaBaBPBa"), []string{"I0", "a0", "P120", "a40", "B40", "a80", "B80", "P200", "B160", "a200"}},
		{"with a Flush after each", true, packets("IPBBPB"), []string{"I0", "P120", "B40", "B80", "P200", "B160"}},
		{"in the order of showing", false, packets("IPBBaPB", 0, 120, 40, 80, 240, 160), []string{"I0", "P120", "B40", "B80", "a120", "P240", "B160"}},
		{"without B pictures", false, packets("IaPPaI"), []string{"I0", "a0", "P40", "P80", "a80", "I120"}},
		{"packed", false, packed, []string{"I0", "P40", "B80", "P120"}},
		{"a B picture first", false, packets("BIP"), []string{"B0", "I40", "P80"}},
	} {
		got := retimed(t, c.flush, c.in)
		if !slices.Equal(got, c.want) {
			t.Errorf("%s: %v, want %v", c.name, got, c.want)
		}
	}
}

// What the Writer holds for a picture is bounded.
func TestMPEG4HeldBound(t *testing.T) {
	var b bytes.Buffer
	w := NewWriter(&b)
	w.AddTrack(media.Track{Codec: media.CodecMPEG4, Width: 16, Height: 16, Timescale: 1000})
	w.AddTrack(media.Track{Codec: media.CodecMP3, SampleRate: 44100, Channels: 2, Timescale: 1000})
	if err := w.WritePacket(media.Packet{Track: 1, Key: true, Data: picture('I')}); err != nil {
		t.Fatal(err)
	}
	for i := range 10 * maxHeld {
		if err := w.WritePacket(media.Packet{Track: 2, PTS: int64(i), Data: []byte{0xff}}); err != nil {
			t.Fatal(err)
		}
		if len(w.held) > maxHeld {
			t.Fatalf("%d packets held", len(w.held))
		}
	}
}

// A file from an AVI one is written again with the times of showing.
func TestMPEG4FromVFW(t *testing.T) {
	header := make([]byte, 40)
	binary.LittleEndian.PutUint32(header, 40)
	copy(header[16:], "XVID")
	var blocks []testBlock
	for i, k := range []byte("IPBBP") {
		blocks = append(blocks, testBlock{track: 1, rel: int16(40 * i), data: picture(k)})
	}
	r, err := NewReader(bytes.NewReader(buildMKV([]testTrack{{num: 1, codec: "V_MS/VFW/FOURCC", private: header}}, blocks)))
	if err != nil {
		t.Fatal(err)
	}
	var in []media.Packet
	for {
		p, err := r.ReadPacket()
		if err != nil {
			break
		}
		in = append(in, p)
	}
	if got, want := retimed(t, false, in), []string{"I0", "P120", "B40", "B80", "P160"}; !slices.Equal(got, want) {
		t.Errorf("%v, want %v", got, want)
	}
}

// A WavPack track has media's name for the codec, and is written back under
// Matroska's.
func TestWavPackName(t *testing.T) {
	var b bytes.Buffer
	w := NewWriter(&b)
	if _, err := w.AddTrack(media.Track{Codec: media.CodecWavPack, SampleRate: 8000, Channels: 2, CodecPrivate: []byte{0x10, 4}}); err != nil {
		t.Fatal(err)
	}
	if err := w.Close(); err != nil {
		t.Fatal(err)
	}
	r, err := NewReader(bytes.NewReader(b.Bytes()))
	if err != nil {
		t.Fatal(err)
	}
	if got := r.Tracks()[0].Codec; got != media.CodecWavPack || !bytes.Contains(b.Bytes(), []byte("A_WAVPACK4")) {
		t.Errorf("codec %q", got)
	}
}
