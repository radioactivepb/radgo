// Package jpegmeta reads the metadata of a JPEG file that the standard
// library's image/jpeg does not expose: the frame type (baseline,
// progressive, arithmetic), the embedded ICC profile (reassembled from its
// APP2 chunks), EXIF and XMP (APP1), the EXIF orientation, JFIF density and
// the Adobe APP14 color transform. Pixel decoding is left to image/jpeg,
// which handles baseline and progressive Huffman JPEGs.
//
// # Quick start
//
//	img, info, err := jpegmeta.Decode(f) // f is an open *os.File
//	if err != nil {
//		return err
//	}
//	fmt.Println(info.Orientation, info.Progressive, img.Bounds())
//
// # Status
//
// Stable: inside the v2 compatibility promise (API.md, "Stability and
// experimental packages").
package jpegmeta

import (
	"bufio"
	"bytes"
	"errors"
	"fmt"
	"image"
	"image/jpeg"
	"io"

	"git.radon.win/radon/radlib-go/v2/image/exif"
)

// ErrFormat reports data that is not a JPEG stream. A stream that ends
// before its first scan gives an error matching both ErrFormat and
// io.ErrUnexpectedEOF.
var ErrFormat = errors.New("jpegmeta: invalid JPEG")

var errTruncated = fmt.Errorf("%w: %w", ErrFormat, io.ErrUnexpectedEOF)

// ErrTooLarge reports an image whose frame header declares more pixels than
// Decode is allowed to allocate.
var ErrTooLarge = errors.New("jpegmeta: image too large")

// DefaultMaxPixels is the largest width times height Decode accepts. The
// standard library allocates the whole image from the frame header before
// it reads any data, so a 40-byte file can ask for gigabytes.
const DefaultMaxPixels = 1 << 26

// Info is what Parse found before the first scan.
type Info struct {
	Width, Height int
	Components    int
	Precision     int  // bits per sample, 8 or 12 (12 is not decodable by image/jpeg)
	Progressive   bool // SOF2, SOF6, SOF10 or SOF14
	Arithmetic    bool // SOF9 and up; image/jpeg cannot decode these
	Lossless      bool // SOF3, SOF7, SOF11 or SOF15
	SOF           int  // frame marker number, 0 to 15 (SOF0 = 0)

	JFIF            bool
	DensityUnit     int // 0 none (aspect ratio only), 1 dots per inch, 2 dots per cm
	XDensity        int
	YDensity        int
	Adobe           bool
	AdobeTransform  int    // 0 none (RGB/CMYK), 1 YCbCr, 2 YCCK; valid when Adobe
	ICC             []byte // complete profile, nil when absent or its chunks are inconsistent
	EXIF            []byte // TIFF structure without the "Exif\0\0" header
	XMP             []byte // the standard XMP packet; extended XMP (over 64 KB, in several segments) is not joined
	Orientation     int    // EXIF orientation 1-8, 1 when absent
	MaxSegmentBytes int    // largest marker segment seen, for callers that police size
}

const (
	maxICC = 1 << 26 // total ICC profile bytes accepted
)

// Parse reads markers up to the first scan (SOS) and returns the metadata.
// It reads only as much of r as it needs.
func Parse(r io.Reader) (*Info, error) {
	br, ok := r.(io.ByteReader)
	if !ok {
		b := bufio.NewReader(r)
		br, r = b, b
	}
	var hdr [2]byte
	if _, err := io.ReadFull(r, hdr[:]); err != nil || hdr != [2]byte{0xFF, 0xD8} {
		return nil, ErrFormat
	}
	info := &Info{Orientation: 1}
	var icc [][]byte
	iccCount, iccTotal := 0, 0
	iccBad := false
	for {
		// next marker, skipping fill bytes
		c, err := br.ReadByte()
		if err != nil {
			return finish(info, icc, iccCount, iccBad, errTruncated)
		}
		if c != 0xFF {
			return finish(info, icc, iccCount, iccBad, ErrFormat)
		}
		m := byte(0xFF)
		for m == 0xFF {
			if m, err = br.ReadByte(); err != nil {
				return finish(info, icc, iccCount, iccBad, errTruncated)
			}
		}
		if m == 0x01 || (m >= 0xD0 && m <= 0xD7) || m == 0x00 {
			continue // standalone markers
		}
		if m == 0xD9 { // EOI before any scan
			return finish(info, icc, iccCount, iccBad, ErrFormat)
		}
		var lb [2]byte
		if _, err := io.ReadFull(r, lb[:]); err != nil {
			return finish(info, icc, iccCount, iccBad, errTruncated)
		}
		n := int(lb[0])<<8 | int(lb[1]) - 2
		if n < 0 {
			return finish(info, icc, iccCount, iccBad, ErrFormat)
		}
		if n > info.MaxSegmentBytes {
			info.MaxSegmentBytes = n
		}
		if m == 0xDA { // SOS: metadata ends here
			if info.Width == 0 && info.Components == 0 {
				return finish(info, icc, iccCount, iccBad, ErrFormat)
			}
			return finish(info, icc, iccCount, iccBad, nil)
		}
		seg := make([]byte, n)
		if _, err := io.ReadFull(r, seg); err != nil {
			return finish(info, icc, iccCount, iccBad, errTruncated)
		}
		switch {
		case m >= 0xC0 && m <= 0xCF && m != 0xC4 && m != 0xC8 && m != 0xCC:
			if info.Components != 0 || len(seg) < 6 {
				break // only the first frame header counts
			}
			sof := int(m - 0xC0)
			info.SOF = sof
			info.Precision = int(seg[0])
			info.Height = int(seg[1])<<8 | int(seg[2])
			info.Width = int(seg[3])<<8 | int(seg[4])
			info.Components = int(seg[5])
			info.Progressive = sof&3 == 2
			info.Lossless = sof&3 == 3
			info.Arithmetic = sof >= 9
		case m == 0xE0 && len(seg) >= 12 && string(seg[:5]) == "JFIF\x00":
			info.JFIF = true
			info.DensityUnit = int(seg[7])
			info.XDensity = int(seg[8])<<8 | int(seg[9])
			info.YDensity = int(seg[10])<<8 | int(seg[11])
		case m == 0xE1 && info.EXIF == nil && len(seg) >= 6 && string(seg[:6]) == "Exif\x00\x00":
			info.EXIF = seg[6:]
		case m == 0xE1 && info.XMP == nil && bytes.HasPrefix(seg, []byte("http://ns.adobe.com/xap/1.0/\x00")):
			info.XMP = seg[29:]
		case m == 0xE2 && len(seg) >= 14 && string(seg[:12]) == "ICC_PROFILE\x00":
			seq, cnt := int(seg[12]), int(seg[13])
			if iccCount == 0 {
				iccCount = cnt
				icc = make([][]byte, cnt)
			}
			if cnt != iccCount || seq < 1 || seq > cnt || icc[seq-1] != nil {
				iccBad = true
				break
			}
			iccTotal += len(seg) - 14
			if iccTotal > maxICC {
				iccBad = true
				break
			}
			icc[seq-1] = seg[14:]
		case m == 0xEE && len(seg) >= 12 && string(seg[:5]) == "Adobe":
			info.Adobe = true
			info.AdobeTransform = int(seg[11])
		}
	}
}

func finish(info *Info, icc [][]byte, count int, bad bool, err error) (*Info, error) {
	if !bad && count > 0 {
		var p []byte
		for _, c := range icc {
			if c == nil {
				p = nil
				break
			}
			p = append(p, c...)
		}
		info.ICC = p
	}
	if info.EXIF != nil {
		if d, e := exif.Parse(info.EXIF); e == nil {
			info.Orientation = d.Orientation()
		}
	}
	if err != nil {
		return nil, err
	}
	return info, nil
}

// Decode reads a whole JPEG, returning the image from image/jpeg (as
// stored, not rotated: pass Info.Orientation to exif.Orient for display)
// and its metadata. It refuses images of more than DefaultMaxPixels with
// ErrTooLarge. It reads all of r into memory; wrap r in an io.LimitReader
// to bound that. It is (&Decoder{}).Decode.
//
// Errors: Parse's errors (no Info), and with a non-nil Info, ErrTooLarge
// or image/jpeg's jpeg.FormatError or jpeg.UnsupportedError for a stream
// whose metadata parsed but whose image data image/jpeg cannot decode
// (12-bit, arithmetic-coded and lossless JPEGs among them).
func Decode(r io.Reader) (image.Image, *Info, error) {
	return new(Decoder).Decode(r)
}

// DecodeMax is Decode with a limit of maxPixels (width times height of the
// frame header) in place of DefaultMaxPixels. maxPixels of zero or less
// means DefaultMaxPixels.
//
// Deprecated: use Decoder.Decode, as for the other image decoders.
func DecodeMax(r io.Reader, maxPixels int) (image.Image, *Info, error) {
	if maxPixels <= 0 {
		maxPixels = DefaultMaxPixels
	}
	return (&Decoder{MaxPixels: maxPixels}).Decode(r)
}

// Decoder holds decoding options. The zero value is ready to use, and a
// Decoder may be used by several goroutines at once.
type Decoder struct {
	// MaxPixels bounds width*height of the frame header, which decides
	// what image/jpeg allocates before it reads any data. The limit is
	// inclusive. Zero means DefaultMaxPixels. A negative value means no
	// limit, for trusted input only: a 40-byte file can then ask for
	// gigabytes.
	MaxPixels int
}

// Decode is the package-level Decode with d's limit.
func (d *Decoder) Decode(r io.Reader) (image.Image, *Info, error) {
	maxPixels := int64(d.MaxPixels)
	if maxPixels == 0 {
		maxPixels = DefaultMaxPixels
	}
	b, err := io.ReadAll(r)
	if err != nil {
		return nil, nil, err
	}
	info, err := Parse(bytes.NewReader(b))
	if err != nil {
		return nil, nil, err
	}
	if maxPixels > 0 && int64(info.Width)*int64(info.Height) > maxPixels {
		return nil, info, ErrTooLarge
	}
	img, err := jpeg.Decode(bytes.NewReader(b))
	if err != nil {
		return nil, info, err
	}
	return img, info, nil
}
