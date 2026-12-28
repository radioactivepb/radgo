package h265

import (
	"encoding/binary"
	"testing"

	"git.radon.win/radon/radgo/radlib/media"
)

// joined puts NAL units together as a sample with four byte lengths.
func joined(nals [][]byte) []byte {
	var out []byte
	for _, n := range nals {
		out = append(binary.BigEndian.AppendUint32(out, uint32(len(n))), n...)
	}
	return out
}

func seeds(f *testing.F) [][][]byte {
	out := [][][]byte{append(headerSets(), synthSlices()...), sccSets(false), sccSets(true)}
	for _, b := range behaviours {
		s := bufferSets(b.size, b.reorder, b.latency)
		for _, fr := range b.frames {
			s = append(s, fr.nal())
		}
		out = append(out, s)
	}
	for _, name := range []string{"opengop", "slices", "lists", "field", "weighted", "r444", "main10"} {
		out = append(out, allNALs(f, "testdata/"+name+".mp4"))
	}
	return out
}

// FuzzDecode gives the decoder hostile packets and holds it to the rules of
// Picture.
func FuzzDecode(f *testing.F) {
	for _, s := range seeds(f) {
		f.Add(byteStream(s...), false)
		f.Add(joined(s), true)
	}
	f.Fuzz(func(t *testing.T, data []byte, lengths bool) {
		var config []byte
		if lengths {
			config = make([]byte, 23)
			config[0], config[21] = 1, 3
		}
		d, err := NewDecoder(config)
		if err != nil {
			t.Fatal(err)
		}
		c := &caller{t: t}
		for range 2 { // twice, for what the state of the first brings
			pics, _ := d.Decode(media.Packet{Data: data})
			for _, p := range pics {
				if _, _, err := p.PPS.Tiles(p.SPS); err != nil {
					t.Fatal(err)
				}
				if x, y, w, h := p.SPS.Crop(); w <= 0 || h <= 0 || x < 0 || y < 0 {
					t.Fatal("crop", x, y, w, h)
				}
				c.picture(p)
			}
		}
		c.take(d.Drain())
	})
}

// FuzzParameterSets reads hostile parameter sets and hvcC boxes.
func FuzzParameterSets(f *testing.F) {
	for _, s := range seeds(f) {
		for _, n := range s {
			if t, _, _, ok := nalHeader(n); ok && t >= VPSNUT && t <= PPSNUT {
				f.Add(n)
			}
		}
	}
	for _, name := range []string{"opengop", "main10", "r444"} {
		track, _ := readClip(f, "testdata/"+name+".mp4")
		f.Add(track.CodecPrivate)
	}
	sps, err := ParseSPS(synthSPS())
	if err != nil {
		f.Fatal(err)
	}
	f.Fuzz(func(t *testing.T, b []byte) {
		ParseVPS(b)
		if s, err := ParseSPS(b); err == nil {
			s.Crop()
			s.SizeInCtbs()
		}
		if p, err := ParsePPS(b); err == nil {
			p.Tiles(sps)
		}
		ReorderDepth(b)
		NewDecoder(b)
	})
}

// FuzzSliceHeader reads hostile slice headers with good parameter sets.
func FuzzSliceHeader(f *testing.F) {
	for _, s := range seeds(f) {
		var sets [][]byte
		for _, n := range s {
			t, _, _, ok := nalHeader(n)
			if ok && t.slice() {
				f.Add(joined(sets), n)
			} else if ok && t >= VPSNUT && t <= PPSNUT {
				sets = append(sets, n)
			}
		}
	}
	f.Fuzz(func(t *testing.T, sets, slice []byte) {
		d := &Decoder{lengthSize: 4}
		d.Decode(media.Packet{Data: sets})
		if h, err := ParseSliceHeader(slice, d.Sets(), nil); err == nil {
			ParseSliceHeader(slice, d.Sets(), h)
		}
	})
}
