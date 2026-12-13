package matroska

import (
	"bytes"
	"errors"
	"io"
	"testing"

	"git.radon.win/radon/radlib-go/v2/media"
)

// readAllErr opens b with opt and reads every packet, returning the
// first error other than io.EOF.
func readAllErr(b []byte, opt *ReaderOptions) error {
	r, err := NewReaderOptions(bytes.NewReader(b), opt)
	if err != nil {
		return err
	}
	for {
		if _, err := r.ReadPacket(); err != nil {
			if err == io.EOF {
				return nil
			}
			return err
		}
	}
}

// TestReaderOptions (issue #147): each ReaderOptions limit is applied, its
// error matches both ErrTooLarge and media.ErrTooLarge, and nil, zero and
// negative values read the file as NewReader does.
func TestReaderOptions(t *testing.T) {
	_, small := openSmall(t)
	tracks := buildManyTracks(DefaultMaxTracks + 1)
	cues := buildManyCues(1, 50, false)
	bomb := buildMKV([]testTrack{{num: 1, codec: "S_TEXT/UTF8", encodings: compression(0, 1, 0, nil)}},
		[]testBlock{{1, 0, deflate(t, make([]byte, 1001))}})
	// MaxHeader also bounds the decoded CodecPrivate of all tracks: 3000
	// bytes that deflate to a few dozen fail the track, not NewReader.
	priv := buildMKV([]testTrack{{num: 1, codec: "S_TEXT/UTF8", private: deflate(t, make([]byte, 3000)), encodings: compression(0, 2, 0, nil)}}, nil)
	noLimits := &ReaderOptions{MaxHeader: -1, MaxPacket: -1, MaxDecoded: -1, MaxTracks: -1, MaxCues: -1}
	for _, c := range []struct {
		name     string
		b        []byte
		opt      *ReaderOptions
		tooLarge bool
	}{
		{"nil", small, nil, false},
		{"zero", small, &ReaderOptions{}, false},
		{"no limits", small, noLimits, false},
		// Compressed content with no limit: limit+1 must not overflow.
		{"no limits zlib frames", bomb, noLimits, false},
		{"no limits zlib private", priv, noLimits, false},
		{"decoded no limit", bomb, &ReaderOptions{MaxDecoded: -1}, false},
		{"header no limit", priv, &ReaderOptions{MaxHeader: -1}, false},
		{"header", small, &ReaderOptions{MaxHeader: 50}, true},
		{"packet", small, &ReaderOptions{MaxPacket: 20}, true},
		{"tracks default", tracks, nil, true},
		{"tracks raised", tracks, &ReaderOptions{MaxTracks: DefaultMaxTracks + 1}, false},
		{"tracks no limit", tracks, &ReaderOptions{MaxTracks: -1}, false},
		{"tracks lowered", buildManyTracks(3), &ReaderOptions{MaxTracks: 2}, true},
		{"cues", cues, &ReaderOptions{MaxCues: 49}, true},
		{"cues ok", cues, &ReaderOptions{MaxCues: 50}, false},
		{"decoded", bomb, &ReaderOptions{MaxDecoded: 1000}, true},
		{"decoded ok", bomb, &ReaderOptions{MaxDecoded: 1001}, false},
	} {
		err := readAllErr(c.b, c.opt)
		if !c.tooLarge {
			if err != nil {
				t.Errorf("%s: %v", c.name, err)
			}
			continue
		}
		if !errors.Is(err, ErrTooLarge) || !errors.Is(err, media.ErrTooLarge) {
			t.Errorf("%s: %v, want ErrTooLarge matching media.ErrTooLarge", c.name, err)
		}
	}
	for _, c := range []struct {
		max      int64
		tooLarge bool
	}{{2999, true}, {3000, false}, {-1, false}} {
		r, err := NewReaderOptions(bytes.NewReader(priv), &ReaderOptions{MaxHeader: c.max})
		if err != nil {
			t.Fatal(err)
		}
		if err := r.TrackErr(1); c.tooLarge != (errors.Is(err, ErrTooLarge) && errors.Is(err, media.ErrTooLarge)) || (!c.tooLarge && err != nil) {
			t.Errorf("CodecPrivate under MaxHeader %d: %v", c.max, err)
		}
	}
	if ErrTooLarge.Error() != "matroska: element too large" {
		t.Errorf("ErrTooLarge text %q changed", ErrTooLarge)
	}
}
