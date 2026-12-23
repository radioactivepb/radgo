package window

// Values of Windows' font smoothing settings (SystemParametersInfo's
// SPI_GETFONTSMOOTHINGTYPE and SPI_GETFONTSMOOTHINGORIENTATION) and of
// DEVMODEW's dmDisplayOrientation.
const (
	feFontSmoothingClearType      = 2
	feFontSmoothingOrientationRGB = 1
	dmdoDefault                   = 0
	dmdo180                       = 2
)

// winSubpixel is Window.Subpixel on Windows: the stripe order set for
// ClearType, as seen on a screen turned by rotation, or none when text
// smoothing or ClearType is off or the stripes lie across.
func winSubpixel(smoothing bool, kind, orientation, rotation uint32) Subpixel {
	if !smoothing || kind != feFontSmoothingClearType {
		return SubpixelNone
	}
	rgb := orientation == feFontSmoothingOrientationRGB
	switch rotation {
	case dmdoDefault:
	case dmdo180:
		rgb = !rgb
	default:
		return SubpixelNone
	}
	if rgb {
		return SubpixelRGB
	}
	return SubpixelBGR
}
