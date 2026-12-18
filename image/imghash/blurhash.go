package imghash

import (
	"errors"
	"image"
	"image/color"
	"math"
	"strings"
)

// DefaultMaxBlurHashPixels is the largest width×height DecodeBlurHash
// renders. BlurHash placeholders are meant to be decoded small (32×32 is
// typical) and scaled up.
const DefaultMaxBlurHashPixels = 1 << 22

var (
	// ErrBlurHash reports a malformed BlurHash string.
	ErrBlurHash = errors.New("imghash: invalid BlurHash")
	// ErrComponents reports a BlurHash component count outside 1 to 9.
	ErrComponents = errors.New("imghash: BlurHash components must be 1 to 9")
	// ErrEmpty reports an image with no pixels, or a non-positive size.
	ErrEmpty = errors.New("imghash: empty image")
	// ErrTooLarge reports a DecodeBlurHash size over
	// DefaultMaxBlurHashPixels.
	ErrTooLarge = errors.New("imghash: image too large")
)

const base83 = "0123456789ABCDEFGHIJKLMNOPQRSTUVWXYZabcdefghijklmnopqrstuvwxyz#$%*+,-.:;=?@[]^_{|}~"

var srgbToLinear [256]float64

func init() {
	for i := range srgbToLinear {
		v := float64(i) / 255
		if v <= 0.04045 {
			srgbToLinear[i] = v / 12.92
		} else {
			srgbToLinear[i] = math.Pow((v+0.055)/1.055, 2.4)
		}
	}
}

func linearToSRGB(v float64) int {
	if !(v > 0) { // also NaN
		return 0
	}
	v = math.Min(1, v)
	if v <= 0.0031308 {
		return int(v*12.92*255 + 0.5)
	}
	return int((1.055*math.Pow(v, 1/2.4)-0.055)*255 + 0.5)
}

func signPow(v, e float64) float64 { return math.Copysign(math.Pow(math.Abs(v), e), v) }

// EncodeBlurHash returns the BlurHash of img with xComponents by
// yComponents DCT components (each 1 to 9; 4 by 3 suits a landscape
// photo). The string is 6 + 2×(xComponents×yComponents−1) characters.
// Alpha is ignored. The work is proportional to the pixel count times
// the component count, so encode a thumbnail (100 pixels or so across is
// plenty) rather than a full-size photo.
func EncodeBlurHash(img image.Image, xComponents, yComponents int) (string, error) {
	if xComponents < 1 || xComponents > 9 || yComponents < 1 || yComponents > 9 {
		return "", ErrComponents
	}
	b := img.Bounds()
	w, h := b.Dx(), b.Dy()
	if w <= 0 || h <= 0 {
		return "", ErrEmpty
	}
	nx, ny := xComponents, yComponents
	cosX := make([]float64, nx*w)
	for i := 0; i < nx; i++ {
		for x := 0; x < w; x++ {
			cosX[i*w+x] = math.Cos(math.Pi * float64(i) * float64(x) / float64(w))
		}
	}
	f := make([]float64, nx*ny*3) // [j][i][rgb]
	cosY := make([]float64, ny)
	at := pixelReader(img)
	for y := 0; y < h; y++ {
		for j := range cosY {
			cosY[j] = math.Cos(math.Pi * float64(j) * float64(y) / float64(h))
		}
		for x := 0; x < w; x++ {
			r8, g8, b8, _ := at(b.Min.X+x, b.Min.Y+y)
			r, g, bl := srgbToLinear[r8], srgbToLinear[g8], srgbToLinear[b8]
			for j := 0; j < ny; j++ {
				for i := 0; i < nx; i++ {
					basis := cosY[j] * cosX[i*w+x]
					k := (j*nx + i) * 3
					f[k] += basis * r
					f[k+1] += basis * g
					f[k+2] += basis * bl
				}
			}
		}
	}
	scale := 1 / float64(w*h)
	for k := range f {
		if k < 3 {
			f[k] *= scale
		} else {
			f[k] *= 2 * scale
		}
	}

	var sb strings.Builder
	sb.Grow(4 + 2*nx*ny)
	put := func(v, digits int) {
		div := 1
		for i := 1; i < digits; i++ {
			div *= 83
		}
		for ; digits > 0; digits-- {
			sb.WriteByte(base83[(v/div)%83])
			div /= 83
		}
	}
	put((nx-1)+(ny-1)*9, 1)
	ac := f[3:]
	maxVal := 1.0
	if len(ac) > 0 {
		var actual float64
		for _, v := range ac {
			actual = math.Max(actual, math.Abs(v))
		}
		q := int(math.Max(0, math.Min(82, math.Floor(actual*166-0.5))))
		maxVal = float64(q+1) / 166
		put(q, 1)
	} else {
		put(0, 1)
	}
	put(linearToSRGB(f[0])<<16+linearToSRGB(f[1])<<8+linearToSRGB(f[2]), 4)
	quant := func(v float64) int {
		return int(math.Max(0, math.Min(18, math.Floor(signPow(v/maxVal, 0.5)*9+9.5))))
	}
	for k := 0; k < len(ac); k += 3 {
		put(quant(ac[k])*19*19+quant(ac[k+1])*19+quant(ac[k+2]), 2)
	}
	return sb.String(), nil
}

// decode83 decodes a base 83 number, or returns -1.
func decode83(s string) int {
	v := 0
	for i := 0; i < len(s); i++ {
		d := strings.IndexByte(base83, s[i])
		if d < 0 {
			return -1
		}
		v = v*83 + d
	}
	return v
}

// parseBlurHash checks s and returns its component counts.
func parseBlurHash(s string) (nx, ny int, err error) {
	if len(s) < 6 {
		return 0, 0, ErrBlurHash
	}
	size := decode83(s[:1])
	if size < 0 {
		return 0, 0, ErrBlurHash
	}
	nx, ny = size%9+1, size/9+1
	if len(s) != 4+2*nx*ny || !validChars(s) {
		return 0, 0, ErrBlurHash
	}
	return nx, ny, nil
}

func validChars(s string) bool {
	for i := 0; i < len(s); i++ {
		if strings.IndexByte(base83, s[i]) < 0 {
			return false
		}
	}
	return true
}

// BlurHashAverage returns the average colour stored in a BlurHash
// string, without decoding it: a one-colour placeholder.
func BlurHashAverage(hash string) (color.NRGBA, error) {
	if _, _, err := parseBlurHash(hash); err != nil {
		return color.NRGBA{}, err
	}
	v := decode83(hash[2:6])
	return color.NRGBA{uint8(v >> 16), uint8(v >> 8), uint8(v), 255}, nil
}

// DecodeBlurHash renders a BlurHash string as an opaque width×height
// image. punch scales the AC components to raise (above 1) or lower
// the contrast; 0 or less, NaN or +Inf means 1. Placeholders are usually decoded at
// 32×32 or so and scaled up by the UI. A size over
// DefaultMaxBlurHashPixels returns ErrTooLarge.
func DecodeBlurHash(hash string, width, height int, punch float64) (*image.NRGBA, error) {
	nx, ny, err := parseBlurHash(hash)
	if err != nil {
		return nil, err
	}
	if width <= 0 || height <= 0 {
		return nil, ErrEmpty
	}
	if width > DefaultMaxBlurHashPixels/height {
		return nil, ErrTooLarge
	}
	if !(punch > 0) || math.IsInf(punch, 1) { // also NaN
		punch = 1
	}
	maxVal := float64(decode83(hash[1:2])+1) / 166 * punch
	colors := make([]float64, nx*ny*3)
	dc := decode83(hash[2:6])
	colors[0] = srgbToLinear[(dc>>16)&255]
	colors[1] = srgbToLinear[(dc>>8)&255]
	colors[2] = srgbToLinear[dc&255]
	for i := 1; i < nx*ny; i++ {
		v := decode83(hash[4+2*i : 6+2*i])
		colors[i*3] = signPow(float64(v/(19*19)-9)/9, 2) * maxVal
		colors[i*3+1] = signPow(float64(v/19%19-9)/9, 2) * maxVal
		colors[i*3+2] = signPow(float64(v%19-9)/9, 2) * maxVal
	}
	cosX := make([]float64, nx*width)
	for i := 0; i < nx; i++ {
		for x := 0; x < width; x++ {
			cosX[i*width+x] = math.Cos(math.Pi * float64(x) * float64(i) / float64(width))
		}
	}
	cosY := make([]float64, ny)
	img := image.NewNRGBA(image.Rect(0, 0, width, height))
	for y := 0; y < height; y++ {
		for j := range cosY {
			cosY[j] = math.Cos(math.Pi * float64(y) * float64(j) / float64(height))
		}
		row := img.Pix[y*img.Stride:]
		for x := 0; x < width; x++ {
			var r, g, b float64
			for j := 0; j < ny; j++ {
				for i := 0; i < nx; i++ {
					basis := cosX[i*width+x] * cosY[j]
					k := (j*nx + i) * 3
					r += colors[k] * basis
					g += colors[k+1] * basis
					b += colors[k+2] * basis
				}
			}
			p := row[x*4 : x*4+4 : x*4+4]
			p[0], p[1], p[2], p[3] = uint8(linearToSRGB(r)), uint8(linearToSRGB(g)), uint8(linearToSRGB(b)), 255
		}
	}
	return img, nil
}
