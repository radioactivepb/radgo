package avi

import (
	"bytes"
	"encoding/binary"
	"testing"

	"git.radon.win/radon/radgo/radlib/media"
)

// adpcmFile builds a file with n blocks of IMA ADPCM, a chunk each.
func adpcmFile(n int) []byte {
	const align, perBlock, rate = 1024, 1017, 44100 // two channels
	var movi, idx []byte
	at := uint32(4)
	for range n {
		c := chunk("00wb", make([]byte, align))
		movi = append(movi, c...)
		idx = append(idx, "00wb"...)
		idx = append(idx, le32(0x10, at, align)...)
		at += uint32(len(c))
	}
	strh := append([]byte("auds"), le32(0, 0, 0, 0, perBlock, rate, 0, uint32(n), align, 0, align, 0, 0)...)
	strf := binary.LittleEndian.AppendUint16(nil, 0x11)
	strf = binary.LittleEndian.AppendUint16(strf, 2)
	strf = append(strf, le32(rate, rate*align/perBlock)...)
	for _, v := range []uint16{align, 4, 2, perBlock} {
		strf = binary.LittleEndian.AppendUint16(strf, v)
	}
	hdrl := chunk("LIST", []byte("hdrl"), chunk("avih", make([]byte, 56)), chunk("LIST", []byte("strl"), chunk("strh", strh), chunk("strf", strf)))
	return chunk("RIFF", []byte("AVI "), hdrl, chunk("LIST", []byte("movi"), movi), chunk("idx1", idx))
}

// Sound whose times don't fit whole nanoseconds keeps its place to the sample,
// wherever reading begins.
func TestADPCMSamples(t *testing.T) {
	const n = 300
	rd, err := NewReader(bytes.NewReader(adpcmFile(n)))
	if err != nil {
		t.Fatal(err)
	}
	tr := rd.Tracks()[0]
	if tr.Timescale != 44100 || tr.Duration != n*1017 {
		t.Fatalf("%d ticks of 1/%d s, want %d", tr.Duration, tr.Timescale, n*1017)
	}
	for i := range int64(n) {
		if err := rd.Seek(tr.ID, media.ToDuration(i*1017+500, 44100)); err != nil {
			t.Fatal(err)
		}
		p, err := rd.ReadPacket()
		if err != nil || p.PTS != i*1017 {
			t.Fatalf("block %d begins at sample %d, want %d (%v)", i, p.PTS, i*1017, err)
		}
	}
}
