package audio_test

import (
	"bytes"
	"encoding/binary"
	"errors"
	"io"
	"os"
	"slices"
	"testing"

	"git.radon.win/radon/radgo/radlib/media"
	"git.radon.win/radon/radgo/radlib/media/aac"
	"git.radon.win/radon/radgo/radlib/media/ac3"
	"git.radon.win/radon/radgo/radlib/media/aiff"
	"git.radon.win/radon/radgo/radlib/media/alac"
	"git.radon.win/radon/radgo/radlib/media/audio"
	"git.radon.win/radon/radgo/radlib/media/caf"
	"git.radon.win/radon/radgo/radlib/media/flac"
	"git.radon.win/radon/radgo/radlib/media/matroska"
	"git.radon.win/radon/radgo/radlib/media/mp3"
	"git.radon.win/radon/radgo/radlib/media/ogg"
	"git.radon.win/radon/radgo/radlib/media/opus"
	"git.radon.win/radon/radgo/radlib/media/speex"
	"git.radon.win/radon/radgo/radlib/media/vorbis"
	"git.radon.win/radon/radgo/radlib/media/wav"
	"git.radon.win/radon/radgo/radlib/media/wavpack"
)

// decoders are the packages that have a Decoder, each with a file.
var decoders = []struct {
	name string
	file func(t *testing.T) []byte
	open func(io.Reader) (audio.Decoder, error)
}{
	{"wav", wavFile, func(r io.Reader) (audio.Decoder, error) { return wav.NewReader(r, nil) }},
	{"aiff", testdata("../aiff/testdata/s16.aiff"), func(r io.Reader) (audio.Decoder, error) { return aiff.NewReader(r, nil) }},
	{"aac", testdata("../aac/testdata/lc.m4a"), func(r io.Reader) (audio.Decoder, error) { return aac.NewReader(r, nil) }},
	{"he-aac", testdata("../aac/testdata/he.m4a"), func(r io.Reader) (audio.Decoder, error) { return aac.NewReader(r, nil) }},
	{"adts", testdata("../aac/testdata/surround.aac"), func(r io.Reader) (audio.Decoder, error) { return aac.NewReader(r, nil) }},
	{"ac3", testdata("../ac3/testdata/surround.ac3"), func(r io.Reader) (audio.Decoder, error) { return ac3.NewReader(r, nil) }},
	{"eac3", testdata("../ac3/testdata/surround.mp4"), func(r io.Reader) (audio.Decoder, error) { return ac3.NewReader(r, nil) }},
	{"alac", testdata("../alac/testdata/stereo.m4a"), func(r io.Reader) (audio.Decoder, error) { return alac.NewReader(r, nil) }},
	{"flac", testdata("../flac/testdata/tool.flac"), func(r io.Reader) (audio.Decoder, error) { return flac.NewReader(r, nil) }},
	{"mp3", testdata("../mp3/testdata/stereo.mp3"), func(r io.Reader) (audio.Decoder, error) { return mp3.NewReader(r, nil) }},
	{"mp2", testdata("../mp3/testdata/layer2.mp2"), func(r io.Reader) (audio.Decoder, error) { return mp3.NewReader(r, nil) }},
	{"vorbis", smallPages("../vorbis/testdata/stereo.ogg"), func(r io.Reader) (audio.Decoder, error) { return vorbis.NewReader(r, nil) }},
	{"opus", smallPages("../opus/testdata/a.opus"), func(r io.Reader) (audio.Decoder, error) { return opus.NewReader(r, nil) }},
	{"speex", longSpeex, func(r io.Reader) (audio.Decoder, error) { return speex.NewReader(r, nil) }},
	{"caf track", testdata("../caf/testdata/s16.caf"), func(r io.Reader) (audio.Decoder, error) {
		// Small packets, so that half of this short file holds some.
		d, err := caf.NewReaderOptions(r, &caf.ReaderOptions{MaxPacket: 2048})
		if err != nil {
			return nil, err
		}
		return wav.NewTrackReader(d, 0, nil)
	}},
	{"wavpack", testdata("../wavpack/testdata/s16.wv"), func(r io.Reader) (audio.Decoder, error) { return wavpack.NewReader(r, nil) }},
	{"wavpack track", wavpackMatroska, func(r io.Reader) (audio.Decoder, error) {
		d, err := matroska.NewReader(r)
		if err != nil {
			return nil, err
		}
		return wavpack.NewTrackReader(d, 0, nil)
	}},
	{"matroska track", matroskaFile, func(r io.Reader) (audio.Decoder, error) {
		d, err := matroska.NewReader(r)
		if err != nil {
			return nil, err
		}
		return wav.NewTrackReader(d, 0, nil)
	}},
}

func testdata(path string) func(t *testing.T) []byte {
	return func(t *testing.T) []byte {
		t.Helper()
		b, err := os.ReadFile(path)
		if err != nil {
			t.Fatal(err)
		}
		return b
	}
}

// smallPages gives an Ogg file with a page for every packet. The test files
// have one page of sound, which is lost as a whole when it is cut.
func smallPages(path string) func(t *testing.T) []byte {
	return func(t *testing.T) []byte {
		t.Helper()
		r, err := ogg.NewReader(bytes.NewReader(testdata(path)(t)))
		if err != nil {
			t.Fatal(err)
		}
		var b bytes.Buffer
		w := ogg.NewWriter(&b)
		w.PageSize = 1
		id, err := w.AddTrack(r.Tracks()[0])
		if err != nil {
			t.Fatal(err)
		}
		for {
			p, err := r.ReadPacket()
			if err == io.EOF {
				break
			}
			if err != nil {
				t.Fatal(err)
			}
			p.Track = id
			if err := w.WritePacket(p); err != nil {
				t.Fatal(err)
			}
		}
		if err := w.Close(); err != nil {
			t.Fatal(err)
		}
		return b.Bytes()
	}
}

func wavFile(t *testing.T) []byte {
	t.Helper()
	var b bytes.Buffer
	w, err := wav.NewWriter(&b, audio.Format{SampleRate: 8000, Channels: 2, BitsPerSample: 16}, &wav.WriterOptions{Frames: 20000})
	if err != nil {
		t.Fatal(err)
	}
	pcm := make([]int32, 40000)
	for i := range pcm {
		pcm[i] = int32(i*7919%65536 - 32768)
	}
	if err := w.WriteInt32(pcm); err != nil {
		t.Fatal(err)
	}
	if err := w.Close(); err != nil {
		t.Fatal(err)
	}
	return b.Bytes()
}

// matroskaFile makes a file with a track of uncompressed sound, long enough
// that it is not all in the buffer of its reader.
func matroskaFile(t *testing.T) []byte {
	t.Helper()
	f, err := os.CreateTemp(t.TempDir(), "*.mka")
	if err != nil {
		t.Fatal(err)
	}
	defer f.Close()
	w := matroska.NewWriter(f)
	track, err := w.AddTrack(media.Track{Kind: media.KindAudio, Codec: media.CodecPCM, SampleRate: 8000, Channels: 2,
		Timescale: 8000, PCM: media.PCMFormat{BitsPerSample: 16}})
	if err != nil {
		t.Fatal(err)
	}
	const packet = 800
	for i := range 200 {
		data := make([]byte, 4*packet)
		for j := range data {
			data[j] = byte((i*len(data) + j) * 7919 >> 3)
		}
		if err := w.WritePacket(media.Packet{Track: track, PTS: int64(i * packet), DTS: int64(i * packet), Duration: packet, Key: true, Data: data}); err != nil {
			t.Fatal(err)
		}
	}
	if err := w.Close(); err != nil {
		t.Fatal(err)
	}
	b, err := os.ReadFile(f.Name())
	if err != nil {
		t.Fatal(err)
	}
	return b
}

// longSpeex makes an Ogg Speex file of several times the sound of a short
// one, since the readers of Ogg buffer more than half of that.
func longSpeex(t *testing.T) []byte {
	const times, packet, lookahead = 8, 320, 143
	file := testdata("../speex/testdata/ffmpeg.spx")(t)
	var headers, sound []*ogg.Page
	r := ogg.NewPageReader(bytes.NewReader(file))
	for {
		p, err := r.ReadPage()
		if err == io.EOF {
			break
		}
		if err != nil {
			t.Fatal(err)
		}
		c := *p
		c.Segments, c.Data = slices.Clone(p.Segments), slices.Clone(p.Data)
		if c.Sequence < 2 {
			headers = append(headers, &c)
		} else {
			sound = append(sound, &c)
		}
	}
	var b bytes.Buffer
	w := ogg.NewPageWriter(&b)
	write := func(p *ogg.Page) {
		if err := w.WritePage(p); err != nil {
			t.Fatal(err)
		}
	}
	for _, p := range headers {
		write(p)
	}
	packets, sequence := 0, uint32(len(headers))
	for i := range times * len(sound) {
		p := *sound[i%len(sound)]
		parts, _ := p.Packets()
		packets += len(parts)
		p.Flags &^= ogg.FlagEOS
		if i == times*len(sound)-1 {
			p.Flags |= ogg.FlagEOS
		}
		p.Granule, p.Sequence = int64(packets*packet-lookahead), sequence
		sequence++
		write(&p)
	}
	return b.Bytes()
}

// wavpackMatroska puts the blocks of a WavPack file into a Matroska file, as
// that holds them, several times over: long enough that it is not all in the
// buffer of its reader.
func wavpackMatroska(t *testing.T) []byte {
	t.Helper()
	wv := testdata("../wavpack/testdata/s16.wv")(t)
	var packets [][]byte
	for len(wv) >= 32 {
		size := int(binary.LittleEndian.Uint32(wv[4:])) + 8
		if binary.LittleEndian.Uint32(wv[20:]) != 0 { // it has sound
			// The frames, the flags, the checksum and the parts.
			packets = append(packets, slices.Concat(wv[20:24], wv[24:32], wv[32:size]))
		}
		wv = wv[size:]
	}
	packets = packets[:len(packets)-1] // the last one is shorter

	f, err := os.CreateTemp(t.TempDir(), "*.mka")
	if err != nil {
		t.Fatal(err)
	}
	defer f.Close()
	w := matroska.NewWriter(f)
	track, err := w.AddTrack(media.Track{Kind: media.KindAudio, Codec: "A_WAVPACK4", CodecPrivate: []byte{0x10, 4},
		SampleRate: 8000, Channels: 2, Timescale: 8000})
	if err != nil {
		t.Fatal(err)
	}
	const frames = 512
	for i := range 10 * len(packets) {
		p := media.Packet{Track: track, PTS: int64(i * frames), DTS: int64(i * frames), Duration: frames, Key: true, Data: packets[i%len(packets)]}
		if err := w.WritePacket(p); err != nil {
			t.Fatal(err)
		}
	}
	if err := w.Close(); err != nil {
		t.Fatal(err)
	}
	b, err := os.ReadFile(f.Name())
	if err != nil {
		t.Fatal(err)
	}
	return b
}

// drain reads d to its end and returns the samples, how often damage was
// reported, and the error that ended it, nil for io.EOF. It checks what
// Source says about errors.
func drain(t *testing.T, d audio.Source) (pcm []float32, damaged int, err error) {
	t.Helper()
	ch := d.Format().Channels
	buf := make([]float32, 700*ch+ch-1)
	for {
		n, err := d.ReadFloat32(buf)
		if n%ch != 0 || err != nil && n != 0 || err == nil && n == 0 {
			t.Fatalf("a read gave %d samples and %v", n, err)
		}
		pcm = append(pcm, buf[:n]...)
		if errors.Is(err, audio.ErrDamaged) {
			if damaged++; damaged > 10000 {
				t.Fatal("damage without end")
			}
			continue
		}
		if err != nil {
			if _, again := d.ReadFloat32(buf); again == nil || again.Error() != err.Error() {
				t.Errorf("after %v the next read gave %v", err, again)
			}
			if err == io.EOF {
				err = nil
			}
			return pcm, damaged, err
		}
	}
}

// onlyReader hides Seek.
type onlyReader struct{ io.Reader }

// TestDecodersAlike checks that the decoders do the same in the situations
// that a player meets, as Source and Decoder say.
func TestDecodersAlike(t *testing.T) {
	for _, dc := range decoders {
		t.Run(dc.name, func(t *testing.T) {
			file := dc.file(t)
			open := func(r io.Reader) audio.Decoder {
				t.Helper()
				d, err := dc.open(r)
				if err != nil {
					t.Fatal(err)
				}
				return d
			}
			d := open(bytes.NewReader(file))
			ch := d.Format().Channels
			want, damaged, err := drain(t, d)
			if damaged > 0 || err != nil || d.Length() != int64(len(want)/ch) {
				t.Fatalf("damaged %d, %v, length %d for %d frames", damaged, err, d.Length(), len(want)/ch)
			}
			frames := int64(len(want) / ch)
			buf := make([]float32, ch)

			// Past the end is the end, and there is a way back.
			for _, past := range []int64{frames, frames + 1, 1 << 40, 1<<63 - 1} {
				if err := d.SeekFrame(past); err != nil {
					t.Fatalf("SeekFrame(%d): %v", past, err)
				}
				if _, err := d.ReadFloat32(buf); err != io.EOF {
					t.Errorf("a read at %d gave %v", past, err)
				}
			}
			if err := d.SeekFrame(0); err != nil {
				t.Fatal(err)
			}
			if got, _, _ := drain(t, d); !slices.Equal(got, want) {
				t.Error("other samples after a way back from the end")
			}

			// A negative frame changes nothing, nor does a buffer that is
			// too small.
			d = open(bytes.NewReader(file))
			audio.ReadFull(d, buf)
			if err := d.SeekFrame(-1); err == nil || errors.Is(err, audio.ErrNotSeekable) {
				t.Errorf("SeekFrame(-1): %v", err)
			}
			if _, err := d.ReadFloat32(buf[:ch-1]); err != io.ErrShortBuffer {
				t.Errorf("a small buffer: %v", err)
			}
			if got, _, err := drain(t, d); err != nil || !slices.Equal(got, want[ch:]) {
				t.Errorf("other samples after a refused seek, %v", err)
			}

			// The file can begin anywhere in the input.
			in := bytes.NewReader(append(make([]byte, 1000), file...))
			in.Seek(1000, io.SeekStart)
			d = open(in)
			if err := d.SeekFrame(1); err != nil || d.Length() != frames {
				t.Errorf("behind other data: %v, length %d", err, d.Length())
			}
			if err := d.SeekFrame(0); err != nil {
				t.Error(err)
			}
			if got, _, err := drain(t, d); err != nil || !slices.Equal(got, want) {
				t.Errorf("other samples behind other data, %v", err)
			}

			// Without Seek.
			d = open(onlyReader{bytes.NewReader(file)})
			if n := d.Length(); n != -1 && n != frames {
				t.Errorf("without Seek the length is %d", n)
			}
			if err := d.SeekFrame(0); !errors.Is(err, audio.ErrNotSeekable) {
				t.Errorf("without Seek: %v", err)
			}
			if got, _, err := drain(t, d); err != nil || !slices.Equal(got, want) {
				t.Errorf("other samples without Seek, %v", err)
			}

			// An error of the input is the one that reads give, until a seek.
			broken := errors.New("broken")
			fail := &failing{bytes.NewReader(file), int64(len(file) / 2), broken}
			d = open(onlyReader{fail})
			if _, _, err := drain(t, d); !errors.Is(err, broken) {
				t.Errorf("an error of the input: %v", err)
			}
			fail = &failing{bytes.NewReader(file), 1 << 40, broken}
			d = open(fail)
			fail.at = int64(len(file) / 2)
			if _, _, err := drain(t, d); !errors.Is(err, broken) {
				t.Errorf("an error of an input that can seek: %v", err)
			}
			fail.at = 1 << 40
			if err := d.SeekFrame(0); err != nil {
				t.Errorf("SeekFrame(0) after an error of the input: %v", err)
			} else if got, _, err := drain(t, d); err != nil || !slices.Equal(got, want) {
				t.Errorf("other samples after an error of the input, %v", err)
			}

			// A file that was cut off ends, a little early.
			for _, r := range []io.Reader{bytes.NewReader(file[:len(file)/2]), onlyReader{bytes.NewReader(file[:len(file)/2])}} {
				got, damaged, err := drain(t, open(r))
				if err != nil || damaged > 1 || len(got) < len(want)/4 || len(got) > len(want)*3/4 {
					t.Errorf("half a file: %d of %d samples, damaged %d, %v", len(got), len(want), damaged, err)
				}
			}
		})
	}
}

// TestErrorsAlike checks that what a decoder refuses can be told without
// its package.
func TestErrorsAlike(t *testing.T) {
	for _, err := range []error{aac.ErrUnsupported, ac3.ErrUnsupported, aiff.ErrUnsupported, alac.ErrUnsupported, wav.ErrUnsupported, flac.ErrUnsupported, mp3.ErrUnsupported, vorbis.ErrUnsupported, opus.ErrUnsupported} {
		if !errors.Is(err, media.ErrUnsupported) || !errors.Is(err, errors.ErrUnsupported) {
			t.Errorf("%v does not match media.ErrUnsupported and errors.ErrUnsupported", err)
		}
	}
	for _, err := range []error{aac.ErrTooLarge, ac3.ErrTooLarge, aiff.ErrTooLarge, alac.ErrTooLarge, wav.ErrTooLarge, flac.ErrTooLarge, vorbis.ErrTooLarge, opus.ErrTooLarge} {
		if !errors.Is(err, media.ErrTooLarge) {
			t.Errorf("%v does not match media.ErrTooLarge", err)
		}
	}
	formats := map[string]error{"aac": aac.ErrFormat, "he-aac": aac.ErrFormat, "adts": aac.ErrFormat, "ac3": ac3.ErrFormat, "eac3": ac3.ErrFormat, "aiff": aiff.ErrFormat, "alac": alac.ErrFormat, "wav": wav.ErrFormat, "flac": flac.ErrFormat, "mp3": mp3.ErrFormat, "mp2": mp3.ErrFormat, "vorbis": vorbis.ErrFormat, "opus": opus.ErrFormat, "speex": speex.ErrFormat}
	for _, dc := range decoders {
		if formats[dc.name] == nil {
			continue // a container, whose package refuses the input
		}
		for _, input := range []string{"", "not a sound file, only some text"} {
			if _, err := dc.open(bytes.NewReader([]byte(input))); !errors.Is(err, formats[dc.name]) {
				t.Errorf("%s: %q gives %v", dc.name, input, err)
			}
		}
	}
}

// failing gives err for reads from the offset at on.
type failing struct {
	*bytes.Reader
	at  int64
	err error
}

func (f *failing) Read(p []byte) (int, error) {
	pos, _ := f.Reader.Seek(0, io.SeekCurrent)
	if pos >= f.at {
		return 0, f.err
	}
	return f.Reader.Read(p[:min(int64(len(p)), f.at-pos)])
}
