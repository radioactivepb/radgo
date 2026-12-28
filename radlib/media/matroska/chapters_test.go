package matroska

import (
	"bytes"
	"io"
	"os"
	"testing"
	"time"

	"git.radon.win/radon/radgo/radlib/media"
	"git.radon.win/radon/radgo/radlib/media/subtitle"
)

// The file is made by ffmpeg 6.1.1 from its test sources: two sound tracks,
// two ASS subtitle tracks, the second one forced, two chapters.
func TestMetadata(t *testing.T) {
	data, err := os.ReadFile("testdata/chapters.mkv")
	if err != nil {
		t.Fatal(err)
	}
	r, err := NewReader(bytes.NewReader(data))
	if err != nil {
		t.Fatal(err)
	}
	tr := r.Tracks()
	if len(tr) != 5 || r.Title != "Movie Title" {
		t.Fatalf("%d tracks, title %q", len(tr), r.Title)
	}
	if tr[1].Codec != media.CodecAC3 || tr[1].Name != "Commentary" || tr[3].Codec != media.CodecASS || tr[3].Forced || !tr[4].Forced || tr[4].Language != "deu" {
		t.Errorf("tracks %+v", tr)
	}
	ch := r.Chapters()
	if len(ch) != 2 || ch[0].Title != "Intro" || ch[0].End != 400*time.Millisecond || ch[1].Title != "Główny" || ch[1].Start != 400*time.Millisecond || ch[1].Language != "und" {
		t.Errorf("chapters %+v", ch)
	}
	d, err := subtitle.NewDecoder(tr[3])
	if err != nil {
		t.Fatal(err)
	}
	var got []subtitle.Cue
	for {
		p, err := r.ReadPacket()
		if err == io.EOF {
			break
		}
		if err != nil {
			t.Fatal(err)
		}
		if p.Track == tr[3].ID {
			cues, err := d.Decode(p)
			if err != nil {
				t.Fatal(err)
			}
			got = append(got, cues...)
		}
	}
	if len(got) != 1 || got[0].Text != "hello world" || got[0].Start != 100*time.Millisecond || got[0].End != 500*time.Millisecond || len(got[0].Runs) != 2 || !got[0].Runs[1].Italic {
		t.Errorf("cues %+v", got)
	}
}

// A Chapters element after the clusters is found through the SeekHead, or
// when ReadPacket comes to it; a default edition goes before the first.
func TestChaptersAtTheEnd(t *testing.T) {
	var chap ElementWriter
	edition := func(title string, def uint64) {
		chap.Master(idEditionEntry, func(w *ElementWriter) {
			w.Uint(idEditionFlagDefault, def)
			w.Master(idChapterAtom, func(w *ElementWriter) {
				w.Uint(idChapterTimeStart, uint64(2*time.Second))
				w.Master(idChapterDisplay, func(w *ElementWriter) { w.String(idChapString, title) })
				w.Master(idChapterAtom, func(w *ElementWriter) {
					w.Uint(idChapterTimeStart, uint64(3*time.Second))
					w.Master(idChapterDisplay, func(w *ElementWriter) {
						w.String(idChapString, title+" inside")
						w.String(idChapLanguageIETF, "pt-BR")
					})
				})
			})
			w.Master(idChapterAtom, func(w *ElementWriter) {
				w.Uint(idChapterFlagHidden, 1)
				w.Uint(idChapterTimeStart, uint64(4*time.Second))
			})
		})
	}
	edition("first", 0)
	edition("chosen", 1)

	var w ElementWriter
	w.Master(idEBML, func(w *ElementWriter) { w.String(idDocType, "matroska") })
	w.Master(idSegment, func(w *ElementWriter) {
		var head ElementWriter
		head.Master(idTracks, func(w *ElementWriter) {
			w.Master(idTrackEntry, func(w *ElementWriter) {
				w.Uint(idTrackNumber, 1)
				w.Uint(idTrackType, 2)
				w.String(idCodecID, "A_OPUS")
			})
		})
		var cluster ElementWriter
		cluster.Master(idCluster, func(w *ElementWriter) {
			w.Uint(idTimestamp, 0)
			w.Bytes(idSimpleBlock, []byte{0x81, 0, 0, 0x80, 0xfc, 0xff, 0xfe})
		})
		// The SeekHead has the Chapters' place after the cluster.
		seek := func(pos uint64) []byte {
			var s ElementWriter
			s.Master(idSeekHead, func(w *ElementWriter) {
				w.Master(idSeek, func(w *ElementWriter) {
					w.Bytes(idSeekID, appendID(nil, idChapters))
					w.Bytes(idSeekPosition, []byte{byte(pos >> 8), byte(pos)})
				})
			})
			return s.Buf
		}
		pos := len(seek(0)) + len(head.Buf) + len(cluster.Buf)
		w.Buf = append(append(append(w.Buf, seek(uint64(pos))...), head.Buf...), cluster.Buf...)
		w.Bytes(idChapters, chap.Buf)
	})

	for _, seekable := range []bool{true, false} {
		var in io.Reader = bytes.NewReader(w.Buf)
		if !seekable {
			in = struct{ io.Reader }{in}
		}
		r, err := NewReader(in)
		if err != nil {
			t.Fatal(err)
		}
		before := len(r.Chapters())
		p, err := r.ReadPacket()
		if err != nil || len(p.Data) != 3 {
			t.Fatal(p, err)
		}
		if _, err := r.ReadPacket(); err != io.EOF {
			t.Fatal(err)
		}
		ch := r.Chapters()
		if seekable && before != 2 || !seekable && before != 0 {
			t.Errorf("seekable %v: %d chapters before reading", seekable, before)
		}
		if len(ch) != 2 || ch[0].Title != "chosen" || ch[0].Language != "eng" || ch[1].Title != "chosen inside" || ch[1].Language != "pt-BR" || ch[0].End != 3*time.Second {
			t.Errorf("seekable %v: %+v", seekable, ch)
		}
	}
}

func FuzzChapters(f *testing.F) {
	data, err := os.ReadFile("testdata/chapters.mkv")
	if err != nil {
		f.Fatal(err)
	}
	f.Add(data)
	f.Fuzz(func(t *testing.T, data []byte) {
		r, err := NewReaderOptions(bytes.NewReader(data), &ReaderOptions{MaxHeader: 1 << 20, MaxPacket: 1 << 20, MaxDecoded: 1 << 20})
		if err != nil {
			return
		}
		r.Chapters()
		for range 100 {
			if _, err := r.ReadPacket(); err != nil {
				break
			}
		}
		r.Chapters()
	})
}
