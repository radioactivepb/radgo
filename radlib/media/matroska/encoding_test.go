package matroska

import (
	"bytes"
	"compress/zlib"
	"errors"
	"io"
	"strings"
	"testing"
	"time"

	"git.radon.win/radon/radlib-go/v2/media"
)

// Element IDs used only to build test files (RFC 9559 §5.1.4.1.31).
const (
	tidEncodingOrder = 0x5031
	tidEncodingScope = 0x5032
	tidEncAlgo       = 0x47E1
	tidEncKeyID      = 0x47E2
	tidAESSettings   = 0x47E7
	tidAESCipherMode = 0x47E8
)

// testTrack describes one track of a hand-built file.
type testTrack struct {
	num       uint64
	codec     string
	private   []byte
	encodings func(w *ElementWriter) // body of ContentEncodings, nil for none
	extra     func(w *ElementWriter) // more TrackEntry children, nil for none
}

// testBlock is one SimpleBlock in the single cluster.
type testBlock struct {
	track uint64
	rel   int16
	data  []byte
}

// buildMKV assembles a minimal Matroska file with the given tracks and a
// single cluster of key-frame SimpleBlocks.
func buildMKV(tracks []testTrack, blocks []testBlock) []byte {
	return buildMKVFlags(tracks, blocks, 0x80)
}

// buildMKVFlags is buildMKV with the given SimpleBlock flags.
func buildMKVFlags(tracks []testTrack, blocks []testBlock, flags byte) []byte {
	var w ElementWriter
	w.Master(idEBML, func(w *ElementWriter) {
		w.String(idDocType, "matroska")
	})
	w.Master(idSegment, func(w *ElementWriter) {
		w.Master(idInfo, func(w *ElementWriter) {
			w.Uint(idTimestampScale, 1000000)
		})
		w.Master(idTracks, func(w *ElementWriter) {
			for _, tr := range tracks {
				w.Master(idTrackEntry, func(w *ElementWriter) {
					w.Uint(idTrackNumber, tr.num)
					w.Uint(idTrackType, 0x11)
					w.String(idCodecID, tr.codec)
					if tr.private != nil {
						w.Bytes(idCodecPrivate, tr.private)
					}
					if tr.encodings != nil {
						w.Master(idContentEncodings, tr.encodings)
					}
					if tr.extra != nil {
						tr.extra(w)
					}
				})
			}
		})
		w.Master(idCluster, func(w *ElementWriter) {
			w.Uint(idTimestamp, 0)
			for _, b := range blocks {
				p := appendSize(nil, int64(b.track), 1)
				p = append(p, byte(uint16(b.rel)>>8), byte(b.rel), flags)
				p = append(p, b.data...)
				w.Bytes(idSimpleBlock, p)
			}
		})
	})
	return w.Buf
}

// compression returns a ContentEncoding body for compression algo with
// the given order and scope (scope 0 leaves the element out: default 1).
func compression(order, scope, algo uint64, settings []byte) func(w *ElementWriter) {
	return func(w *ElementWriter) {
		w.Master(idContentEncoding, func(w *ElementWriter) {
			w.Uint(tidEncodingOrder, order)
			if scope != 0 {
				w.Uint(tidEncodingScope, scope)
			}
			w.Uint(idContentEncodingType, 0)
			w.Master(idContentCompression, func(w *ElementWriter) {
				w.Uint(idContentCompAlgo, algo)
				if settings != nil {
					w.Bytes(idContentCompSettings, settings)
				}
			})
		})
	}
}

func encodings(fs ...func(w *ElementWriter)) func(w *ElementWriter) {
	return func(w *ElementWriter) {
		for _, f := range fs {
			f(w)
		}
	}
}

func deflate(t *testing.T, p []byte) []byte {
	t.Helper()
	var b bytes.Buffer
	zw := zlib.NewWriter(&b)
	zw.Write(p)
	if err := zw.Close(); err != nil {
		t.Fatal(err)
	}
	return b.Bytes()
}

// readTrack reads every packet, returning the frames of track and the
// first error (nil at io.EOF). Errors are collected, not fatal, so that
// a reader that keeps going after a per-track error can be checked.
func readTrack(t *testing.T, r *Reader, track int) (frames [][]byte, errs []error) {
	t.Helper()
	for i := 0; i < 1<<20; i++ {
		p, err := r.ReadPacket()
		if err == io.EOF {
			return
		}
		if err != nil {
			errs = append(errs, err)
			continue
		}
		if p.Track == track {
			frames = append(frames, p.Data)
		}
	}
	t.Fatal("reader did not reach EOF")
	return
}

func openMKV(t *testing.T, b []byte) *Reader {
	t.Helper()
	r, err := NewReader(bytes.NewReader(b))
	if err != nil {
		t.Fatalf("NewReader: %v", err)
	}
	return r
}

// TestContentEncodingHeaderStrip: ContentCompAlgo 3 prepends
// ContentCompSettings to every frame.
func TestContentEncodingHeaderStrip(t *testing.T) {
	b := buildMKV([]testTrack{{num: 1, codec: "S_TEXT/UTF8", encodings: compression(0, 0, 3, []byte("HDR:"))}},
		[]testBlock{{1, 0, []byte("one")}, {1, 10, []byte("two")}})
	frames, errs := readTrack(t, openMKV(t, b), 1)
	if len(errs) != 0 || len(frames) != 2 || string(frames[0]) != "HDR:one" || string(frames[1]) != "HDR:two" {
		t.Fatalf("frames %q errs %v", frames, errs)
	}
}

// TestContentEncodingScope: an encoding with scope 2 (CodecPrivate only)
// applies to CodecPrivate and leaves the frames alone.
func TestContentEncodingScope(t *testing.T) {
	b := buildMKV([]testTrack{{num: 1, codec: "S_TEXT/UTF8", private: []byte("vate"), encodings: compression(0, 2, 3, []byte("pri"))}},
		[]testBlock{{1, 0, []byte("frame")}})
	r := openMKV(t, b)
	if got := string(r.Tracks()[0].CodecPrivate); got != "privat"+"e" {
		t.Errorf("CodecPrivate %q, want %q", got, "private")
	}
	frames, errs := readTrack(t, r, 1)
	if len(errs) != 0 || len(frames) != 1 || string(frames[0]) != "frame" {
		t.Fatalf("frames %q errs %v", frames, errs)
	}
}

// TestContentEncodingZlib: ContentCompAlgo 0 frames are inflated, and a
// zlib CodecPrivate (scope 3) is too.
func TestContentEncodingZlib(t *testing.T) {
	want := bytes.Repeat([]byte("subtitle text "), 20)
	b := buildMKV([]testTrack{{num: 1, codec: "S_TEXT/UTF8", private: deflate(t, []byte("setup")), encodings: compression(0, 3, 0, nil)}},
		[]testBlock{{1, 0, deflate(t, want)}, {1, 5, deflate(t, []byte("x"))}})
	r := openMKV(t, b)
	if got := string(r.Tracks()[0].CodecPrivate); got != "setup" {
		t.Errorf("CodecPrivate %q, want %q", got, "setup")
	}
	frames, errs := readTrack(t, r, 1)
	if len(errs) != 0 || len(frames) != 2 || !bytes.Equal(frames[0], want) || string(frames[1]) != "x" {
		t.Fatalf("frames %q errs %v", frames, errs)
	}
}

// TestContentEncodingOrder: with two encodings the reader undoes the
// highest ContentEncodingOrder first. The muxer stripped "HDR" (order 0)
// and then deflated (order 1), so the reader inflates, then prepends.
func TestContentEncodingOrder(t *testing.T) {
	enc := encodings(compression(1, 1, 0, nil), compression(0, 1, 3, []byte("HDR")))
	b := buildMKV([]testTrack{{num: 1, codec: "S_TEXT/UTF8", encodings: enc}},
		[]testBlock{{1, 0, deflate(t, []byte("-body"))}})
	frames, errs := readTrack(t, openMKV(t, b), 1)
	if len(errs) != 0 || len(frames) != 1 || string(frames[0]) != "HDR-body" {
		t.Fatalf("frames %q errs %v", frames, errs)
	}
}

// TestContentEncodingUnsupported: bzlib, lzo1x and encryption are not
// implemented. NewReader succeeds, the track is listed, other tracks
// read normally, and every frame of the affected track is replaced by an
// error wrapping media.ErrUnsupported instead of its raw bytes.
func TestContentEncodingUnsupported(t *testing.T) {
	encrypted := func(w *ElementWriter) {
		// WebM encryption: AES (5) in CTR mode (1); each frame starts
		// with a signal byte and an IV.
		w.Master(idContentEncoding, func(w *ElementWriter) {
			w.Uint(idContentEncodingType, 1)
			w.Master(idContentEncryption, func(w *ElementWriter) {
				w.Uint(tidEncAlgo, 5)
				w.Bytes(tidEncKeyID, []byte("0123456789abcdef"))
				w.Master(tidAESSettings, func(w *ElementWriter) {
					w.Uint(tidAESCipherMode, 1)
				})
			})
		})
	}
	ciphertext := append([]byte{0x01, 1, 2, 3, 4, 5, 6, 7, 8}, "secret-ciphertext"...)
	for name, enc := range map[string]func(w *ElementWriter){
		"bzlib":     compression(0, 1, 1, nil),
		"lzo1x":     compression(0, 1, 2, nil),
		"encrypted": encrypted,
		"next":      compression(0, 4, 3, []byte("x")),
	} {
		t.Run(name, func(t *testing.T) {
			b := buildMKV([]testTrack{{num: 1, codec: "S_TEXT/UTF8"}, {num: 2, codec: "S_TEXT/UTF8", encodings: enc}},
				[]testBlock{{1, 0, []byte("plain")}, {2, 0, ciphertext}, {1, 10, []byte("after")}, {2, 10, ciphertext}})
			r := openMKV(t, b)
			if len(r.Tracks()) != 2 {
				t.Fatalf("tracks %+v", r.Tracks())
			}
			var got [][]byte
			var errs []error
			for i := 0; i < 100; i++ {
				p, err := r.ReadPacket()
				if err == io.EOF {
					break
				}
				if err != nil {
					errs = append(errs, err)
					continue
				}
				if p.Track == 2 {
					t.Fatalf("track 2 returned raw bytes %q", p.Data)
				}
				got = append(got, p.Data)
			}
			if len(got) != 2 || string(got[0]) != "plain" || string(got[1]) != "after" {
				t.Errorf("track 1 frames %q", got)
			}
			if len(errs) != 2 {
				t.Fatalf("errors %v, want one per track 2 block", errs)
			}
			for _, err := range errs {
				if !errors.Is(err, media.ErrUnsupported) {
					t.Errorf("error %v does not wrap media.ErrUnsupported", err)
				}
			}
		})
	}
}

// TestContentEncodingZlibCorrupt: a frame that is not valid zlib data is
// reported as ErrFormat, not returned as is.
func TestContentEncodingZlibCorrupt(t *testing.T) {
	good := deflate(t, []byte("ok"))
	bad := append([]byte(nil), good...)
	bad[len(bad)-1] ^= 0xff // break the Adler-32
	b := buildMKV([]testTrack{{num: 1, codec: "S_TEXT/UTF8", encodings: compression(0, 1, 0, nil)}},
		[]testBlock{{1, 0, []byte("not zlib")}, {1, 1, bad}, {1, 2, good}})
	frames, errs := readTrack(t, openMKV(t, b), 1)
	if len(frames) != 1 || string(frames[0]) != "ok" {
		t.Errorf("frames %q", frames)
	}
	if len(errs) != 2 {
		t.Fatalf("errors %v", errs)
	}
	for _, err := range errs {
		if !errors.Is(err, ErrFormat) {
			t.Errorf("error %v does not wrap ErrFormat", err)
		}
	}
}

// TestContentEncodingSeek: Seek still works on a file with an
// unsupported track; the next packets skip nothing of the good track.
func TestContentEncodingSeek(t *testing.T) {
	b := buildMKV([]testTrack{{num: 1, codec: "S_TEXT/UTF8"}, {num: 2, codec: "S_TEXT/UTF8", encodings: compression(0, 1, 1, nil)}},
		[]testBlock{{2, 0, []byte("bz")}, {1, 0, []byte("a")}, {2, 5, []byte("bz")}, {1, 10, []byte("b")}})
	r := openMKV(t, b)
	if err := r.Seek(1, 10*time.Millisecond); err != nil {
		t.Fatalf("Seek: %v", err)
	}
	p, err := r.ReadPacket()
	if err != nil || p.Track != 1 || string(p.Data) != "b" {
		t.Fatalf("after seek: %+v %v", p, err)
	}
}

// TestContentEncodingTrackError: the error names the track, TrackErr
// reports it before any packet is read, and an unsupported encoding of
// CodecPrivate drops CodecPrivate instead of returning it encoded.
func TestContentEncodingTrackError(t *testing.T) {
	b := buildMKV([]testTrack{
		{num: 1, codec: "S_TEXT/UTF8", private: []byte("plain")},
		{num: 7, codec: "S_TEXT/UTF8", private: []byte("bz-private"), encodings: compression(0, 3, 1, nil)},
	}, []testBlock{{7, 0, []byte("bz")}, {1, 0, []byte("a")}})
	r := openMKV(t, b)
	if err := r.TrackErr(1); err != nil {
		t.Errorf("TrackErr(1) = %v", err)
	}
	if err := r.TrackErr(99); err != nil {
		t.Errorf("TrackErr(99) = %v", err)
	}
	var te *TrackError
	if err := r.TrackErr(7); !errors.As(err, &te) || te.Track != 7 || !errors.Is(err, media.ErrUnsupported) {
		t.Errorf("TrackErr(7) = %v", err)
	}
	if tr := r.Tracks(); string(tr[0].CodecPrivate) != "plain" || tr[1].CodecPrivate != nil {
		t.Errorf("CodecPrivate %q %q", tr[0].CodecPrivate, tr[1].CodecPrivate)
	}
	_, err := r.ReadPacket()
	te = nil
	if !errors.As(err, &te) || te.Track != 7 || !errors.Is(err, media.ErrUnsupported) {
		t.Fatalf("ReadPacket error %v", err)
	}
	if p, err := r.ReadPacket(); err != nil || p.Track != 1 || string(p.Data) != "a" {
		t.Fatalf("next packet %+v %v", p, err)
	}
}

// TestContentEncodingBomb: inflated frames count against the block
// limit, summed over the frames of a laced block.
func TestContentEncodingBomb(t *testing.T) {
	defer func(v int64) { maxDecoded = v }(maxDecoded)
	maxDecoded = 1000
	big := deflate(t, make([]byte, 1001))
	half := deflate(t, make([]byte, 600))
	laced := append([]byte{1, byte(len(half))}, half...) // Xiph lacing, 2 frames
	laced = append(laced, half...)
	b := buildMKV([]testTrack{{num: 1, codec: "S_TEXT/UTF8", encodings: compression(0, 1, 0, nil)}},
		[]testBlock{{1, 0, big}, {1, 1, deflate(t, make([]byte, 1000))}})
	frames, errs := readTrack(t, openMKV(t, b), 1)
	if len(frames) != 1 || len(frames[0]) != 1000 || len(errs) != 1 || !errors.Is(errs[0], ErrTooLarge) {
		t.Errorf("single: %d frames, errs %v", len(frames), errs)
	}
	// Flags 0x82: key frame, Xiph lacing.
	b = buildMKVFlags([]testTrack{{num: 1, codec: "S_TEXT/UTF8", encodings: compression(0, 1, 0, nil)}},
		[]testBlock{{1, 0, laced}}, 0x82)
	if _, err := openMKV(t, b).ReadPacket(); !errors.Is(err, ErrTooLarge) {
		t.Errorf("laced: %v", err)
	}
}

// encrypted is a WebM-style encrypted ContentEncoding (AES-CTR).
func encryptedEncoding(w *ElementWriter) {
	w.Master(idContentEncoding, func(w *ElementWriter) {
		w.Uint(idContentEncodingType, 1)
		w.Master(idContentEncryption, func(w *ElementWriter) {
			w.Uint(tidEncAlgo, 5)
		})
	})
}

// TestContentEncodingWork: the encodings are compiled once, so the work
// per frame does not grow with the number listed. A track with more than
// maxContentEncodings is ErrFormat (it used to cost encodings x frames:
// 40k encodings and 40k blocks took about 30 s), and eight header strips
// compile to one prefix step.
func TestContentEncodingWork(t *testing.T) {
	const n = 40000
	many := func(w *ElementWriter) {
		for i := 0; i < n; i++ {
			compression(uint64(i), 1, 3, nil)(w)
		}
	}
	blocks := make([]testBlock, n)
	for i := range blocks {
		blocks[i] = testBlock{1, 0, []byte{'x'}}
	}
	r := openMKV(t, buildMKV([]testTrack{{num: 1, codec: "S_TEXT/UTF8", encodings: many}}, blocks))
	if err := r.TrackErr(1); !errors.Is(err, ErrFormat) {
		t.Fatalf("TrackErr = %v, want ErrFormat", err)
	}
	if ti := r.tinfo[1]; len(ti.enc.frame) != 0 || len(ti.enc.private) != 0 {
		t.Errorf("steps kept for a failed track: %d %d", len(ti.enc.frame), len(ti.enc.private))
	}
	frames, errs := readTrack(t, r, 1)
	if len(frames) != 0 || len(errs) != n {
		t.Errorf("%d frames, %d errors", len(frames), len(errs))
	}

	var fs []func(w *ElementWriter)
	for i := 0; i < maxContentEncodings; i++ {
		var set []byte
		if i%2 == 0 {
			set = []byte{byte('a' + i)} // orders 0, 2, 4, 6: a c e g
		}
		fs = append(fs, compression(uint64(i), 1, 3, set))
	}
	r = openMKV(t, buildMKV([]testTrack{{num: 1, codec: "S_TEXT/UTF8", encodings: encodings(fs...)}},
		[]testBlock{{1, 0, []byte("!")}}))
	if steps := r.tinfo[1].enc.frame; len(steps) != 1 {
		t.Errorf("%d steps for %d header strips, want 1", len(steps), maxContentEncodings)
	}
	// Undone highest order first: g, then e, c, a in front of it.
	frames, errs = readTrack(t, r, 1)
	if len(errs) != 0 || len(frames) != 1 || string(frames[0]) != "aceg!" {
		t.Errorf("frames %q errs %v", frames, errs)
	}
}

// TestContentEncodingRepeated: a second ContentEncodings element fails
// the track instead of replacing the first (which hid an encryption).
func TestContentEncodingRepeated(t *testing.T) {
	for name, second := range map[string]func(w *ElementWriter){
		"empty":  func(w *ElementWriter) {},
		"strip":  compression(0, 1, 3, []byte("h")),
		"crypto": encryptedEncoding,
	} {
		b := buildMKV([]testTrack{{num: 1, codec: "S_TEXT/UTF8", private: []byte("cp"), encodings: encryptedEncoding,
			extra: func(w *ElementWriter) { w.Master(idContentEncodings, second) }}},
			[]testBlock{{1, 0, []byte("ct")}})
		r := openMKV(t, b)
		if r.TrackErr(1) == nil || r.Tracks()[0].CodecPrivate != nil {
			t.Errorf("%s: TrackErr %v CodecPrivate %q", name, r.TrackErr(1), r.Tracks()[0].CodecPrivate)
		}
		if frames, errs := readTrack(t, r, 1); len(frames) != 0 || len(errs) != 1 {
			t.Errorf("%s: frames %q errs %v", name, frames, errs)
		}
	}
	// Two supported ContentEncodings elements: ErrFormat, not the second.
	b := buildMKV([]testTrack{{num: 1, codec: "S_TEXT/UTF8", encodings: compression(0, 1, 3, []byte("a")),
		extra: func(w *ElementWriter) { w.Master(idContentEncodings, compression(0, 1, 3, []byte("b"))) }}},
		[]testBlock{{1, 0, []byte("x")}})
	if err := openMKV(t, b).TrackErr(1); !errors.Is(err, ErrFormat) {
		t.Errorf("two strips: %v", err)
	}
}

// TestContentEncodingMalformed: a ContentEncodings element that does not
// parse fails the track and drops CodecPrivate instead of returning it
// raw.
func TestContentEncodingMalformed(t *testing.T) {
	bad := func(w *ElementWriter) {
		// A two-byte element ID cut after its first byte.
		w.Bytes(idContentEncoding, []byte{0x50})
	}
	b := buildMKV([]testTrack{{num: 1, codec: "S_TEXT/UTF8", private: []byte("raw"), encodings: bad}},
		[]testBlock{{1, 0, []byte("raw frame")}})
	r := openMKV(t, b)
	if err := r.TrackErr(1); !errors.Is(err, ErrFormat) || r.Tracks()[0].CodecPrivate != nil {
		t.Errorf("TrackErr %v CodecPrivate %q", err, r.Tracks()[0].CodecPrivate)
	}
	if frames, errs := readTrack(t, r, 1); len(frames) != 0 || len(errs) != 1 || !errors.Is(errs[0], ErrFormat) {
		t.Errorf("frames %q errs %v", frames, errs)
	}
}

// TestContentEncodingMore covers header stripping on laced frames, a
// ContentEncoding without ContentCompression (zlib by default), an
// unknown ContentCompAlgo and a ContentEncodingType of 2.
func TestContentEncodingMore(t *testing.T) {
	// Xiph lacing (flags 0x82), three frames: "a", "bc", "".
	laced := []byte{2, 1, 2, 'a', 'b', 'c'}
	b := buildMKVFlags([]testTrack{{num: 1, codec: "S_TEXT/UTF8", encodings: compression(0, 0, 3, []byte("H"))}},
		[]testBlock{{1, 0, laced}}, 0x82)
	frames, errs := readTrack(t, openMKV(t, b), 1)
	if len(errs) != 0 || len(frames) != 3 || string(frames[0]) != "Ha" || string(frames[1]) != "Hbc" || string(frames[2]) != "H" {
		t.Errorf("laced: frames %q errs %v", frames, errs)
	}

	noComp := func(w *ElementWriter) {
		w.Master(idContentEncoding, func(w *ElementWriter) { w.Uint(idContentEncodingType, 0) })
	}
	b = buildMKV([]testTrack{{num: 1, codec: "S_TEXT/UTF8", encodings: noComp}}, []testBlock{{1, 0, deflate(t, []byte("zz"))}})
	frames, errs = readTrack(t, openMKV(t, b), 1)
	if len(errs) != 0 || len(frames) != 1 || string(frames[0]) != "zz" {
		t.Errorf("no ContentCompression: frames %q errs %v", frames, errs)
	}

	type2 := func(w *ElementWriter) {
		w.Master(idContentEncoding, func(w *ElementWriter) { w.Uint(idContentEncodingType, 2) })
	}
	for name, enc := range map[string]func(w *ElementWriter){"algo 7": compression(0, 1, 7, nil), "type 2": type2} {
		b = buildMKV([]testTrack{{num: 1, codec: "S_TEXT/UTF8", encodings: enc}}, []testBlock{{1, 0, []byte("raw")}})
		r := openMKV(t, b)
		if err := r.TrackErr(1); !errors.Is(err, media.ErrUnsupported) {
			t.Errorf("%s: TrackErr %v", name, err)
		}
		if frames, errs := readTrack(t, r, 1); len(frames) != 0 || len(errs) != 1 || !errors.Is(errs[0], media.ErrUnsupported) {
			t.Errorf("%s: frames %q errs %v", name, frames, errs)
		}
	}
}

// TestContentEncodingNestedZlib: two zlib compressions in one scope are
// refused (they multiply the inflation ratio), for frames and for
// CodecPrivate; one per scope is fine.
func TestContentEncodingNestedZlib(t *testing.T) {
	for name, scopes := range map[string][2]uint64{"frame": {1, 1}, "private": {2, 2}, "both": {3, 3}} {
		enc := encodings(compression(1, scopes[0], 0, nil), compression(0, scopes[1], 0, nil))
		b := buildMKV([]testTrack{{num: 1, codec: "S_TEXT/UTF8", private: deflate(t, deflate(t, []byte("p"))), encodings: enc}},
			[]testBlock{{1, 0, deflate(t, deflate(t, make([]byte, 1<<16)))}})
		r := openMKV(t, b)
		if err := r.TrackErr(1); !errors.Is(err, media.ErrUnsupported) || r.Tracks()[0].CodecPrivate != nil {
			t.Errorf("%s: TrackErr %v CodecPrivate %q", name, err, r.Tracks()[0].CodecPrivate)
		}
		if frames, errs := readTrack(t, r, 1); len(frames) != 0 || len(errs) != 1 || !errors.Is(errs[0], media.ErrUnsupported) {
			t.Errorf("%s: %d frames, errs %v", name, len(frames), errs)
		}
	}
	// One zlib for frames and another for CodecPrivate is allowed.
	enc := encodings(compression(1, 1, 0, nil), compression(0, 2, 0, nil))
	b := buildMKV([]testTrack{{num: 1, codec: "S_TEXT/UTF8", private: deflate(t, []byte("p")), encodings: enc}},
		[]testBlock{{1, 0, deflate(t, []byte("f"))}})
	r := openMKV(t, b)
	frames, errs := readTrack(t, r, 1)
	if r.TrackErr(1) != nil || string(r.Tracks()[0].CodecPrivate) != "p" || len(errs) != 0 || len(frames) != 1 || string(frames[0]) != "f" {
		t.Errorf("split scopes: %v %q %q %v", r.TrackErr(1), r.Tracks()[0].CodecPrivate, frames, errs)
	}
}

// TestContentEncodingPrivateBudget: decoded CodecPrivate of all tracks
// shares one budget; the track that goes over gets ErrTooLarge and a nil
// CodecPrivate, and earlier tracks keep theirs.
func TestContentEncodingPrivateBudget(t *testing.T) {
	if maxPrivateTotal != 64<<20 || maxDecoded != 64<<20 {
		t.Fatalf("defaults %d %d, want 64 MiB", maxPrivateTotal, maxDecoded)
	}
	defer func(v int64) { maxPrivateTotal = v }(maxPrivateTotal)
	maxPrivateTotal = 100
	cp := deflate(t, make([]byte, 40))
	var tracks []testTrack
	for i := uint64(1); i <= 3; i++ {
		tracks = append(tracks, testTrack{num: i, codec: "S_TEXT/UTF8", private: cp, encodings: compression(0, 2, 0, nil)})
	}
	r := openMKV(t, buildMKV(tracks, nil))
	for i, tr := range r.Tracks() {
		err := r.TrackErr(tr.ID)
		if i < 2 && (err != nil || len(tr.CodecPrivate) != 40) {
			t.Errorf("track %d: %v, %d bytes", tr.ID, err, len(tr.CodecPrivate))
		}
		if i == 2 && (!errors.Is(err, ErrTooLarge) || tr.CodecPrivate != nil) {
			t.Errorf("track %d: %v, %d bytes", tr.ID, err, len(tr.CodecPrivate))
		}
	}
}

// TestContentEncodingInterleaved: strip, zlib, strip. The order-2 strip
// would feed the zlib step, which is refused (see
// TestContentEncodingStripZlib); zlib then strip is fine
// (TestContentEncodingOrder).
func TestContentEncodingInterleaved(t *testing.T) {
	z := deflate(t, []byte("body"))
	enc := encodings(compression(2, 1, 3, z[:2]), compression(1, 1, 0, nil), compression(0, 1, 3, []byte("C:")))
	b := buildMKV([]testTrack{{num: 1, codec: "S_TEXT/UTF8", encodings: enc}},
		[]testBlock{{1, 0, z[2:]}, {1, 1, z[2:]}})
	r := openMKV(t, b)
	if err := r.TrackErr(1); !errors.Is(err, media.ErrUnsupported) {
		t.Errorf("TrackErr %v", err)
	}
	if frames, errs := readTrack(t, r, 1); len(frames) != 0 || len(errs) != 2 {
		t.Errorf("frames %q errs %v", frames, errs)
	}
}

// TestContentEncodingPrivateWork: a CodecPrivate that fails to decode is
// charged for the inflating it did, so failing tracks cannot each redo
// the whole budget (200 tracks x (64 MiB+1) took 47 s).
func TestContentEncodingPrivateWork(t *testing.T) {
	defer func(v int64) { maxPrivateTotal = v }(maxPrivateTotal)
	maxPrivateTotal = 1000
	over := deflate(t, make([]byte, 1001))
	var tracks []testTrack
	for i := uint64(1); i <= 5; i++ {
		tracks = append(tracks, testTrack{num: i, codec: "S_TEXT/UTF8", private: over, encodings: compression(0, 2, 0, nil)})
	}
	r := openMKV(t, buildMKV(tracks, nil))
	if r.cpBudget != 0 {
		t.Errorf("budget %d after an over-budget track, want 0", r.cpBudget)
	}
	if r.inf.n > 1 {
		t.Errorf("last track inflated %d bytes with no budget left", r.inf.n)
	}
	for _, tr := range r.Tracks() {
		if err := r.TrackErr(tr.ID); !errors.Is(err, ErrTooLarge) {
			t.Errorf("track %d: %v", tr.ID, err)
		}
	}
	// A damaged stream is charged what it inflated before failing.
	bad := deflate(t, make([]byte, 600))
	bad[len(bad)-1] ^= 0xff
	r = openMKV(t, buildMKV([]testTrack{{num: 1, codec: "S_TEXT/UTF8", private: bad, encodings: compression(0, 2, 0, nil)}}, nil))
	if !errors.Is(r.TrackErr(1), ErrFormat) || r.cpBudget > 400 {
		t.Errorf("damaged: %v, budget %d", r.TrackErr(1), r.cpBudget)
	}
}

// TestContentEncodingZlibReuse: the reused zlib reader recovers after
// each kind of failure, and errors carry one "zlib:" prefix.
func TestContentEncodingZlibReuse(t *testing.T) {
	good := deflate(t, []byte("ok"))
	bad := append([]byte(nil), good...)
	bad[len(bad)-1] ^= 0xff
	b := buildMKV([]testTrack{{num: 1, codec: "S_TEXT/UTF8", encodings: compression(0, 1, 0, nil)}},
		[]testBlock{{1, 0, good}, {1, 1, good[:len(good)-3]}, {1, 2, good}, {1, 3, nil}, {1, 4, good}, {1, 5, bad}, {1, 6, good}})
	frames, errs := readTrack(t, openMKV(t, b), 1)
	if len(frames) != 4 {
		t.Errorf("%d good frames, want 4", len(frames))
	}
	for _, f := range frames {
		if string(f) != "ok" {
			t.Errorf("frame %q", f)
		}
	}
	if len(errs) != 3 {
		t.Fatalf("errors %v", errs)
	}
	for i, err := range errs {
		msg := err.Error()
		if !errors.Is(err, ErrFormat) || strings.Count(msg, "zlib:") != 1 {
			t.Errorf("error %q", msg)
		}
		if i < 2 && !strings.Contains(msg, "truncated stream") {
			t.Errorf("error %d %q, want truncated stream", i, msg)
		}
	}
}

// TestContentEncodingStripCap: the merged header-strip prefix is capped
// at maxStripPrefix bytes. Over it the track fails closed with
// ErrTooLarge before any frame is built; uncapped, 256 empty laced
// frames each got a copy of the prefix, so a tiny block cost
// 256 x prefix bytes.
func TestContentEncodingStripCap(t *testing.T) {
	laced := append([]byte{255}, make([]byte, 255)...) // Xiph lacing: 256 empty frames
	for _, tc := range []struct {
		name string
		enc  func(w *ElementWriter)
		ok   bool
	}{
		{"one big", compression(0, 1, 3, make([]byte, 4096)), false},
		{"merged", encodings(compression(1, 1, 3, make([]byte, 200)), compression(0, 1, 3, make([]byte, 57))), false},
		{"at cap", encodings(compression(1, 1, 3, make([]byte, 200)), compression(0, 1, 3, make([]byte, 56))), true},
		{"private", compression(0, 2, 3, make([]byte, 257)), false},
	} {
		b := buildMKVFlags([]testTrack{{num: 1, codec: "S_TEXT/UTF8", private: []byte("p"), encodings: tc.enc}},
			[]testBlock{{1, 0, laced}}, 0x82)
		r := openMKV(t, b)
		frames, errs := readTrack(t, r, 1)
		if tc.ok {
			if r.TrackErr(1) != nil || len(errs) != 0 || len(frames) != 256 || len(frames[0]) != 256 {
				t.Errorf("%s: TrackErr %v, %d frames, errs %v", tc.name, r.TrackErr(1), len(frames), errs)
			}
			continue
		}
		if err := r.TrackErr(1); !errors.Is(err, ErrTooLarge) || r.Tracks()[0].CodecPrivate != nil {
			t.Errorf("%s: TrackErr %v, CodecPrivate %d bytes", tc.name, err, len(r.Tracks()[0].CodecPrivate))
		}
		if len(frames) != 0 || len(errs) != 1 || !errors.Is(errs[0], ErrTooLarge) {
			t.Errorf("%s: %d frames, errs %v", tc.name, len(frames), errs)
		}
	}
}

// TestContentEncodingStripZlib: a header-stripping prefix undone before
// a zlib step is refused. The prefix (at most 256 bytes) can itself be a
// whole zlib stream, so every empty laced frame inflated to about
// 232 KiB: a 1 KiB file gave over 100 MiB of frames.
func TestContentEncodingStripZlib(t *testing.T) {
	var zb bytes.Buffer
	zw, _ := zlib.NewWriterLevel(&zb, zlib.BestCompression)
	zw.Write(make([]byte, 237377))
	zw.Close()
	prefix := zb.Bytes()
	if len(prefix) > maxStripPrefix {
		t.Fatalf("prefix %d bytes", len(prefix))
	}
	laced := append([]byte{255}, make([]byte, 255)...) // Xiph lacing: 256 empty frames
	enc := encodings(compression(1, 3, 3, prefix), compression(0, 3, 0, nil))
	b := buildMKVFlags([]testTrack{{num: 1, codec: "S_TEXT/UTF8", private: []byte{}, encodings: enc}},
		[]testBlock{{1, 0, laced}, {1, 1, laced}}, 0x82)
	r := openMKV(t, b)
	frames, errs := readTrack(t, r, 1)
	out := 0
	for _, f := range frames {
		out += len(f)
	}
	if out > 0 {
		t.Logf("%d-byte file decoded to %d bytes of frames", len(b), out)
	}
	if err := r.TrackErr(1); !errors.Is(err, media.ErrUnsupported) {
		t.Errorf("TrackErr %v", err)
	}
	if len(frames) != 0 || len(errs) != 2 {
		t.Errorf("%d frames, %d errors", len(frames), len(errs))
	}
	// The CodecPrivate variant: strip then zlib for scope 2 only.
	cpEnc := encodings(compression(1, 2, 3, prefix), compression(0, 2, 0, nil))
	r = openMKV(t, buildMKV([]testTrack{{num: 1, codec: "S_TEXT/UTF8", private: []byte{0}, encodings: cpEnc}}, nil))
	if err := r.TrackErr(1); !errors.Is(err, media.ErrUnsupported) || r.Tracks()[0].CodecPrivate != nil {
		t.Errorf("CodecPrivate: TrackErr %v, %d bytes", err, len(r.Tracks()[0].CodecPrivate))
	}
}
