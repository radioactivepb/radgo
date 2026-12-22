package window

import (
	"bytes"
	"encoding/binary"
	"image"
	"slices"
	"strings"
)

// A picture dragged as a file that is not on disk (radgo #65). Edge and
// Chrome drag a picture as its link and HTML, with the picture itself
// only as a virtual file: its name in FileGroupDescriptorW, its bytes in
// FileContents. A drag of exactly one such file with the name of a
// picture is offered under the type that name stands for, and as
// image/png too when it can be converted. Mail apps and zip folders drag
// their files this way as well. Other virtual files are not offered. No
// Win32 calls, as in winformats.go.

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

// parseVirtualFile reads a FILEGROUPDESCRIPTORW that describes exactly
// one file, and reports false for any other, a folder or malformed data.
func parseVirtualFile(mem []byte) (virtualFile, bool) {
	le := binary.LittleEndian
	if len(mem) < 4+fileDescSize || le.Uint32(mem) != 1 {
		return virtualFile{}, false
	}
	d := mem[4 : 4+fileDescSize]
	flags := le.Uint32(d)
	if flags&fdAttributes != 0 && le.Uint32(d[fileDescAttrs:])&fileAttrDir != 0 {
		return virtualFile{}, false
	}
	f := virtualFile{name: utf16Text(d[fileDescName:]), size: -1}
	if flags&fdFileSize != 0 {
		n := uint64(le.Uint32(d[fileDescSizeHi:]))<<32 | uint64(le.Uint32(d[fileDescSizeHi+4:]))
		if n > maxDropMem {
			return virtualFile{}, false
		}
		f.size = int64(n)
	}
	if f.name == "" {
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

// mime is the picture type a virtual file's name stands for, "" when it
// is not a picture. The list is fixed: the types Windows has for names
// are settings any program can change.
func (f virtualFile) mime() string {
	i := strings.LastIndexByte(f.name, '.')
	if i < 0 {
		return ""
	}
	switch strings.ToLower(f.name[i+1:]) {
	case "png":
		return MimePNG
	case "jpg", "jpeg", "jpe", "jfif":
		return "image/jpeg"
	case "gif":
		return "image/gif"
	case "webp":
		return "image/webp"
	case "avif":
		return "image/avif"
	case "bmp":
		return "image/bmp"
	case "svg":
		return "image/svg+xml"
	case "tif", "tiff":
		return "image/tiff"
	}
	return ""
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
