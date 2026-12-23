package window

import (
	"bytes"
	"encoding/binary"
	"image"
	"image/png"
	"slices"
	"testing"
)

// buildFileGroup is a FILEGROUPDESCRIPTORW with the given names, each
// file with flags, attributes and size.
func buildFileGroup(flags, attrs uint32, size uint64, names ...string) []byte {
	le := binary.LittleEndian
	b := le.AppendUint32(nil, uint32(len(names)))
	for _, n := range names {
		d := make([]byte, fileDescSize)
		le.PutUint32(d, flags)
		le.PutUint32(d[fileDescAttrs:], attrs)
		le.PutUint32(d[fileDescSizeHi:], uint32(size>>32))
		le.PutUint32(d[fileDescSizeHi+4:], uint32(size))
		copy(d[fileDescName:], utf16Bytes(n))
		b = append(b, d...)
	}
	return b
}

func TestParseVirtualFile(t *testing.T) {
	const chrome = 0x8000 // the flags Chrome 159 sends: FD_LINKUI
	for _, c := range []struct {
		what string
		mem  []byte
		want virtualFile
		ok   bool
	}{
		{"Chrome's", buildFileGroup(chrome, 0, 0, "picture.png"), virtualFile{"picture.png", -1}, true},
		{"with a size", buildFileGroup(fdFileSize, 0, 1234, "a.b.jpg"), virtualFile{"a.b.jpg", 1234}, true},
		{"longer memory", append(buildFileGroup(0, 0, 0, "ü.gif"), 1, 2, 3), virtualFile{"ü.gif", -1}, true},
		{"a name that fills its field", buildFileGroup(0, 0, 0, string(bytes.Repeat([]byte("a"), 260))), virtualFile{string(bytes.Repeat([]byte("a"), 260)), -1}, true},
		{"a size over the limit", buildFileGroup(fdFileSize, 0, 1<<40, "a.png"), virtualFile{}, false},
		{"a folder", buildFileGroup(fdAttributes, fileAttrDir, 0, "a.png"), virtualFile{}, false},
		{"no name", buildFileGroup(0, 0, 0, ""), virtualFile{}, false},
		{"two files", buildFileGroup(0, 0, 0, "a.png", "b.png"), virtualFile{}, false},
		{"no files", buildFileGroup(0, 0, 0), virtualFile{}, false},
		{"nothing", nil, virtualFile{}, false},
		{"cut short", buildFileGroup(0, 0, 0, "a.png")[:595], virtualFile{}, false},
	} {
		if got, ok := parseVirtualFile(c.mem); got != c.want || ok != c.ok {
			t.Errorf("%s: %+v %v, want %+v %v", c.what, got, ok, c.want, c.ok)
		}
	}
}

func TestPictureTypes(t *testing.T) {
	for name, want := range map[string][]string{
		"a.png":          {MimeHTML, MimePNG},
		"photo.JPG":      {MimeHTML, "image/jpeg", MimePNG},
		"photo.jfif":     {MimeHTML, "image/jpeg", MimePNG},
		"x.gif":          {MimeHTML, "image/gif", MimePNG},
		"x.webp":         {MimeHTML, "image/webp", MimePNG},
		"x.svg":          {MimeHTML, "image/svg+xml"},
		"report.pdf":     {MimeHTML},
		"png":            {MimeHTML},
		"picture.png.":   {MimeHTML},
		"picture.png/..": {MimeHTML},
		"":               {MimeHTML},
	} {
		if got := addPictureTypes([]string{MimeHTML}, virtualFile{name: name}.mime()); !slices.Equal(got, want) {
			t.Errorf("%q: %q, want %q", name, got, want)
		}
	}
	// A type the source offers as a format of its own is listed once.
	if got, want := addPictureTypes([]string{MimePNG, MimeHTML}, "image/jpeg"), []string{MimePNG, MimeHTML, "image/jpeg"}; !slices.Equal(got, want) {
		t.Errorf("beside a PNG: %q, want %q", got, want)
	}
}

func TestDecodePicture(t *testing.T) {
	var p bytes.Buffer
	if err := png.Encode(&p, image.NewGray(image.Rect(0, 0, 3, 2))); err != nil {
		t.Fatal(err)
	}
	other := []byte("a picture of another type")
	decode := func(b []byte) (image.Image, bool) {
		if !bytes.Equal(b, other) {
			return nil, false
		}
		return image.NewGray(image.Rect(0, 0, 7, 5)), true
	}
	for _, c := range []struct {
		what, picture, want string
		mem                 []byte
		w                   int  // the PNG's width, or
		same, ok            bool // the bytes as they were
	}{
		{"a PNG", MimePNG, MimePNG, p.Bytes(), 3, true, true},
		{"a JPEG as it is", "image/jpeg", "image/jpeg", other, 0, true, true},
		{"a JPEG as a PNG", "image/jpeg", MimePNG, other, 7, false, true},
		{"a JPEG named .png", MimePNG, MimePNG, other, 7, false, true},
		{"a PNG named .jpg", "image/jpeg", MimePNG, p.Bytes(), 3, true, true},
		{"not a picture", "image/jpeg", MimePNG, []byte("<html>"), 0, false, false},
		{"empty", MimePNG, MimePNG, nil, 0, false, false},
		{"another type", "image/jpeg", "image/gif", other, 0, false, false},
	} {
		got, ok := decodePicture(c.picture, c.want, c.mem, decode)
		if ok != c.ok || c.same && !bytes.Equal(got, c.mem) {
			t.Errorf("%s: %d bytes, %v", c.what, len(got), ok)
		}
		if c.w != 0 {
			if cfg, err := png.DecodeConfig(bytes.NewReader(got)); err != nil || cfg.Width != c.w {
				t.Errorf("%s: %d wide (%v), want %d", c.what, cfg.Width, err, c.w)
			}
		}
		if ok && len(got) > 0 && &got[0] == &c.mem[0] {
			t.Errorf("%s: keeps the source's memory", c.what)
		}
	}
	if got := (virtualFile{size: 4}).contents([]byte("data\x00\x00")); string(got) != "data" {
		t.Errorf("contents with a size: %q", got)
	}
	for _, size := range []int64{-1, 9} {
		if got := (virtualFile{size: size}).contents([]byte("data")); string(got) != "data" {
			t.Errorf("contents with size %d: %q", size, got)
		}
	}
}

// An image dragged out with no file of its own is written as one (#119).
func TestDragImageFile(t *testing.T) {
	one := []byte{1}
	for _, c := range []struct {
		data      map[string][]byte
		mime, ext string
	}{
		{map[string][]byte{"text/plain": one}, "", ""},
		{map[string][]byte{"image/jpeg": one, "Image/PNG; x=y": one}, "Image/PNG; x=y", "png"},
		{map[string][]byte{"image/webp": one, "image/jpeg": one, "image/gif": one, "text/plain": one}, "image/gif", "gif"},
		{map[string][]byte{"image/png": nil, "image/svg+xml": one}, "image/svg+xml", "svg"},
		{map[string][]byte{"image/x-unknown": one}, "", ""},
		{map[string][]byte{"image/png": one, "text/uri-list": []byte("https://example.com/")}, "", ""},
	} {
		for range 10 { // map order
			if m, e := dragImageFile(c.data); m != c.mime || e != c.ext {
				t.Fatalf("%v: %q %q, want %q %q", c.data, m, e, c.mime, c.ext)
			}
		}
	}
	for _, p := range pictureTypes {
		if got := (virtualFile{name: "image." + pictureExt(p.mime)}).mime(); got != p.mime {
			t.Errorf("%s: written as a name of %q", p.mime, got)
		}
	}
}
