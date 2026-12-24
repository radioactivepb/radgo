package matroska

import (
	"bytes"
	"os"
	"testing"
	"time"

	"git.radon.win/radon/radgo/radlib/media"
)

// TestLacedTimes: the times of the frames in one block do not drift (#419).
// Each frame here has 1,024 samples at 48 kHz, 21 1/3 ms.
func TestLacedTimes(t *testing.T) {
	for name, extra := range map[string]func(w *ElementWriter){
		"samples": func(w *ElementWriter) {},
		"DefaultDuration": func(w *ElementWriter) {
			w.Uint(idDefaultDuration, 21333333)
		},
	} {
		tracks := []testTrack{{num: 1, codec: "A_AAC", private: []byte{0x11, 0x90}, extra: func(w *ElementWriter) {
			w.Master(idAudio, func(w *ElementWriter) {
				w.Float(idSamplingFrequency, 48000)
				w.Uint(idChannels, 2)
			})
			extra(w)
		}}}
		block := []byte{7, 0, 1, 2, 3, 4, 5, 6, 7} // 8 frames of one byte
		r := openMKV(t, buildMKVFlags(tracks, []testBlock{{1, 0, block}, {1, 171, block}}, 0x84))
		ps := readAll(t, r)
		if len(ps) != 16 {
			t.Fatalf("%s: %d packets", name, len(ps))
		}
		for i, p := range ps {
			start := int64(i / 8 * 171)
			want, next := start+(int64(i%8)*64+1)/3, start+(int64(i%8+1)*64+1)/3
			if p.PTS != want || p.DTS != want || p.Duration != next-want {
				t.Errorf("%s: packet %d has time %d and duration %d, want %d and %d", name, i, p.PTS, p.Duration, want, next-want)
			}
		}
	}
}

// TestSeekLacedVorbis: after a Seek the packets have the times they have in
// a read from the start (#419). testdata/laced.mka is ../ogg/testdata/sine.ogg
// from mkvmerge, with --cluster-length 300ms.
func TestSeekLacedVorbis(t *testing.T) {
	b, err := os.ReadFile("testdata/laced.mka")
	if err != nil {
		t.Fatal(err)
	}
	r := openMKV(t, b)
	want := readAll(t, r)
	blocks := map[int64]bool{}
	for _, p := range want {
		blocks[p.Pos] = true
	}
	if len(want) < 40 || len(blocks) > len(want)/4 {
		t.Fatalf("%d packets in %d blocks", len(want), len(blocks))
	}
	late := 0
	for at := time.Duration(0); at < 1200*time.Millisecond; at += 50 * time.Millisecond {
		if err := r.Seek(0, at); err != nil {
			t.Fatal(err)
		}
		got := readAll(t, r)
		if len(got) == 0 || len(got) > len(want) {
			t.Fatalf("Seek(%v): %d packets", at, len(got))
		}
		rest := want[len(want)-len(got):]
		if len(got) < len(want) {
			late++
		}
		for i, p := range got {
			if w := rest[i]; !bytes.Equal(p.Data, w.Data) || p.PTS != w.PTS || p.Duration != w.Duration {
				t.Errorf("Seek(%v): packet %d has time %v and duration %v, want %v and %v", at, i,
					media.ToDuration(p.PTS, 1e9), media.ToDuration(p.Duration, 1e9), media.ToDuration(w.PTS, 1e9), media.ToDuration(w.Duration, 1e9))
				break
			}
		}
	}
	if late < 10 {
		t.Errorf("only %d seeks away from the start", late)
	}
}
