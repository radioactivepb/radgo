// Package dragpic decodes the pictures a browser drags out as files.
//
// It is a package of its own because it links the JPEG, GIF and WebP
// decoders and registers them with package image, which only the systems
// that need it should pay for (radgo #65: Windows).
package dragpic

import (
	"bytes"
	"image"
	"image/gif"

	"git.radon.win/radon/radgo/radlib/image/exif"
	"git.radon.win/radon/radgo/radlib/image/jpegmeta"
	"git.radon.win/radon/radgo/radlib/image/webp"
)

// A small file can hold a picture that takes gigabytes or minutes to
// decode, and the app's windows stand still meanwhile.
const (
	maxPixels = 1 << 24
	// maxScans bounds the passes of a progressive JPEG, each of which can
	// cover the whole picture. Encoders write about ten.
	maxScans = 50
)

// Decode decodes a JPEG, upright as its EXIF orientation says, or the
// first picture of a GIF or WebP, going by the data and not by a name.
// It reports false for other data, for more than 2^24 pixels and for a
// JPEG of more than 50 scans. A large photo takes about half a second.
func Decode(b []byte) (img image.Image, ok bool) {
	// The bytes come from a web page, and a panic here would end the app.
	defer func() {
		if recover() != nil {
			img, ok = nil, false
		}
	}()
	switch {
	case bytes.HasPrefix(b, []byte("\xff\xd8")):
		// In the picture's own data 0xff is never followed by 0xda, so
		// these are its scans, and at most a few chance ones in metadata.
		if bytes.Count(b, []byte("\xff\xda")) > maxScans {
			return nil, false
		}
		d := jpegmeta.Decoder{MaxPixels: maxPixels}
		img, info, err := d.Decode(bytes.NewReader(b))
		if err != nil {
			return nil, false
		}
		return exif.Orient(img, info.Orientation), true
	case bytes.HasPrefix(b, []byte("GIF8")):
		c, err := gif.DecodeConfig(bytes.NewReader(b))
		if err != nil || int64(c.Width)*int64(c.Height) > maxPixels {
			return nil, false
		}
		img, err := gif.Decode(bytes.NewReader(b))
		return img, err == nil
	case bytes.HasPrefix(b, []byte("RIFF")):
		d := webp.Decoder{MaxPixels: maxPixels}
		img, _, err := d.DecodeImage(b)
		return img, err == nil
	}
	return nil, false
}
