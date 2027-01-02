package matroska

import (
	"bytes"
	"errors"
	"io"
	"io/fs"
	"os"
	"slices"
	"testing"

	"git.radon.win/radon/radgo/radlib/media"
)

// testdata/styled.mkv is made by ffmpeg 6.1.1: a blue picture, an ASS track
// and a font, which is media/subtitle/ass/testdata/sans-bold.ttf.
func TestAttachments(t *testing.T) {
	data, err := os.ReadFile("testdata/styled.mkv")
	if err != nil {
		t.Fatal(err)
	}
	font, err := os.ReadFile("../subtitle/ass/testdata/sans-bold.ttf")
	if err != nil {
		t.Fatal(err)
	}
	packets := func(r *Reader, each func()) (n int) {
		for {
			if _, err := r.ReadPacket(); err == io.EOF {
				return n
			} else if err != nil {
				t.Fatal(err)
			}
			n++
			each()
		}
	}
	r, err := NewReader(bytes.NewReader(data))
	if err != nil {
		t.Fatal(err)
	}
	all := packets(r, func() {})
	if r, err = NewReader(bytes.NewReader(data)); err != nil {
		t.Fatal(err)
	}
	want := []media.Attachment{{Name: "sans-bold.ttf", MediaType: "application/x-truetype-font", Size: int64(len(font))}}
	if got := r.Attachments(); !slices.Equal(got, want) {
		t.Fatalf("attachments %v, want %v", got, want)
	}
	// Reading it between packets loses none.
	if n := packets(r, func() {
		if got, err := r.ReadAttachment(0); err != nil || !bytes.Equal(got, font) {
			t.Fatalf("%d bytes, %v", len(got), err)
		}
	}); n != all {
		t.Errorf("%d packets, want %d", n, all)
	}
	for _, i := range []int{-1, 1} {
		if _, err := r.ReadAttachment(i); !errors.Is(err, fs.ErrNotExist) {
			t.Errorf("attachment %d: %v", i, err)
		}
	}
	// A stream has gone past them.
	if r, err = NewReader(io.MultiReader(bytes.NewReader(data))); err != nil {
		t.Fatal(err)
	}
	if got := r.Attachments(); got != nil {
		t.Errorf("a stream has %v", got)
	}
	// Cut off in the middle of the font.
	at := bytes.Index(data, font)
	if r, err = NewReader(bytes.NewReader(data)); err != nil {
		t.Fatal(err)
	}
	r.er = NewElementReader(bytes.NewReader(data[:at+1000]))
	if got := r.Attachments(); !slices.Equal(got, want) {
		t.Fatalf("attachments of half a file: %v", got)
	}
	if _, err := r.ReadAttachment(0); !errors.Is(err, io.ErrUnexpectedEOF) {
		t.Errorf("half a font: %v", err)
	}
}

// What a stranger can put there.
func TestAttachmentsHostile(t *testing.T) {
	element := func(id uint32, p []byte) []byte {
		w := ElementWriter{}
		w.Bytes(id, p)
		return w.Buf
	}
	list := func(body []byte) []media.Attachment {
		r := &Reader{er: NewElementReader(bytes.NewReader(element(idAttachments, body)))}
		return r.Attachments()
	}
	name, file := element(idFileName, []byte("a\xff.ttf\x00")), element(idFileData, []byte("x"))
	one := element(idAttachedFile, append(slices.Clone(name), file...))
	if got := list(bytes.Repeat(one, 3*DefaultMaxAttachments)); len(got) != DefaultMaxAttachments || got[0].Name != "a\uFFFD.ttf" {
		t.Errorf("%d attachments", len(got))
	}
	// Millions of empty elements, a name too long, no data, and sizes that
	// reach out of their parent.
	if got := list(append(bytes.Repeat(element(0xEC, nil), 1<<20), one...)); len(got) != 0 {
		t.Errorf("%d attachments behind empty elements", len(got))
	}
	long := element(idAttachedFile, append(element(idFileName, make([]byte, maxAttachedText+1)), file...))
	if got := list(append(append(element(idAttachedFile, name), long...), one...)); len(got) != 2 || got[0].Name != "" {
		t.Errorf("attachments %v", got)
	}
	out := slices.Clone(one)
	out[len(out)-2] = 0x90 // the size of the data
	if got := list(append(out, one...)); len(got) != 1 {
		t.Errorf("attachments %v", got)
	}
}
