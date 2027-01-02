package player

import (
	"bytes"
	"errors"
	"fmt"
	"io"

	"git.radon.win/radon/radgo/radlib/media"
	"git.radon.win/radon/radgo/radlib/media/aac"
	"git.radon.win/radon/radgo/radlib/media/ac3"
	"git.radon.win/radon/radgo/radlib/media/aiff"
	"git.radon.win/radon/radgo/radlib/media/alac"
	"git.radon.win/radon/radgo/radlib/media/audio"
	"git.radon.win/radon/radgo/radlib/media/caf"
	"git.radon.win/radon/radgo/radlib/media/demux"
	"git.radon.win/radon/radgo/radlib/media/flac"
	"git.radon.win/radon/radgo/radlib/media/mp3"
	"git.radon.win/radon/radgo/radlib/media/opus"
	"git.radon.win/radon/radgo/radlib/media/speex"
	"git.radon.win/radon/radgo/radlib/media/vorbis"
	"git.radon.win/radon/radgo/radlib/media/wav"
	"git.radon.win/radon/radgo/radlib/media/wavpack"
)

// This file has all that depends on the formats: a new container or codec is
// a line here.

// headSize is how much of a file's start tells its format.
const headSize = 2048

// openContainer returns the demuxer for a file that begins with head, or nil,
// with r untouched, if it isn't a container that can hold video.
func openContainer(head []byte, r io.Reader) (media.Demuxer, error) {
	// The first pages of an Ogg file name all of its streams.
	if bytes.HasPrefix(head, []byte("OggS")) && !bytes.Contains(head, []byte("\x80theora")) {
		return nil, nil // sound, whose decoders read it
	}
	// The head alone can't be opened, but tells whether it is worth a try.
	if _, err := demux.Open(bytes.NewReader(head)); errors.Is(err, demux.ErrUnknown) {
		return nil, nil
	}
	d, err := demux.Open(r)
	if err != nil {
		return nil, err
	}
	return d, nil
}

func decoder[T audio.Decoder](d T, err error) (audio.Decoder, error) {
	if err != nil {
		return nil, err
	}
	return d, nil
}

// openSoundFile returns the decoder for a file that has sound only.
func openSoundFile(head []byte, r io.Reader) (audio.Decoder, error) {
	has := func(at int, s string) bool { return len(head) >= at+len(s) && string(head[at:at+len(s)]) == s }
	switch {
	case has(0, "fLaC"):
		return decoder(flac.NewReader(r, nil))
	case has(0, "RIFF"), has(0, "RF64"), has(0, "RIFX"):
		return decoder(wav.NewReader(r, nil))
	case has(0, "FORM"):
		return decoder(aiff.NewReader(r, nil))
	case has(0, "wvpk"):
		return decoder(wavpack.NewReader(r, nil))
	case has(0, "OggS"):
		// The first page names the codec.
		for _, c := range []struct {
			mark string
			open func() (audio.Decoder, error)
		}{
			{"OpusHead", func() (audio.Decoder, error) { return decoder(opus.NewReader(r, nil)) }},
			{"\x01vorbis", func() (audio.Decoder, error) { return decoder(vorbis.NewReader(r, nil)) }},
			{"\x7fFLAC", func() (audio.Decoder, error) { return decoder(flac.NewReader(r, nil)) }},
			{"Speex   ", func() (audio.Decoder, error) { return decoder(speex.NewReader(r, nil)) }},
		} {
			if has(28, c.mark) {
				return c.open()
			}
		}
		return nil, fmt.Errorf("%w: this Ogg file", ErrUnsupported)
	case has(0, "caff"):
		d, err := caf.NewReader(r)
		if err != nil {
			return nil, err
		}
		for _, t := range d.Tracks() {
			return openSoundTrack(d, t)
		}
		return nil, fmt.Errorf("%w: a CAF file without a track", ErrUnsupported)
	}
	if len(head) >= 2 && head[0] == 0xff && head[1]&0xf6 == 0xf0 { // MP3 never has these bits so
		return decoder(aac.NewReader(r, nil))
	}
	if has(0, "\x0b\x77") {
		return decoder(ac3.NewReader(r, nil))
	}
	// MP3 has no mark of its own, so it comes last.
	d, err := decoder(mp3.NewReader(r, nil))
	if errors.Is(err, mp3.ErrFormat) {
		return nil, fmt.Errorf("%w: this kind of file", ErrUnsupported)
	}
	return d, err
}

func wavpackTrack(d media.Demuxer, id int) (audio.Decoder, error) {
	return decoder(wavpack.NewTrackReader(d, id, nil))
}

// soundTracks has the decoder of each codec that a sound track can have.
var soundTracks = map[string]func(d media.Demuxer, id int) (audio.Decoder, error){
	media.CodecOpus: func(d media.Demuxer, id int) (audio.Decoder, error) { return decoder(opus.NewTrackReader(d, id, nil)) },
	media.CodecVorbis: func(d media.Demuxer, id int) (audio.Decoder, error) {
		return decoder(vorbis.NewTrackReader(d, id, nil))
	},
	media.CodecFLAC: func(d media.Demuxer, id int) (audio.Decoder, error) { return decoder(flac.NewTrackReader(d, id, nil)) },
	media.CodecMP3:  mpegTrack,
	"mp2":           mpegTrack,
	"mp1":           mpegTrack,
	"A_MPEG/L2":     mpegTrack,
	"A_MPEG/L1":     mpegTrack,
	media.CodecALAC: func(d media.Demuxer, id int) (audio.Decoder, error) { return decoder(alac.NewTrackReader(d, id, nil)) },
	media.CodecAAC:  func(d media.Demuxer, id int) (audio.Decoder, error) { return decoder(aac.NewTrackReader(d, id, nil)) },
	media.CodecAC3:  func(d media.Demuxer, id int) (audio.Decoder, error) { return decoder(ac3.NewTrackReader(d, id, nil)) },
	media.CodecEAC3: func(d media.Demuxer, id int) (audio.Decoder, error) { return decoder(ac3.NewTrackReader(d, id, nil)) },
	media.CodecPCM:  waveTrack,
	// G.711 and ADPCM, by the names the containers give them.
	"alaw":        waveTrack,
	"ulaw":        waveTrack,
	"ima4":        waveTrack,
	"ms\x00\x02":  waveTrack,
	"ms\x00\x11":  waveTrack,
	"wave:0x0002": waveTrack,
	"wave:0x0011": waveTrack,
	"A_MS/ACM":    waveTrack,
	media.CodecSpeex: func(d media.Demuxer, id int) (audio.Decoder, error) {
		return decoder(speex.NewTrackReader(d, id, nil))
	},
	media.CodecWavPack: wavpackTrack,
	"A_WAVPACK4":       wavpackTrack, // as a program's own demuxer may name it
}

// waveTrack opens a track of sound that media/wav reads.
func waveTrack(d media.Demuxer, id int) (audio.Decoder, error) {
	return decoder(wav.NewTrackReader(d, id, nil))
}

// mpegTrack opens a track of any layer of MPEG audio.
func mpegTrack(d media.Demuxer, id int) (audio.Decoder, error) {
	return decoder(mp3.NewTrackReader(d, id, nil))
}

// openSoundTrack returns the decoder of a sound track of d.
func openSoundTrack(d media.Demuxer, t media.Track) (audio.Decoder, error) {
	if open := soundTracks[t.Codec]; open != nil {
		return open(d, t.ID)
	}
	switch t.Codec {
	case media.CodecDTS:
		return nil, fmt.Errorf("%w: DTS sound", ErrUnsupported)
	case "A_TRUEHD", "mlpa":
		return nil, fmt.Errorf("%w: Dolby TrueHD sound", ErrUnsupported)
	}
	return nil, fmt.Errorf("%w: sound in %q", ErrUnsupported, t.Codec)
}
