package ocr

import (
	"context"
	"errors"
	"fmt"
	"image"
	"reflect"
	"strings"

	"git.radon.win/radon/radgo/radlib/internal/errs"
)

// Errors returned by the engines.
var (
	// ErrUnsupported is returned by NewWindows on systems without
	// Windows.Media.Ocr, and when no OCR language is installed.
	ErrUnsupported = errs.Unsupported("ocr: engine not available on this system")
	// ErrTooLarge is returned for images over Options.MaxPixels.
	ErrTooLarge = errors.New("ocr: image too large")
	// ErrModel is returned when the embedded model cannot be loaded.
	ErrModel = errors.New("ocr: bad model")
)

// DefaultMaxPixels is the default limit on input size: 2²⁷ pixels.
const DefaultMaxPixels = 1 << 27

// Engine reads lines of text from an image.
type Engine interface {
	// Recognize returns the lines of text found in img, top to bottom.
	Recognize(ctx context.Context, img image.Image) ([]Line, error)
}

// Word is a run of characters without spaces.
type Word struct {
	Text string
	// Bounds is the word's box in image pixels.
	Bounds image.Rectangle
	// Confidence is between 0 and 1, or -1 when the engine does not
	// report one.
	Confidence float64
	// Chars are the character boxes, when the engine reports them (one
	// per rune of Text).
	Chars []image.Rectangle
}

// Line is a line of words.
type Line struct {
	Words []Word
	// Bounds is the line's box in image pixels.
	Bounds image.Rectangle
	// CapHeight is the height of capital letters in pixels, and
	// Baseline the y coordinate of the baseline; zero when unknown.
	CapHeight, Baseline float64
}

var errNilImage = errors.New("ocr: nil image")

// checkImage validates img before an engine reads it: it must be
// non-nil (nor a nil pointer such as (*image.Gray)(nil)), at most limit pixels (each side is checked before the sides
// are multiplied, so giant bounds cannot wrap), and a *image.Gray must
// hold every pixel its Rect and Stride promise. It returns img's
// bounds.
func checkImage(img image.Image, limit int) (image.Rectangle, error) {
	if img == nil {
		return image.Rectangle{}, errNilImage
	}
	if v := reflect.ValueOf(img); v.Kind() == reflect.Pointer && v.IsNil() {
		return image.Rectangle{}, errNilImage
	}
	b := img.Bounds()
	w, h := b.Dx(), b.Dy()
	if w <= 0 || h <= 0 {
		return image.Rectangle{}, nil
	}
	if w > limit || h > limit || h > limit/w {
		return b, fmt.Errorf("%w: %dx%d", ErrTooLarge, w, h)
	}
	if g, ok := img.(*image.Gray); ok {
		if g.Stride < w || len(g.Pix) < w || h-1 > (len(g.Pix)-w)/g.Stride {
			return b, errors.New("ocr: malformed *image.Gray (Pix shorter than Rect and Stride need)")
		}
	}
	return b, nil
}

// Text joins the words with single spaces.
func (l Line) Text() string {
	s := make([]string, len(l.Words))
	for i, w := range l.Words {
		s[i] = w.Text
	}
	return strings.Join(s, " ")
}
