package jxl

import (
	"errors"
	"fmt"
	"runtime"

	"git.radon.win/radon/radgo/radlib/internal/errs"
)

var (
	// ErrFormat reports data that is damaged, cut short or no JPEG XL
	// picture.
	ErrFormat = errors.New("jxl: invalid data")
	// ErrTooLarge reports a picture or frame over Decoder.MaxPixels, or (from
	// DecodeAll) frames over MaxTotalPixels together.
	ErrTooLarge = errors.New("jxl: image too large")
	// ErrUnsupported reports valid data that this package does not decode. It
	// matches errors.ErrUnsupported.
	ErrUnsupported = errs.Unsupported("jxl: unsupported feature")
	// ErrNoJPEG is the error of JPEG for a file that was not made of a JPEG
	// without loss.
	ErrNoJPEG = errors.New("jxl: not made of a JPEG")
)

// failure is what the decoder panics with; catch makes it an error.
type failure struct{ err error }

func fail(format string, args ...any) {
	panic(failure{fmt.Errorf("%w: "+format, append([]any{ErrFormat}, args...)...)})
}

func refuse(what string) { panic(failure{fmt.Errorf("%w: %s", ErrUnsupported, what)}) }

func tooLarge(format string, args ...any) {
	panic(failure{fmt.Errorf("%w: "+format, append([]any{ErrTooLarge}, args...)...)})
}

// catch sets err if there is a panic of this package or of the runtime, such as
// an index out of range, which should not happen.
func catch(err *error) {
	switch p := recover().(type) {
	case nil:
	case failure:
		*err = p.err
	case runtime.Error:
		*err = fmt.Errorf("%w: internal error: %v", ErrFormat, p)
	default:
		panic(p)
	}
}
