package ogg

import (
	"encoding/binary"
	"slices"
	"testing"

	"git.radon.win/radon/radlib-go/v2/media"
)

func opusHead(ch byte, preSkip uint16, rate uint32) []byte {
	p := make([]byte, 19)
	copy(p, "OpusHead")
	p[8], p[9] = 1, ch
	binary.LittleEndian.PutUint16(p[10:], preSkip)
	binary.LittleEndian.PutUint32(p[12:], rate)
	return p
}

func vorbisID(ch byte, rate uint32) []byte {
	p := make([]byte, 30)
	p[0] = 1
	copy(p[1:], "vorbis")
	p[11] = ch
	binary.LittleEndian.PutUint32(p[12:], rate)
	return p
}

func flacID(rate, ch, bits uint64, minB, maxB uint16, nh uint16) []byte {
	p := make([]byte, 51)
	p[0] = 0x7f
	copy(p[1:], "FLAC")
	binary.BigEndian.PutUint16(p[7:], nh)
	copy(p[9:], "fLaC")
	si := p[17:]
	binary.BigEndian.PutUint16(si[0:], minB)
	binary.BigEndian.PutUint16(si[2:], maxB)
	binary.BigEndian.PutUint64(si[10:], rate<<44|(ch-1)<<41|(bits-1)<<36)
	return p
}

func theoraID(w, h uint16, num, den uint32) []byte {
	p := make([]byte, 42)
	p[0] = 0x80
	copy(p[1:], "theora")
	binary.BigEndian.PutUint16(p[10:], w)
	binary.BigEndian.PutUint16(p[12:], h)
	binary.BigEndian.PutUint32(p[22:], num)
	binary.BigEndian.PutUint32(p[26:], den)
	return p
}

func TestIdentify(t *testing.T) {
	tests := []struct {
		name      string
		pkt       []byte
		wantTrack bool
		codec     string
		channels  int
		rate      int
		nheaders  int
		skip      bool
	}{
		{"opus", opusHead(2, 312, 44100), true, media.CodecOpus, 2, 44100, 2, false},
		{"opus zero rate defaults", opusHead(1, 0, 0), true, media.CodecOpus, 1, 48000, 2, false},
		{"vorbis", vorbisID(2, 44100), true, media.CodecVorbis, 2, 44100, 3, false},
		{"flac", flacID(48000, 2, 16, 4096, 4096, 3), true, media.CodecFLAC, 2, 48000, 4, false},
		{"flac unknown header count", flacID(44100, 1, 24, 1, 2, 0), true, media.CodecFLAC, 1, 44100, 0, false},
		{"theora", theoraID(20, 15, 30, 1), true, media.CodecTheora, 0, 0, 3, false},
		{"short opus", []byte("OpusHead"), false, "", 0, 0, 0, true},
		{"vorbis too short", vorbisID(2, 1)[:29], false, "", 0, 0, 0, true},
		{"unknown", []byte("Speex   and more bytes"), false, "", 0, 0, 0, true},
		{"empty", nil, false, "", 0, 0, 0, true},
	}
	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			rd := &Reader{}
			s := &stream{}
			if err := rd.identify(s, tc.pkt); err != nil {
				t.Fatal(err)
			}
			if tc.skip {
				if s.codec != "skip" || !s.ready || len(rd.tracks) != 0 {
					t.Fatalf("want skipped stream, got codec=%q ready=%v tracks=%d", s.codec, s.ready, len(rd.tracks))
				}
				return
			}
			if len(rd.tracks) != 1 {
				t.Fatalf("tracks = %d, want 1", len(rd.tracks))
			}
			tr := rd.tracks[0]
			if tr.Codec != tc.codec || tr.Channels != tc.channels || tr.SampleRate != tc.rate {
				t.Errorf("track = codec %q ch %d rate %d, want %q %d %d",
					tr.Codec, tr.Channels, tr.SampleRate, tc.codec, tc.channels, tc.rate)
			}
			if s.nheaders != tc.nheaders {
				t.Errorf("nheaders = %d, want %d", s.nheaders, tc.nheaders)
			}
			if s.id != 1 || tr.ID != 1 {
				t.Errorf("ids = %d, %d, want 1", s.id, tr.ID)
			}
		})
	}
}

func TestIdentifyDetails(t *testing.T) {
	rd := &Reader{}
	s := &stream{}
	_ = rd.identify(s, opusHead(2, 312, 44100))
	if s.preSkip != 312 || rd.tracks[0].CodecDelay != 312 || s.rate != 48000 {
		t.Errorf("opus preSkip=%d delay=%d rate=%d", s.preSkip, rd.tracks[0].CodecDelay, s.rate)
	}
	rd = &Reader{}
	s = &stream{}
	_ = rd.identify(s, flacID(48000, 2, 16, 4096, 4096, 3))
	if s.flacBlock != 4096 || rd.tracks[0].PCM.BitsPerSample != 16 {
		t.Errorf("flac block=%d bits=%d", s.flacBlock, rd.tracks[0].PCM.BitsPerSample)
	}
	rd = &Reader{}
	s = &stream{}
	_ = rd.identify(s, flacID(48000, 2, 16, 16, 4096, 3))
	if s.flacBlock != 0 {
		t.Errorf("variable block size: flacBlock = %d, want 0", s.flacBlock)
	}
	rd = &Reader{}
	s = &stream{}
	_ = rd.identify(s, theoraID(20, 15, 30, 1))
	tr := rd.tracks[0]
	if tr.Width != 320 || tr.Height != 240 || tr.FrameRate != 30 {
		t.Errorf("theora = %dx%d @%v", tr.Width, tr.Height, tr.FrameRate)
	}
}

func vorbisCommentBlock(magic string, vendor string, comments ...string) []byte {
	b := []byte(magic)
	b = binary.LittleEndian.AppendUint32(b, uint32(len(vendor)))
	b = append(b, vendor...)
	b = binary.LittleEndian.AppendUint32(b, uint32(len(comments)))
	for _, c := range comments {
		b = binary.LittleEndian.AppendUint32(b, uint32(len(c)))
		b = append(b, c...)
	}
	return b
}

func TestComments(t *testing.T) {
	opus := vorbisCommentBlock("OpusTags", "v", "TITLE=a", "ARTIST=b")
	vorb := vorbisCommentBlock("\x03vorbis", "vendor", "X=y")
	trunc := vorbisCommentBlock("OpusTags", "v", "TITLE=a")
	trunc = trunc[:len(trunc)-2]
	tests := []struct {
		name  string
		codec string
		hdr   []byte
		want  []string
	}{
		{"opus", media.CodecOpus, opus, []string{"TITLE=a", "ARTIST=b"}},
		{"vorbis", media.CodecVorbis, vorb, []string{"X=y"}},
		{"opus truncated comment", media.CodecOpus, trunc, nil},
		{"wrong magic", media.CodecOpus, vorb, nil},
		{"too short", media.CodecOpus, []byte("OpusTags"), nil},
		{"flac unsupported", media.CodecFLAC, opus, nil},
		{"empty", media.CodecVorbis, nil, nil},
	}
	for _, tc := range tests {
		got := Comments(media.Track{Codec: tc.codec}, tc.hdr)
		if !slices.Equal(got, tc.want) {
			t.Errorf("%s: Comments = %q, want %q", tc.name, got, tc.want)
		}
	}
}

func TestPacketSamplesNoDecoder(t *testing.T) {
	tests := []struct {
		name string
		s    stream
		want int64
	}{
		{"vorbis without headers", stream{codec: media.CodecVorbis}, -1},
		{"theora is one frame", stream{codec: media.CodecTheora}, 1},
		{"unknown", stream{codec: "skip"}, -1},
	}
	for _, tc := range tests {
		if got := tc.s.packetSamples([]byte{1, 2, 3}); got != tc.want {
			t.Errorf("%s: packetSamples = %d, want %d", tc.name, got, tc.want)
		}
	}
}
