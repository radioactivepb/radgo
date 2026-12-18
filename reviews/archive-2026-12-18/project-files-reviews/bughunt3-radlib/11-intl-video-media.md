# Bug hunt 11: intl/, video/, media/

### mp4 Reader: tiny file with many tracks allocates ~40 bytes per file byte per track (multi-GB from 200 KiB)
- Package/file:line: media/mp4/reader.go parseStbl (stsz fixed>0 path, `count = limit`, then `ts.samples = make([]sample, count)`), sampleLimit; parseMoov has no track cap
- Severity: high
- Labels: bug, security
- Status: CONFIRMED (test)
- What is wrong: For stsz with a fixed sample size, count is clamped to sampleLimit() = min(file size, MaxSamples), then `make([]sample, count)` (40 bytes each) is allocated. One stsc run (`per` = 0xffffffff, one chunk) makes si reach count so the slice stays allocated. The limit is per track and mp4 has no track-count cap (unlike matroska's DefaultMaxTracks), so N tracks each cost 40*filesize bytes. A 200 KiB file with 300 tracks costs 3.2 GB and 92 s in NewReader (20 tracks: 218 MiB, 2.5 s); a 1 MiB file with a few thousand tracks costs far more (the moov cap is 256 MiB).
- Repro: media/mp4/zz_bughunt_test.go TestBugHuntManyTracksAmplification (300 minimal "data" traks, each stsz fixed=1 count=1<<26, stsc one run first=1 per=0xffffffff, stco one chunk, file padded to 200 KiB). `go test -count=1 -run TestBugHuntMany -v ./media/mp4` -> "file 204800 bytes, tracks 300, heap in use 3281 MiB", 92 s.
- Suggested fix: Cap total samples across all tracks (and/or tracks) in the Reader, and bound fixed-size count by bytes actually backed (e.g. count*fixed <= file size, which is also what makes "every sample has a byte" true; the current bound ignores `fixed`).

### matroska unlace: EBML lacing with a single frame eats the frame's first bytes
- Package/file:line: media/matroska/reader.go unlace, `case 3` (EBML lacing)
- Severity: low
- Labels: bug
- Status: CONFIRMED (test)
- What is wrong: With lacing=3 and a frame count byte of 0 (one frame) there are no size fields, but the code unconditionally decodes a size vint from the payload, drops those bytes, and then sets sizes[0] = len(p)-total, so the frame loses its first vint-length bytes and is truncated by the bogus "size". (Xiph lacing handles n=1 correctly.)
- Repro: media/matroska/zz_bughunt_test.go
  `unlace([]byte{0, 0x81,2,3,4,5}, 3)` returns `[[2 3 4]]`, want `[[129 2 3 4 5]]`. `go test -count=1 -run TestBugHuntEBMLLaceOneFrame ./media/matroska` fails.
- Suggested fix: For n == 1 skip the size parsing (loop only when n > 1).

### mp4 stsd: AAC channelConfiguration used as channel count (7.1 reported as 7 channels)
- Package/file:line: media/mp4/entries.go aacInfo / parseStsd mp4a case (`t.Channels = ch`); same confusion in media/matroska/reader.go aacConfig (`(ch&15)<<3`)
- Severity: low
- Labels: bug
- Status: CONFIRMED (test)
- What is wrong: The AudioSpecificConfig channelConfiguration field is not a channel count: 7 means 8 channels (7.1), 8-15 are reserved/other layouts. parseStsd overrides the (correct) sample-entry channelcount of 8 with the ASC value 7. aacConfig does the reverse for the Matroska reader's legacy A_AAC fallback and writes 8 channels as config 8 (reserved) instead of 7.
- Repro: media/mp4/zz_bughunt_test.go TestBugHuntAACChannelConfig7: `aacInfo([]byte{0x11,0xB8})` (AAC-LC, 48 kHz, config 7) returns ch=7, want 8. `go test -count=1 -run TestBugHuntAAC ./media/mp4`.
- Suggested fix: Map channelConfiguration 1-6 to the same count, 7 to 8, and leave the entry's channelcount for 0 and others.

### intl/locale Tag.SetKeyword mutates the Keywords array shared with copies of the Tag
- Package/file:line: intl/locale/locale.go SetKeyword (`t.Keywords[i].Value = value`, and the append/sort path)
- Severity: low
- Labels: bug
- Status: CONFIRMED (test)
- What is wrong: Tag is a plain value type, but its Keywords slice is shared by every copy. SetKeyword on a key that already exists writes into the shared backing array, so `b := a; b.SetKeyword("nu","latn")` also changes `a`. The add path appends into spare capacity and sorts in place, so it can reorder a copy's elements too. The removal path is careful (`[:i:i]`), which shows the intent was value semantics.
- Repro: intl/locale/zz_bughunt_test.go: Parse("en-u-nu-arab"), copy, SetKeyword("nu","latn") on the copy; the original now prints "en-u-nu-latn". `go test -count=1 -run TestBugHunt ./intl/locale`.
- Suggested fix: Clone the Keywords slice (slices.Clone) before modifying it in SetKeyword.

### intl/message: time.Time with a fixed-offset Location is formatted in the wrong zone or fails
- Package/file:line: intl/message/format.go formatDate (`zone := t.Location().String()`; "Local" -> "")
- Severity: medium
- Labels: bug
- Status: CONFIRMED (test)
- What is wrong: The zone passed to datetime.New is the Location's name. A time parsed with a numeric offset (time.Parse "-07:00", or time.FixedZone("", off)) has the empty name, which is treated as "no zone" and so formats in the machine's local zone instead of the time's own offset. A fixed zone named like an offset (FixedZone("+03", 2*3600)) is read as UTC+3 although the offset is +2, and any other name ("CEST", "UTC+2") makes Format return an "invalid time zone" error. Nothing in the package doc says only IANA-named locations are supported.
- Repro: intl/message/zz_bughunt_test.go TestBugHuntFixedZone, `TZ=Asia/Tokyo go test -count=1 -run TestBugHunt -v ./intl/message`. For 12:00 at +02:00, `{t, time, short}` gives: name "" -> "7:00 PM" (Tokyo local, wrong), "+03" -> "1:00 PM" (wrong), "CEST"/"UTC+2"/"Foo" -> error "datetime: invalid time zone".
- Suggested fix: When the Location is not a loadable IANA zone, use the time's own offset (t.Zone(), as an offset zone like "+02:00") instead of the Location name.

### ogg Writer: Theora granule positions ignore Packet.Key, so seeking players land on inter frames
- Package/file:line: media/ogg/writer.go WritePacket (`gran = (p.PTS + 1) << shift`)
- Severity: medium
- Labels: bug
- Status: CONFIRMED (test of the granules written; the spec requirement is from the Theora spec, section on granule position)
- What is wrong: In Theora the granule is (frame number of the last key frame << KFGSHIFT) + frames since it. The writer treats every packet as a key frame and writes `(PTS+1)<<shift` with a zero low part, although media.Packet has a Key flag. A player or demuxer that seeks by granule (libogg/ffmpeg/this package's own page bisection uses `g>>shift` only for a total, but others use it to find the key frame) is told that every frame is a key frame and starts decoding at an inter frame.
- Repro: media/ogg/zz_bughunt_test.go TestBugHuntTheoraGranule: three packets (PTS 0 key, 1 and 2 inter), shift 6. `go test -count=1 -run TestBugHuntTheora -v ./media/ogg` logs granules 0, 64, 128, 192, i.e. "key index" 1, 2, 3 for frames 1, 2 that are not key frames (should be (1<<6)|0, (1<<6)|1, (1<<6)|2 or the equivalent for the stream's frame numbering).
- Suggested fix: Track the last key frame's index per stream and write `(keyIdx << shift) | (frame - keyIdx)`; if the delta exceeds the shift's range, force a key frame error.

### matroska Writer drops packet Duration (no BlockDuration), so subtitle cues lose their end time
- Package/file:line: media/matroska/writer.go WritePacket (dur is only used for maxEnd; neither SimpleBlock nor BlockGroup carries a BlockDuration except the Opus trim case, which writes DiscardPadding only)
- Severity: medium
- Labels: bug
- Status: CONFIRMED (test)
- What is wrong: Matroska has no way to know how long a text/WebVTT block lasts except BlockDuration (there is no next-packet rule, no frame size). The writer accepts media.Packet.Duration and ignores it, so a written S_TEXT/UTF8 or WebVTT track reads back with Duration 0 for every cue. (For audio/video the reader derives durations from DefaultDuration or the codec, so only subtitle/data tracks are hit.)
- Repro: media/matroska/zz_bughunt_test.go TestBugHuntWriterSubtitleDuration: write two text packets with Duration 2500 and 1500 to an in-memory io.WriteSeeker and read them back: both Duration 0. `go test -count=1 -run TestBugHuntWriterSubtitle -v ./media/matroska`.
- Suggested fix: For subtitle/data tracks (and any packet with Duration > 0 whose duration the reader could not derive) write a BlockGroup with BlockDuration.

### matroska Writer: negative PTS shifts every block in the cluster
- Package/file:line: media/matroska/writer.go WritePacket / flushCluster (`w.cTime = ms` can be negative; flushCluster writes `max(w.cTime, 0)`)
- Severity: low
- Labels: bug
- Status: CONFIRMED (test)
- What is wrong: A cluster that starts at a negative timestamp (a packet with PTS < 0, e.g. video frames before the edit start when remuxing from MP4) stores Timestamp 0 but its blocks keep offsets computed against the negative cTime, so the whole cluster reads back later by |cTime|. The first cluster is shifted against the clusters that follow it.
- Repro: media/matroska/zz_bughunt_test.go TestBugHuntWriterNegativePTS: PTS -40, 0, 40, 80 read back as 0, 40, 80, 120. `go test -count=1 -run TestBugHuntWriterNegativePTS -v ./media/matroska`.
- Suggested fix: Write the cluster Timestamp as the real (signed-clamped) value used for offsets, i.e. set cTime = max(ms, 0) when opening the cluster and allow negative block offsets (int16), or reject negative PTS.

## Appendix: complete repro test files (all in the worktree, named zz_bughunt_test.go)
Full source: ~/work/wt-11/media/mp4/zz_bughunt_test.go (amplification, AAC config), ~/work/wt-11/media/matroska/zz_bughunt_test.go (EBML lace, subtitle duration, negative PTS), ~/work/wt-11/media/ogg/zz_bughunt_test.go (Theora granule), ~/work/wt-11/intl/locale/zz_bughunt_test.go (SetKeyword), ~/work/wt-11/intl/message/zz_bughunt_test.go (fixed zone; also a clean -race stress test). The mp4 amplification test is set to 20 tracks; raise the loop bound to 300 to see 3.2 GB.

### media/mp4/zz_bughunt_test.go
```go
package mp4

import (
	"bytes"
	"runtime"
	"testing"
)

func bhTrak(id uint32, count uint32) []byte {
	var w buf
	w.box("trak", func(w *buf) {
		w.full("tkhd", 0, 0, func(w *buf) {
			w.u32(0); w.u32(0); w.u32(id); w.u32(0); w.u32(0)
			w.zeros(8 + 8 + 36 + 8)
		})
		w.box("mdia", func(w *buf) {
			w.full("mdhd", 0, 0, func(w *buf) { w.u32(0); w.u32(0); w.u32(1000); w.u32(0); w.u16(0); w.u16(0) })
			w.full("hdlr", 0, 0, func(w *buf) { w.u32(0); w.str("data"); w.zeros(12) })
			w.box("minf", func(w *buf) {
				w.box("stbl", func(w *buf) {
					w.full("stsd", 0, 0, func(w *buf) { w.u32(1); w.box("abcd", func(w *buf) { w.zeros(8) }) })
					w.full("stsz", 0, 0, func(w *buf) { w.u32(1); w.u32(count) })
					w.full("stsc", 0, 0, func(w *buf) { w.u32(1); w.u32(1); w.u32(0xffffffff); w.u32(1) })
					w.full("stco", 0, 0, func(w *buf) { w.u32(1); w.u32(0) })
				})
			})
		})
	})
	return w.b
}

func TestBugHuntManyTracksAmplification(t *testing.T) {
	var w buf
	w.box("ftyp", func(w *buf) { w.str("isom"); w.u32(0) })
	w.box("moov", func(w *buf) {
		for i := uint32(1); i <= 20; i++ {
			w.raw(bhTrak(i, 1<<26))
		}
	})
	file := w.b
	// pad file so that sampleLimit is large (file size 200 KiB)
	file = append(file, make([]byte, 200<<10-len(file))...)
	var m0, m1 runtime.MemStats
	runtime.GC()
	runtime.ReadMemStats(&m0)
	rd, err := NewReader(bytes.NewReader(file))
	if err != nil {
		t.Fatal(err)
	}
	runtime.GC()
	runtime.ReadMemStats(&m1)
	t.Logf("file %d bytes, tracks %d, heap in use %d MiB", len(file), len(rd.Tracks()), (m1.HeapAlloc-m0.HeapAlloc)>>20)
	runtime.KeepAlive(rd)
}

func TestBugHuntAACChannelConfig7(t *testing.T) {
	// AAC-LC, 48000 Hz, channelConfiguration 7 (7.1 = 8 channels)
	asc := []byte{0x11, 0xB8}
	rate, ch, ok := aacInfo(asc)
	t.Logf("rate=%d ch=%d ok=%v", rate, ch, ok)
	if ch != 8 {
		t.Fatalf("channelConfiguration 7 is 8 channels, got %d", ch)
	}
}

```

### media/matroska/zz_bughunt_test.go
```go
package matroska

import (
	"bytes"
	"io"
	"testing"

	"git.radon.win/radon/radlib-go/media"
)

func TestBugHuntEBMLLaceOneFrame(t *testing.T) {
	// lacing=3 (EBML), 1 frame: byte 0 = frames-1 = 0, then the frame data
	// (there are no size fields when there is only one frame).
	data := []byte{0x81, 0x02, 0x03, 0x04, 0x05}
	p := append([]byte{0}, data...)
	fr, err := unlace(p, 3)
	t.Logf("frames=%v err=%v", fr, err)
	if err != nil || len(fr) != 1 || string(fr[0]) != string(data) {
		t.Fatalf("want one frame %v, got %v (err %v)", data, fr, err)
	}
}

func TestBugHuntWriterNegativePTS(t *testing.T) {
	var buf bytes.Buffer
	ws := &seekBuf{}
	_ = buf
	w := NewWriter(ws)
	id, _ := w.AddTrack(media.Track{Kind: media.KindVideo, Codec: media.CodecVP9, Width: 16, Height: 16})
	for _, pts := range []int64{-40, 0, 40, 80} {
		w.WritePacket(media.Packet{Track: id, PTS: pts, Key: pts == -40, Data: []byte{1, 2, 3}})
	}
	if err := w.Close(); err != nil {
		t.Fatal(err)
	}
	r, err := NewReader(bytes.NewReader(ws.b))
	if err != nil {
		t.Fatal(err)
	}
	var got []int64
	for {
		p, err := r.ReadPacket()
		if err != nil {
			break
		}
		got = append(got, p.PTS)
	}
	t.Logf("PTS read back: %v, want [-40 0 40 80]", got)
	if len(got) != 4 || got[0] != -40 {
		t.Fail()
	}
}

func TestBugHuntWriterSubtitleDuration(t *testing.T) {
	ws := &seekBuf{}
	w := NewWriter(ws)
	id, _ := w.AddTrack(media.Track{Kind: media.KindSubtitle, Codec: media.CodecText})
	w.WritePacket(media.Packet{Track: id, PTS: 1000, Duration: 2500, Key: true, Data: []byte("hello")})
	w.WritePacket(media.Packet{Track: id, PTS: 9000, Duration: 1500, Key: true, Data: []byte("world")})
	if err := w.Close(); err != nil {
		t.Fatal(err)
	}
	r, err := NewReader(bytes.NewReader(ws.b))
	if err != nil {
		t.Fatal(err)
	}
	for {
		p, err := r.ReadPacket()
		if err != nil {
			break
		}
		t.Logf("PTS %d Duration %d %q", p.PTS, p.Duration, p.Data)
		if p.Duration == 0 {
			t.Errorf("subtitle %q lost its duration", p.Data)
		}
	}
}

type seekBuf struct {
	b   []byte
	pos int
}

func (s *seekBuf) Write(p []byte) (int, error) {
	if end := s.pos + len(p); end > len(s.b) {
		s.b = append(s.b, make([]byte, end-len(s.b))...)
	}
	copy(s.b[s.pos:], p)
	s.pos += len(p)
	return len(p), nil
}

func (s *seekBuf) Seek(off int64, whence int) (int64, error) {
	switch whence {
	case io.SeekStart:
		s.pos = int(off)
	case io.SeekCurrent:
		s.pos += int(off)
	case io.SeekEnd:
		s.pos = len(s.b) + int(off)
	}
	return int64(s.pos), nil
}

```

### media/ogg/zz_bughunt_test.go
```go
package ogg

import (
	"bytes"
	"io"
	"testing"

	"git.radon.win/radon/radlib-go/media"
)

func TestBugHuntTheoraGranule(t *testing.T) {
	ident := make([]byte, 42)
	ident[0] = 0x80
	copy(ident[1:], "theora")
	ident[40] = byte(6 << 5 >> 8) // shift 6 in bits 5..9 of the 16-bit field at [40:42]
	ident[41] = byte(6 << 5)
	priv := XiphLace([][]byte{ident, {0x81, 't', 'h', 'e', 'o', 'r', 'a'}, {0x82, 't', 'h', 'e', 'o', 'r', 'a'}})
	var buf bytes.Buffer
	w := NewWriter(&buf)
	id, err := w.AddTrack(media.Track{Kind: media.KindVideo, Codec: media.CodecTheora, FrameRate: 25, CodecPrivate: priv})
	if err != nil {
		t.Fatal(err)
	}
	// frame 0 is a key frame; frames 1 and 2 are inter frames
	for i := 0; i < 3; i++ {
		w.WritePacket(media.Packet{Track: id, PTS: int64(i), Key: i == 0, Data: []byte{byte(i * 0x40), 1, 2}})
	}
	w.Close()
	pr := NewPageReader(bytes.NewReader(buf.Bytes()))
	for {
		pg, err := pr.ReadPage()
		if err == io.EOF {
			break
		}
		t.Logf("flags=%d granule=%d (key index %d, delta %d)", pg.Flags, pg.Granule, pg.Granule>>6, pg.Granule&63)
	}
}

```

### intl/locale/zz_bughunt_test.go
```go
package locale

import "testing"

func TestBugHuntSetKeywordAliasing(t *testing.T) {
	a, err := Parse("en-u-nu-arab")
	if err != nil {
		t.Fatal(err)
	}
	b := a // Tag is a value type; copy it
	b.SetKeyword("nu", "latn")
	t.Logf("a=%s b=%s", a, b)
	if a.String() != "en-u-nu-arab" {
		t.Fatalf("changing the copy changed the original: %s", a)
	}
}

```

## Coverage
- Read closely: media/mp4 (box, reader, entries, writer), media/matroska (ebml, reader, encoding, writer), media/ogg (page, reader, seek, writer), media/internal/pktdur, media/media.go, intl/locale Parse/Canonical/SetKeyword, intl/message (parse, format), intl/number decimal parsing.
- Stress-tested without findings: intl/datetime and intl/duration with extreme times/values (no panics), a concurrent -race run over datetime, number, list, reltime, duration, displaynames, collate and message (clean), video/av1 FuzzDecode for 150 s (the decoder is so slow under load that only ~18 inputs ran; not meaningful coverage).
- Skimmed: intl/collate rule parser (existing FuzzRules covers it), video/av1 decoder.go and bits.go (every runtime panic is recovered in Decode; DefaultMaxPixels 1<<28 lets a few bytes of header cost gigabytes, but that is documented), ogg page resync (many false OggS candidates cost up to 64 KiB of CRC each, linear amplification ~200x, not reported).
- Not reached: intl/plural, intl/reltime, intl/list, intl/displaynames, intl/collate weights/builder/iter, intl/internal/*, video/av1 block/residual/inter/intra/loopfilter/postfilter/grain/transform/mvpred.
- Notes not filed (unverified or by design): mp4 `parseMoof` applies default-base-is-moof (0x20000) even when base-data-offset-present is also set; mp4 Reader ignores empty edits (delay) so a late-starting track is not offset; ogg Reader.restart (Seek) is only reachable when no page of the stream has a granule <= target, and would drop non-default Reader.MaxPacket; matroska track numbers >= 2^31 become negative Track.ID on GOARCH=386.
