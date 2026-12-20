//go:build !windows

package ocr

import (
	"context"
	"image"
)

// Windows is the Windows.Media.Ocr engine. See NewWindows.
type Windows struct{}

// NewWindows returns ErrUnsupported on this system.
func NewWindows(opt *Options) (*Windows, error) { return nil, ErrUnsupported }

// Recognize returns ErrUnsupported on this system.
func (*Windows) Recognize(ctx context.Context, img image.Image) ([]Line, error) {
	return nil, ErrUnsupported
}
