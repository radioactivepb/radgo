package window

import (
	"bytes"
	"encoding/binary"
	"image"
	"math"
	"slices"
	"strings"
)

// A picture dragged as a file that is not on disk (radgo #65). Edge and
// Chrome drag a picture as its link and HTML, with the picture itself
// only as a virtual file: its name in FileGroupDescriptorW, its bytes in
// FileContents. A drag of exactly one such file with the name of a
// picture is offered under the type that name stands for, and as
// image/png too when it can be converted. Mail apps and zip folders drag
// their files this way as well. Virtual files are offered as files too,
// unless there is a link (winfiles.go). No Win32 calls, as in
// winformats.go.

// Registered clipboard format names of virtual files (shlobj.h).
const (
	fmtFileGroup    = "FileGroupDescriptorW" // CFSTR_FILEDESCRIPTORW
	fmtFileContents = "FileContents"         // CFSTR_FILECONTENTS, with the file's index as lindex
)

// FILEGROUPDESCRIPTORW is a 32-bit count and that many FILEDESCRIPTORW
// (shlobj.h), whose fields have no padding on any architecture.
const (
	fileDescSize   = 592
	fileDescAttrs  = 36 // dwFileAttributes
	fileDescSizeHi = 64 // nFileSizeHigh, then nFileSizeLow
	fileDescName   = 72 // cFileName, 260 UTF-16 units
	fdAttributes   = 0x04
	fdFileSize     = 0x40
	fileAttrDir    = 0x10
)

// virtualFile is one file of a FILEGROUPDESCRIPTORW.
type virtualFile struct {
	name string
	size int64 // -1 when the source does not say
}

// parseFileDesc reads one FILEDESCRIPTORW, which is fileDescSize bytes.
func parseFileDesc(d []byte) (f virtualFile, dir bool) {
	le := binary.LittleEndian
	flags := le.Uint32(d)
	dir = flags&fdAttributes != 0 && le.Uint32(d[fileDescAttrs:])&fileAttrDir != 0
	f = virtualFile{name: utf16Text(d[fileDescName:fileDescSize]), size: -1}
	if flags&fdFileSize != 0 {
		n := uint64(le.Uint32(d[fileDescSizeHi:]))<<32 | uint64(le.Uint32(d[fileDescSizeHi+4:]))
		f.size = int64(min(n, math.MaxInt64))
	}
	return f, dir
}

// parseVirtualFile reads a FILEGROUPDESCRIPTORW that describes exactly
// one file, and reports false for any other, a folder or malformed data.
func parseVirtualFile(mem []byte) (virtualFile, bool) {
	if len(mem) < 4+fileDescSize || binary.LittleEndian.Uint32(mem) != 1 {
		return virtualFile{}, false
	}
	f, dir := parseFileDesc(mem[4:])
	if dir || f.name == "" || f.size > maxDropMem {
		return virtualFile{}, false
	}
	return f, true
}

// contents is the file's bytes from the block or stream they came in.
// Global memory can be longer than the file, which only the size in the
// descriptor tells.
func (f virtualFile) contents(mem []byte) []byte {
	if f.size >= 0 && f.size < int64(len(mem)) {
		return mem[:f.size]
	}
	return mem
}

// pictureTypes is the picture types that have a file name, and those names'
// extensions, the first being the one a file is written with. The list is
// fixed: the types Windows has for names are settings any program can
// change.
var pictureTypes = []struct {
	mime string
	exts []string
}{
	{MimePNG, []string{"png"}},
	{"image/jpeg", []string{"jpg", "jpeg", "jpe", "jfif"}},
	{"image/gif", []string{"gif"}},
	{"image/webp", []string{"webp"}},
	{"image/avif", []string{"avif"}},
	{"image/jxl", []string{"jxl"}},
	{"image/bmp", []string{"bmp"}},
	{"image/svg+xml", []string{"svg"}},
	{"image/tiff", []string{"tif", "tiff"}},
}

// mime is the picture type a virtual file's name stands for, "" when it
// is not a picture.
func (f virtualFile) mime() string {
	i := strings.LastIndexByte(f.name, '.')
	if i < 0 {
		return ""
	}
	ext := strings.ToLower(f.name[i+1:])
	for _, t := range pictureTypes {
		if slices.Contains(t.exts, ext) {
			return t.mime
		}
	}
	return ""
}

// pictureExt is the extension a picture of type mime is written with, ""
// for a type without one. Case and parameters of mime do not matter.
func pictureExt(mime string) string {
	base, _, _ := strings.Cut(mime, ";")
	base = strings.TrimSpace(base)
	for _, t := range pictureTypes {
		if strings.EqualFold(t.mime, base) {
			return t.exts[0]
		}
	}
	return ""
}

// dragImageFile picks the image a drag out also offers as a file, and the
// file's extension: PNG first, then the other types in alphabetical
// order. "" when there is none, or the drag has a text/uri-list and so
// files or a link of its own. As on macOS.
func dragImageFile(data map[string][]byte) (mime, ext string) {
	for m, b := range data {
		if isURIList(m) {
			return "", ""
		}
		e := pictureExt(m)
		if e == "" || len(b) == 0 {
			continue
		}
		isPNG, have := e == "png", ext == "png"
		if mime == "" || isPNG && !have || isPNG == have && m < mime {
			mime, ext = m, e
		}
	}
	return mime, ext
}

// addPictureTypes adds the types of a dragged virtual picture to those
// of the other formats, last: its own type, then image/png when the
// picture can be converted.
func addPictureTypes(mimes []string, picture string) []string {
	add := []string{picture}
	switch picture {
	case "":
		return mimes
	case "image/jpeg", "image/gif", "image/webp":
		add = append(add, MimePNG)
	}
	for _, m := range add {
		if !slices.Contains(mimes, m) {
			mimes = append(mimes, m)
		}
	}
	return mimes
}

// decodePicture is the contents of a virtual picture as the type the app
// took: the file as it is for its own type, and always a PNG for
// image/png. decode decodes the other pictures (dragpic.Decode). It never
// keeps mem.
func decodePicture(picture, want string, mem []byte, decode func([]byte) (image.Image, bool)) ([]byte, bool) {
	isPNG := bytes.HasPrefix(mem, []byte("\x89PNG\r\n\x1a\n"))
	switch {
	case len(mem) == 0:
		return nil, false
	case want == MimePNG && !isPNG:
		// Also a file with the wrong name.
		img, ok := decode(mem)
		if !ok {
			return nil, false
		}
		return pngCapped(img, maxDropMem)
	case want == MimePNG || want == picture:
		return bytes.Clone(mem), true
	}
	return nil, false
}
