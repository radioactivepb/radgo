package pdf

import (
	"bytes"
	"context"
	"encoding/binary"
	"errors"
	"fmt"
	"image"
	"image/color"
	"image/jpeg"
	"io"
	"math"
	"sync"

	"git.radon.win/radon/radgo/radlib/image/jbig2"
	"git.radon.win/radon/radgo/radlib/image/jpx"
	"git.radon.win/radon/radgo/radlib/internal/errs"
	"git.radon.win/radon/radgo/radlib/internal/jpegrecode"
)

// DefaultMaxImagePixels is the largest width times height of an image
// that Reader.DecodeImage decodes when ImageOptions.MaxPixels is zero:
// 2^26 pixels.
const DefaultMaxImagePixels = 1 << 26

// ErrUnsupportedImage is wrapped by the errors of Reader.DecodeImage for a
// valid image that it cannot decode, such as one in a Separation or Lab
// colour space or a 12-bit JPEG. It matches errors.ErrUnsupported. An
// image filter without a decoder is an *UnsupportedFilterError instead,
// which matches errors.ErrUnsupported too.
var ErrUnsupportedImage = errs.Unsupported("pdf: unsupported image")

// Is reports whether target is errors.ErrUnsupported.
func (e *UnsupportedFilterError) Is(target error) bool { return target == errors.ErrUnsupported }

// ImageOptions configure Reader.DecodeImage. A nil *ImageOptions means all
// defaults.
type ImageOptions struct {
	// MaxPixels bounds width times height of the image, of its mask and of
	// the result; more is an error wrapping ErrTooLarge. Zero means
	// DefaultMaxImagePixels. A negative value means no limit, for trusted
	// files only: a few hundred bytes can then ask for all memory.
	MaxPixels int

	// Resources is the resource dictionary of the page or form that draws
	// the image (Page.Resources). It is needed only for an inline image
	// whose colour space is a name defined there; image objects do not
	// use it.
	Resources Dict

	// NoMask leaves out the image's soft mask, stencil mask or colour key
	// and returns the opaque image. An image that is itself a stencil mask
	// is still an *image.Alpha. To get a soft mask by itself, decode the
	// stream that the image's /SMask entry refers to.
	NoMask bool

	// MaxStreamSize stands for Options.MaxStreamSize for the streams of
	// this image (its data, unpacked samples, masks, colour table and
	// profile), so that a scan may be larger than the reader's limit
	// allows other streams. Zero keeps the reader's. A negative value
	// means no limit, for trusted files only, as in Options.
	// Options.MaxDecodeTotal still applies.
	MaxStreamSize int64
}

// maxImagePixels is the limit when there is none: pixels whose bytes an
// int can count at 8 bytes each, and whose bits an int64 can.
const maxImagePixels = min(math.MaxInt/8, 1<<52)

// maxPixels returns the limit in use.
func (o *ImageOptions) maxPixels() int64 {
	switch {
	case o == nil || o.MaxPixels == 0:
		return DefaultMaxImagePixels
	case o.MaxPixels < 0:
		return maxImagePixels
	}
	return int64(min(o.MaxPixels, maxImagePixels))
}

// DecodeImage decodes an image XObject (or an inline image from
// ParseContent) into pixels: its filters, bit depth (1, 2, 4, 8 or 16),
// colour space, Decode array and masks. A nil opt means the defaults.
//
// The type of the result follows the image:
//
//   - a stencil mask (ImageMask true): *image.Alpha, opaque where it paints
//     with the current colour, so that it can be the mask of
//     draw.DrawMask;
//   - with a soft mask (SMask, or SMaskInData for the opacity inside a
//     JPEG 2000 image), a stencil mask (Mask stream) or a colour
//     key (Mask array): *image.NRGBA, or *image.NRGBA64 for 16-bit
//     samples (the mask's own samples are rounded to 8 bits). When the
//     mask has more pixels than the image in a direction, the result has
//     the mask's size in that direction, with the image's pixels repeated,
//     since the mask often holds the fine detail;
//   - otherwise *image.Gray, *image.RGBA (opaque) or *image.CMYK,
//     *image.Gray16 or *image.RGBA64 for 16-bit samples, and for JPEG 2000
//     images of more than 8 bits (16-bit CMYK is rounded to 8 bits), and *image.Paletted for an Indexed colour space.
//
// Colours: CalGray and CalRGB are converted to sRGB. An ICC profile is not
// applied: its samples are taken as grey, RGB or CMYK by their number of
// components (or as its Alternate space when that number is wrong).
// ImageICC returns the profile, for a conversion with image/icc. CMYK
// pixels with a mask, and an Indexed CMYK palette, are converted as the
// image/color package does.
//
// A JPEG 2000 image (JPXDecode) without a ColorSpace has the colours that its
// own data names: grey, sRGB, sYCC (given as RGB) or CMYK, with its palette, or
// by the number of its channels if it names none. A ColorSpace goes before that
// if the data has as many channels, or more of which it does not say what they
// are. With SMaskInData a last channel that the data does not explain is the
// opacity. As ISO 32000-1, 7.4.9 says, BitsPerComponent and, but for a mask, Decode
// are ignored; samples, and a colour key, are of the depth in the data.
//
// Row 0 is the top of the image as it is drawn with an upright matrix.
// Interpolate is ignored. The own size of a JPEG or JPEG 2000 image is used
// when the dictionary says another; a JPEG one that is cut short in the middle of its coded data is
// an error. In the other formats, pixels that are missing at the end of
// the data have all bits set, which is white in grey and RGB and "not
// painted" in a stencil mask, as in poppler.
//
// A damaged JBIG2 or JPEG 2000 image is an error, too, and one that image/jbig2
// or image/jpx does not decode is ErrUnsupportedImage.
//
// Not supported are the colour spaces Lab, Separation, DeviceN and Pattern, and
// arithmetic-coded, lossless or 12-bit JPEGs (ErrUnsupportedImage). The
// other errors wrap ErrMalformed, ErrTooLarge or ErrDecodeBudget, or come
// from the file's reader.
//
// image/jpeg fails on some valid JPEGs with a scan of one component that is
// sampled more than once per MCU: those with restart markers in it, such as
// progressive ones with 4:2:0 or 4:2:2 chroma, or baseline ones like that
// with a scan for each component, and some with a component sampled 2 where
// another is sampled 4. DecodeImage first rewrites such a JPEG, without loss,
// as a single scan without restart markers. Its samples count twice against
// Options.MaxDecodeTotal. A JPEG whose sampling factors add up to more than
// 10 blocks cannot be rewritten so, and stays unsupported (ErrUnsupportedImage).
//
// The size of the unpacked samples counts against Options.MaxStreamSize
// (or ImageOptions.MaxStreamSize) and Options.MaxDecodeTotal, whether the
// data has them all or not, and a pixel counts as at least half a byte
// against the total, one of a JBIG2 image as a byte more. A JPEG 2000 image
// counts with all its channels. If its data has far more coding passes, or parts,
// than a scan has, they count up to four times, and each byte of the data up to 32
// times. The masks and
// colour tables of an image (and the profile, in ImageICC) are counted
// again for each image that uses them. A book of many hundred scanned colour pages can need a larger
// MaxDecodeTotal.
func (r *Reader) DecodeImage(s *Stream, opt *ImageOptions) (image.Image, error) {
	d := newImageDecoder(r, s, opt)
	m, err := d.load(s, kindImage)
	if err != nil {
		return nil, err
	}
	if m.stencil {
		return m.alpha(), nil
	}
	if d.noMask {
		return m.opaque(), nil
	}
	if m.opacity != nil {
		return d.masked(m, m.opacity, nil, m.matte)
	}
	if ms, ok := d.get(s.Dict["SMask"]).(*Stream); ok {
		sm, err := d.load(ms, kindSoftMask)
		if err != nil {
			return nil, fmt.Errorf("soft mask: %w", err)
		}
		matte, err := d.matte(ms, m)
		if err != nil {
			return nil, err
		}
		return d.masked(m, sm.alpha(), nil, matte)
	}
	switch v := d.get(s.Dict["Mask"]).(type) {
	case *Stream:
		sm, err := d.load(v, kindStencil)
		if err != nil {
			return nil, fmt.Errorf("mask: %w", err)
		}
		return d.masked(m, sm.alpha(), nil, nil)
	case Array:
		if key := d.colorKey(v, m); key != nil {
			return d.masked(m, nil, key, nil)
		}
	}
	if d.err != nil {
		return nil, d.err
	}
	return m.opaque(), nil
}

// ImageICC returns the ICC profile of an image's colour space, or of the
// base space of an Indexed one. It returns nil when there is none, or when
// a JPEG or JPEG 2000 image has another number of components than the colour
// space, which DecodeImage then does not use. Pass the profile with the
// result of DecodeImage to icc.ToSRGB in image/icc for exact colours; for
// a CMYK image with a mask, decode with NoMask, since the mask makes
// DecodeImage convert it. A profile inside the JPEG or JPEG 2000 data itself
// is not looked for (image/jpx gives it). Of opt, only Resources and MaxStreamSize are used, as in
// DecodeImage. The errors are
// those of ReadStream and, for the colour space, of DecodeImage.
func (r *Reader) ImageICC(s *Stream, opt *ImageOptions) ([]byte, error) {
	d := newImageDecoder(r, s, opt)
	o := d.get(s.Dict["ColorSpace"])
	if d.err != nil || o == nil {
		return nil, d.err
	}
	cs, err := d.space(o, 0)
	if err != nil || cs.icc == nil {
		return nil, err
	}
	r.mu.Lock()
	p := r.plan(s)
	r.mu.Unlock()
	if n := len(p.steps); n > 0 && p.steps[n-1].name == "DCTDecode" {
		data, _, err := r.runPlan(&p, true, d.ps, nil)
		if err != nil {
			return nil, err
		}
		cfg, err := jpeg.DecodeConfig(bytes.NewReader(trimJPEG(data)))
		if err != nil {
			return nil, jpegError(err)
		}
		if jpegComps(cfg) != cs.comps() {
			return nil, nil
		}
	} else if n > 0 && p.steps[n-1].name == "JPXDecode" {
		// Data that image/jpx does not read may be for another decoder.
		if data, _, err := r.runPlan(&p, true, d.ps, nil); err == nil {
			_, _, own, err := jpxConfig(data, cs, false, &jpx.Options{Components: cs.palette != nil})
			if err == nil && own {
				return nil, nil
			}
		}
	}
	return r.readStream(cs.icc, d.ps)
}

// imageDecoder is one DecodeImage call.
type imageDecoder struct {
	r      *Reader
	res    Dict
	max    int64
	noMask bool
	// ps takes the charges of everything the image needs, so that images
	// that share a mask or a colour table pay for it each time.
	ps  *pass
	err error // the first object that get could not load
}

func newImageDecoder(r *Reader, s *Stream, opt *ImageOptions) *imageDecoder {
	d := &imageDecoder{r: r, max: opt.maxPixels(), ps: r.passFor(s, nil)}
	if opt != nil {
		d.res, d.noMask = opt.Resources, opt.NoMask
		d.ps.stream = streamLimit(opt.MaxStreamSize)
	}
	return d
}

// get resolves o and keeps the first error.
func (d *imageDecoder) get(o Object) Object {
	v, err := d.r.ResolveErr(o)
	if err != nil && d.err == nil {
		d.err = err
	}
	return v
}

// floats resolves a to numbers, or returns nil when it is not an array of
// at least n of them.
func (d *imageDecoder) floats(o Object, n int) []float64 {
	a, _ := d.get(o).(Array)
	if len(a) < n {
		return nil
	}
	v := make([]float64, n)
	for i := range v {
		f, ok := Num(d.get(a[i]))
		if !ok {
			return nil
		}
		v[i] = f
	}
	return v
}

// checkSize refuses an image of no pixels or too many.
func (d *imageDecoder) checkSize(w, h int64) error {
	if w <= 0 || h <= 0 {
		return fmt.Errorf("%w: image of %d x %d pixels", ErrMalformed, w, h)
	}
	if w > d.max/h {
		return fmt.Errorf("%w: image of %d x %d pixels, limit %d", ErrTooLarge, w, h, d.max)
	}
	return nil
}

// charge counts n bytes of work against MaxDecodeTotal before it is done.
func (d *imageDecoder) charge(n int64) error {
	if n <= 0 {
		return nil
	}
	if n > d.r.budgetLeft(d.ps) {
		return ErrDecodeBudget
	}
	d.r.spend(d.ps, n)
	return nil
}

// chargeSamples counts unpacked samples of n bytes, held of which are
// counted already.
func (d *imageDecoder) chargeSamples(n, held int64) error {
	if n > d.r.maxStream(d.ps) {
		return ErrTooLarge
	}
	return d.charge(n - held)
}

// colorModel is what an image's colour components mean.
type colorModel uint8

const (
	modelGray colorModel = 1
	modelRGB  colorModel = 3
	modelCMYK colorModel = 4 // each value is its number of components
)

// imageSpace is an image's colour space.
type imageSpace struct {
	model colorModel
	// palette holds an Indexed space's colours, model components each,
	// and is nil for the other spaces.
	palette []byte
	icc     *Stream
	cal     *calSpace // the CalGray or CalRGB space of model
}

// comps returns the number of samples of a pixel.
func (cs *imageSpace) comps() int {
	if cs.palette != nil {
		return 1
	}
	return int(cs.model)
}

// maxSpaceDepth bounds colour spaces that refer to each other: a named
// one, Indexed, ICCBased and its Alternate.
const maxSpaceDepth = 8

// space reads a colour space.
func (d *imageDecoder) space(o Object, depth int) (*imageSpace, error) {
	cs, err := d.readSpace(o, depth)
	if d.err != nil { // the reason for a part that is missing
		return nil, d.err
	}
	return cs, err
}

func (d *imageDecoder) readSpace(o Object, depth int) (*imageSpace, error) {
	if depth > maxSpaceDepth {
		return nil, fmt.Errorf("%w: colour spaces nested too deeply", ErrMalformed)
	}
	var fam Name
	arr, _ := o.(Array)
	if len(arr) > 0 {
		fam, _ = d.get(arr[0]).(Name)
	} else {
		fam, _ = o.(Name)
	}
	arg := func(i int) Object {
		if i < len(arr) {
			return d.get(arr[i])
		}
		return nil
	}
	switch fam {
	case "DeviceGray", "G":
		return &imageSpace{model: modelGray}, nil
	case "DeviceRGB", "RGB":
		return &imageSpace{model: modelRGB}, nil
	case "CalGray", "CalRGB":
		model := modelGray
		if fam == "CalRGB" {
			model = modelRGB
		}
		p, _ := arg(1).(Dict)
		if p == nil { // the name alone, from PDF 1.0
			return &imageSpace{model: model}, nil
		}
		return &imageSpace{model: model, cal: d.calibrated(model, p)}, nil
	case "DeviceCMYK", "CMYK":
		return &imageSpace{model: modelCMYK}, nil
	case "ICCBased":
		s, _ := arg(1).(*Stream)
		if s == nil {
			return nil, fmt.Errorf("%w: ICCBased colour space without a profile", ErrMalformed)
		}
		alt := d.get(s.Dict["Alternate"])
		if a, ok := alt.(Array); ok && len(a) > 0 && d.get(a[0]) == Name("Lab") {
			// The profile's own components are most likely Lab too.
			return nil, fmt.Errorf("%w: Lab colour space", ErrUnsupportedImage)
		}
		switch n, _ := Int(d.get(s.Dict["N"])); n {
		case 1, 3, 4:
			return &imageSpace{model: colorModel(n), icc: s}, nil
		}
		if alt == nil {
			return nil, fmt.Errorf("%w: ICCBased colour space without N", ErrMalformed)
		}
		return d.space(alt, depth+1)
	case "Indexed", "I":
		return d.indexed(arg(1), arg(2), arg(3), depth)
	case "Lab", "Separation", "DeviceN", "Pattern":
		return nil, fmt.Errorf("%w: %s colour space", ErrUnsupportedImage, fam)
	}
	if arr == nil && fam != "" {
		spaces, _ := d.get(d.res["ColorSpace"]).(Dict)
		if v := d.get(spaces[fam]); v != nil {
			return d.space(v, depth+1)
		}
	}
	return nil, fmt.Errorf("%w: unknown colour space %s", ErrMalformed, clip(Format(o), 80))
}

// clip shortens s for an error message.
func clip(s string, n int) string {
	if len(s) > n {
		return s[:n] + "..."
	}
	return s
}

// indexed reads an Indexed colour space's operands.
func (d *imageDecoder) indexed(base, hival, lookup Object, depth int) (*imageSpace, error) {
	b, err := d.space(base, depth+1)
	if err != nil {
		return nil, err
	}
	hi, ok := Int(hival)
	if !ok || hi < 0 || hi > 255 || b.palette != nil {
		return nil, fmt.Errorf("%w: bad Indexed colour space", ErrMalformed)
	}
	var tab []byte
	switch v := lookup.(type) {
	case String:
		tab = []byte(v)
	case *Stream:
		if tab, err = d.r.readStream(v, d.ps); err != nil {
			return nil, fmt.Errorf("Indexed colour table: %w", err)
		}
	default:
		return nil, fmt.Errorf("%w: Indexed colour space without a table", ErrMalformed)
	}
	// Entries that a short table does not have are 0.
	pal := make([]byte, (int(hi)+1)*int(b.model))
	copy(pal, tab)
	return &imageSpace{model: b.model, palette: pal, icc: b.icc, cal: b.cal}, nil
}

// rawImage is an image after its filters, before its colours.
type rawImage struct {
	w, h    int
	bpc     int
	cs      *imageSpace
	stencil bool
	data    []byte
	// depth is how many bits of the bpc hold a sample of a JPEG 2000 image,
	// or 0 for all.
	depth int
	// opacity is that inside a JPEG 2000 image, or nil, and matte the colour
	// that it was blended with, or nil.
	opacity *image.Alpha
	matte   []float64
	// decode holds the Decode array, two numbers for each sample of a
	// pixel, or is nil for the default.
	decode []float64
}

// imageKind says what load reads.
type imageKind uint8

const (
	kindImage    imageKind = iota
	kindStencil            // the stream of a Mask entry
	kindSoftMask           // the stream of an SMask entry
)

// load reads an image's dictionary and decodes its filters.
func (d *imageDecoder) load(s *Stream, kind imageKind) (*rawImage, error) {
	if t, _ := d.get(s.Dict["Subtype"]).(Name); t != "" && t != "Image" {
		return nil, fmt.Errorf("%w: a stream of subtype %s is not an image", ErrMalformed, clip(string(t), 80))
	}
	w, _ := Int(d.get(s.Dict["Width"]))
	h, _ := Int(d.get(s.Dict["Height"]))
	bpc, _ := Int(d.get(s.Dict["BitsPerComponent"]))
	stencil, _ := d.get(s.Dict["ImageMask"]).(bool)
	space := d.get(s.Dict["ColorSpace"])
	if d.err != nil {
		return nil, d.err
	}
	if err := d.checkSize(w, h); err != nil {
		return nil, err
	}
	m := &rawImage{w: int(w), h: int(h), stencil: stencil}
	switch {
	case kind == kindStencil && !stencil && bpc != 1:
		return nil, fmt.Errorf("%w: not a stencil mask", ErrMalformed)
	case kind == kindStencil:
		m.stencil = true
	case kind == kindSoftMask:
		m.stencil = false
	}
	if m.stencil {
		bpc, m.cs = 1, &imageSpace{model: modelGray}
	} else if space != nil {
		var err error
		if m.cs, err = d.space(space, 0); err != nil {
			return nil, err
		}
	}

	d.r.mu.Lock()
	p := d.r.plan(s)
	d.r.mu.Unlock()
	data, last, err := d.r.runPlan(&p, true, d.ps, nil)
	if err != nil {
		return nil, err
	}
	m.data = data
	switch {
	case last == nil:
		if n := len(p.steps); n > 0 && p.steps[n-1].name == "CCITTFaxDecode" {
			bpc = 1
			if m.cs == nil {
				m.cs = &imageSpace{model: modelGray}
			}
		}
	case last.name == "DCTDecode":
		if m.stencil {
			return nil, fmt.Errorf("%w: stencil mask with DCTDecode", ErrMalformed)
		}
		n, err := d.jpeg(m, last.parms)
		if err != nil {
			return nil, err
		}
		bpc = 8
		if m.cs == nil || m.cs.comps() != n {
			m.cs = &imageSpace{model: colorModel(n)}
		}
	case last.name == "JBIG2Decode":
		if err := d.jbig2(m, last.parms); err != nil {
			return nil, err
		}
		bpc = 1
		if m.cs == nil || m.cs.comps() != 1 {
			m.cs = &imageSpace{model: modelGray}
		}
	case last.name == "JPXDecode":
		soft := int64(0)
		if kind == kindImage && !m.stencil && !d.noMask {
			soft, _ = Int(d.get(s.Dict["SMaskInData"]))
		}
		if err := d.jpx(m, soft); err != nil {
			return nil, err
		}
		bpc = int64(m.bpc)
	default:
		return nil, &UnsupportedFilterError{last.name}
	}
	if m.cs == nil {
		return nil, fmt.Errorf("%w: image without a colour space", ErrMalformed)
	}
	if kind == kindSoftMask {
		if m.cs.model != modelGray || m.cs.palette != nil {
			return nil, fmt.Errorf("%w: a soft mask must be grey", ErrMalformed)
		}
		m.cs = &imageSpace{model: modelGray} // opacity has no gamma
	}
	switch bpc {
	case 1, 2, 4, 8, 16:
	default:
		return nil, fmt.Errorf("%w: image with %d bits per component", ErrMalformed, bpc)
	}
	if m.cs.palette != nil && bpc == 16 {
		return nil, fmt.Errorf("%w: Indexed image with 16 bits", ErrMalformed)
	}
	m.bpc = int(bpc)
	if len(m.data) == 0 {
		return nil, fmt.Errorf("%w: image without data", ErrMalformed)
	}
	if m.depth == 0 || m.stencil || kind == kindSoftMask { // see DecodeImage
		m.decode = d.floats(s.Dict["Decode"], 2*m.cs.comps())
	}
	if d.err != nil {
		return nil, d.err
	}
	held := int64(len(m.data))
	size := m.stride() * int64(m.h)
	if err := d.chargeSamples(size, held); err != nil {
		return nil, err
	}
	return m, d.charge(pixelWork(m.w, m.h) - max(size, held))
}

// pixelWork is the least that w x h pixels count against MaxDecodeTotal:
// without it, an image of 1-bit samples would cost far more time for each
// byte than other data.
func pixelWork(w, h int) int64 { return int64(w) * int64(h) / 2 }

// matte reads the Matte entry of soft mask s: the colour, in the
// components of image m, that its pixels were blended with beforehand.
func (d *imageDecoder) matte(s *Stream, m *rawImage) ([]float64, error) {
	if d.get(s.Dict["Matte"]) == nil {
		return nil, d.err
	}
	if m.cs.palette != nil || m.cs.cal != nil {
		return nil, fmt.Errorf("%w: Matte with an Indexed, CalGray or CalRGB image", ErrUnsupportedImage)
	}
	return d.floats(s.Dict["Matte"], m.cs.comps()), d.err
}

// colorKey reads a colour key mask: the lowest and highest masked sample
// of each component, before the Decode array. It returns nil when a is not
// one.
func (d *imageDecoder) colorKey(a Array, m *rawImage) []int64 {
	key := make([]int64, 2*m.cs.comps())
	if len(a) < len(key) {
		return nil
	}
	for i := range key {
		v, ok := Int(d.get(a[i]))
		if !ok {
			return nil
		}
		key[i] = v
	}
	return key
}

const (
	// jpegScanWork is how many times the pixels of an image at the pixel
	// limit the scans of a JPEG may cover. A progressive JPEG has about
	// ten scans; a hostile one can have thousands of a few bytes each.
	jpegScanWork = 32

	// jpegScans is how many scans over the image's pixels its samples pay
	// for. Work beyond that is charged a byte for each pixel.
	jpegScans = 16
)

// jbig2 decodes m.data, a JBIG2 page, to samples as the filter defines them:
// packed, and 0 for black.
func (d *imageDecoder) jbig2(m *rawImage, parms Dict) error {
	opt := &jbig2.Options{Width: m.w, Height: m.h, MaxPixels: -1} // load checked them
	if g, ok := parms["JBIG2Globals"].(*Stream); ok {
		var err error
		if opt.Globals, err = d.r.readStream(g, d.ps); err != nil {
			return fmt.Errorf("JBIG2Globals: %w", err)
		}
	}
	// It is decoded to a byte for each pixel.
	if err := d.chargeSamples(int64(m.w)*int64(m.h), 0); err != nil {
		return err
	}
	img, err := jbig2.Decode(m.data, opt)
	switch {
	case errors.Is(err, jbig2.ErrUnsupported):
		return fmt.Errorf("%w: %v", ErrUnsupportedImage, err)
	case errors.Is(err, jbig2.ErrTooLarge):
		return fmt.Errorf("%w: %v", ErrTooLarge, err)
	case err != nil:
		return fmt.Errorf("%w: %v", ErrMalformed, err)
	}
	stride := (m.w + 7) / 8
	out := make([]byte, stride*m.h)
	for y := range m.h {
		row := out[y*stride:][:stride]
		for x, v := range img.Pix[y*img.Stride:][:m.w] {
			row[x>>3] |= (v ^ 1) << (7 - x&7)
		}
	}
	m.data = out
	return nil
}

const (
	// jpxSteps is how many of the steps that image/jpx counts a sample of a
	// JPEG 2000 image pays for, and a byte of its data: a scan takes 10 to 30
	// for a sample. Work beyond that is charged a byte for each jpxSteps.
	jpxSteps = 32

	// jpxTimes and jpxDataTimes are how many times that the decoding may take
	// for a sample and for a byte of data. No valid data needs more: it is
	// what image/jpx allows by itself.
	jpxTimes     = jpx.DefaultMaxWorkPerSample / jpxSteps
	jpxDataTimes = 1024 / jpxSteps

	// jpxMemory is how many bytes for each sample an image may take that needs
	// more than jpx.DefaultMaxMemory: 7 for the samples, the rest for how the
	// smallest code-blocks are kept.
	jpxMemory = 16
)

// jpxError wraps an error of image/jpx.
func jpxError(err error) error {
	switch {
	case errors.Is(err, jpx.ErrUnsupported):
		return fmt.Errorf("%w: %v", ErrUnsupportedImage, err)
	case errors.Is(err, jpx.ErrTooLarge):
		return fmt.Errorf("%w: %v", ErrTooLarge, err)
	}
	return fmt.Errorf("%w: %v", ErrMalformed, err)
}

// jpxConfig reads what a JPEG 2000 image has. n is how many of its channels are
// colours, and own tells that they are in its own colour space, not in cs, which
// may be nil. soft tells that the PDF says that there is opacity: it is the last
// channel, even if the data does not say so. opt is set for jpx.Decode.
func jpxConfig(data []byte, cs *imageSpace, soft bool, opt *jpx.Options) (cfg jpx.Config, n int, own bool, err error) {
	if cfg, err = jpx.DecodeConfig(data, opt); err != nil {
		return cfg, 0, false, jpxError(err)
	}
	if cs != nil && !opt.Components && !cfg.Alpha && cs.comps() > cfg.Colors {
		// The data may have more channels than the colour space that it names,
		// which does not count then.
		as := *opt
		as.Components = true
		if all, err := jpx.DecodeConfig(data, &as); err == nil && all.Colors >= cs.comps() {
			*opt, cfg = as, all
		}
	}
	unknown := cfg.Space == jpx.SpaceUnknown
	own = cs == nil || cs.comps() != cfg.Colors && (!unknown || cs.comps() > cfg.Colors)
	if soft && !cfg.Alpha && !opt.Components && (own || !unknown) {
		opt.AlphaLast = true
		if cfg, err = jpx.DecodeConfig(data, opt); err != nil {
			return cfg, 0, false, jpxError(err)
		}
	}
	if own {
		return cfg, cfg.Colors, true, nil
	}
	return cfg, cs.comps(), false, nil
}

// jpx decodes m.data, a JPEG 2000 image, to samples of 8 or 16 bits, of which
// m.depth count. It sets m's size and, where it has another than the
// dictionary's, its colour space. If soft, the value of SMaskInData, is not 0,
// it also sets the opacity that the image has.
func (d *imageDecoder) jpx(m *rawImage, soft int64) error {
	// An Indexed space of the PDF, and a stencil mask, take the numbers that
	// are stored.
	opt := &jpx.Options{MaxPixels: -1, Components: m.stencil || m.cs != nil && m.cs.palette != nil}
	cfg, n, own, err := jpxConfig(m.data, m.cs, soft != 0, opt)
	if err != nil {
		return err
	}
	if err := d.checkSize(int64(cfg.Width), int64(cfg.Height)); err != nil {
		return err
	}
	if own {
		if cfg.Space == jpx.SpaceOther || n != 1 && n != 3 && n != 4 {
			return fmt.Errorf("%w: JPEG 2000 image of %d channels in a colour space of its own", ErrUnsupportedImage, n)
		}
		m.cs = &imageSpace{model: colorModel(n)}
	}
	channels := cfg.Channels()
	masked := soft != 0 && channels > n
	if masked && soft == 2 && (m.cs.palette != nil || m.cs.cal != nil) {
		return fmt.Errorf("%w: premultiplied opacity with an Indexed, CalGray or CalRGB image", ErrUnsupportedImage)
	}

	samples := int64(cfg.Width) * int64(cfg.Height) * int64(channels)
	if samples > math.MaxInt64>>12 {
		return fmt.Errorf("%w: JPEG 2000 image of %d x %d pixels", ErrTooLarge, cfg.Width, cfg.Height)
	}
	if err := d.chargeSamples(samples*int64(cfg.SampleBytes()), 0); err != nil {
		return err
	}
	// The work that these samples pay for, and what is left for more.
	size := int64(len(m.data))
	left := d.r.budgetLeft(d.ps)
	more := min(left, (jpxTimes-1)*samples+(jpxDataTimes-1)*size)
	paid := jpxSteps*(samples+size) + 1<<20
	opt.MaxWork = paid + jpxSteps*more
	// The size is within ImageOptions.MaxPixels. A 32-bit system has no more
	// memory than image/jpx takes by itself.
	if need := jpxMemory * samples; need > jpx.DefaultMaxMemory && math.MaxInt > math.MaxInt32 {
		opt.MaxMemory = need
	}
	p, err := jpx.Decode(context.Background(), m.data, opt)
	if p == nil {
		if !errors.Is(err, jpx.ErrFormat) { // only the header was read then
			d.r.spend(d.ps, more) // it may have been done
		}
		if errors.Is(err, jpx.ErrTooLarge) && more == left {
			return ErrDecodeBudget
		}
		return jpxError(err)
	}
	if err := d.charge((p.Work - paid) / jpxSteps); err != nil {
		return err
	}
	if err != nil {
		return jpxError(err)
	}

	m.w, m.h, m.depth, m.bpc = p.Width, p.Height, p.Depth, 8*p.SampleBytes()
	if masked {
		m.opacity = jpxOpacity(p)
		if soft == 2 {
			m.matte = make([]float64, n) // multiplied, as if blended with 0
		}
	}
	if m.data = p.Pix; channels > n { // only the colours
		size, pixel := n*p.SampleBytes(), channels*p.SampleBytes()
		for i := range p.Width * p.Height {
			copy(m.data[i*size:][:size], p.Pix[i*pixel:])
		}
		m.data = m.data[:p.Width*p.Height*size]
	}
	return nil
}

// jpxOpacity returns the last channel of p.
func jpxOpacity(p *jpx.Picture) *image.Alpha {
	out := image.NewAlpha(image.Rect(0, 0, p.Width, p.Height))
	size := p.SampleBytes()
	pixel, top := p.Channels()*size, uint32(1)<<p.Depth-1
	for i := range out.Pix {
		v := p.Pix[i*pixel+pixel-size:]
		if size == 2 {
			out.Pix[i] = uint8((uint32(binary.BigEndian.Uint16(v))*255 + top/2) / top)
		} else {
			out.Pix[i] = uint8((uint32(v[0])*255 + top/2) / top)
		}
	}
	return out
}

// jpegWork returns the pixels that one scan of a w x h JPEG works on at
// most: whole units, of up to 32 x 32 pixels each.
func jpegWork(w, h int64) int64 { return (w + 31) &^ 31 * ((h + 31) &^ 31) }

// jpegShown reports whether a JPEG has an end marker or, if it lost that,
// at least a first scan of every component, without which the colours
// would be wrong all over.
func jpegShown(data []byte) bool {
	comps, seen := 0, map[byte]bool{}
	for i := 2; i+2 <= len(data); {
		marker := data[i+1]
		switch {
		case data[i] != 0xff || marker == 0 || marker >= 0xd0 && marker <= 0xd7 || marker == 0xff:
			i++ // coded data, or a fill byte
			continue
		case marker == 0xd9:
			return true
		case i+4 > len(data):
			i++
			continue
		}
		n := int(data[i+2])<<8 | int(data[i+3])
		seg := data[i+4 : min(len(data), max(i+4, i+2+n))]
		switch marker {
		case 0xc0, 0xc1, 0xc2: // the frames that image/jpeg decodes
			if len(seg) > 5 {
				comps = int(seg[5])
			}
		case 0xda: // components, then the first coefficient of the scan
			if len(seg) > 0 && len(seg) > 1+2*int(seg[0]) && seg[1+2*int(seg[0])] == 0 {
				for c := range int(seg[0]) {
					seen[seg[1+2*c]] = true
				}
			}
		}
		i += 2 + max(n, 2)
	}
	return comps > 0 && len(seen) >= comps
}

// trimJPEG drops white space before a JPEG.
func trimJPEG(data []byte) []byte {
	return data[max(0, bytes.Index(data[:min(len(data), 1024)], []byte{0xff, 0xd8})):]
}

// jpegComps returns the number of components of a JPEG.
func jpegComps(cfg image.Config) int {
	switch cfg.ColorModel {
	case color.GrayModel:
		return 1
	case color.CMYKModel:
		return 4
	}
	return 3
}

// jpegError wraps an error of image/jpeg.
func jpegError(err error) error {
	var u jpeg.UnsupportedError
	if errors.As(err, &u) {
		return fmt.Errorf("%w: %w", ErrUnsupportedImage, err)
	}
	return fmt.Errorf("%w: %w", ErrMalformed, err)
}

// jpeg decodes the JPEG in m.data to 8-bit samples, as stored: YCbCr and
// YCCK become RGB and CMYK, and Adobe's inverted CMYK stays inverted, for
// the Decode array to undo. It sets m's size and returns the number of
// components.
func (d *imageDecoder) jpeg(m *rawImage, parms Dict) (int, error) {
	data := trimJPEG(m.data)
	cfg, err := jpeg.DecodeConfig(bytes.NewReader(data))
	if err != nil {
		return 0, jpegError(err)
	}
	w, h := int64(cfg.Width), int64(cfg.Height)
	if err := d.checkSize(w, h); err != nil {
		return 0, err
	}
	n := jpegComps(cfg)
	if !jpegShown(data) {
		return 0, fmt.Errorf("%w: JPEG cut short", ErrMalformed)
	}
	// Inside coded data 0xff is never followed by 0xda, so this counts
	// every scan.
	work := jpegWork(w, h)
	scans := int64(bytes.Count(data, []byte{0xff, 0xda}))
	if scans > 0 && (scans-1)/jpegScanWork >= max(1, d.max/work) {
		return 0, fmt.Errorf("%w: JPEG with %d scans", ErrTooLarge, scans)
	}
	// The samples count as decoded data, like another filter's output.
	size := w * h * int64(n)
	if err := d.chargeSamples(size, 0); err != nil {
		return 0, err
	}
	if err := d.charge(scans*work - jpegScans*w*h); err != nil {
		return 0, err
	}

	// ColorTransform says whether the samples are YCbCr or YCCK. It counts
	// only without an Adobe marker, which image/jpeg then has to be given:
	// it takes three components as YCbCr and refuses four.
	ct := intParm(parms, "ColorTransform", -1)
	switch {
	case n == 3 && ct == 0:
		data = withAdobe(data, 0)
	case n == 4 && ct > 0:
		data = withAdobe(data, 2)
	case n == 4:
		data = withAdobe(data, 0)
	}
	var recodeErr error
	if jpegrecode.Needed(data) {
		// Another pass over the coefficients, which are held meanwhile.
		if err := d.charge(size); err != nil {
			return 0, err
		}
		// Where the rewrite fails, image/jpeg gets the JPEG as it is: it
		// decodes some that are not to the letter, such as one that
		// counts a restart interval in the image's MCUs.
		var out []byte
		if out, recodeErr = jpegrecode.Recode(data, d.max); recodeErr == nil {
			data = out
		}
	}
	// An end marker for a JPEG that lost its own; a second one is not read.
	img, err := jpeg.Decode(io.MultiReader(bytes.NewReader(data), bytes.NewReader([]byte{0xff, 0xd9})))
	if err != nil {
		if recodeErr != nil {
			err = recodeErr
		}
		return 0, jpegError(err)
	}
	m.w, m.h = cfg.Width, cfg.Height
	out := make([]byte, 0, size)
	for y := range m.h {
		switch src := img.(type) {
		case *image.Gray:
			out = append(out, src.Pix[y*src.Stride:][:m.w]...)
		case *image.YCbCr:
			for x := range m.w {
				yi, ci := src.YOffset(x, y), src.COffset(x, y)
				r, g, b := color.YCbCrToRGB(src.Y[yi], src.Cb[ci], src.Cr[ci])
				out = append(out, r, g, b)
			}
		case *image.RGBA:
			row := src.Pix[y*src.Stride:][:4*m.w]
			for i := 0; i < len(row); i += 4 {
				out = append(out, row[i], row[i+1], row[i+2])
			}
		case *image.CMYK:
			// image/jpeg takes every CMYK JPEG as inverted.
			for _, v := range src.Pix[y*src.Stride:][:4*m.w] {
				out = append(out, 255-v)
			}
		default:
			return 0, fmt.Errorf("%w: JPEG decoded as %T", ErrUnsupportedImage, img)
		}
	}
	m.data = out
	return n, nil
}

// withAdobe returns a JPEG with an Adobe marker of the given transform (0
// for RGB or CMYK, 2 for YCCK) after its SOI, and without the JFIF marker
// that would say YCbCr. A JPEG that already has an Adobe marker is
// returned as it is.
func withAdobe(data []byte, transform byte) []byte {
	out := []byte{0xff, 0xd8, 0xff, 0xee, 0, 14, 'A', 'd', 'o', 'b', 'e', 0, 100, 0, 0, 0, 0, transform}
	rest := data[2:]
	for len(rest) >= 4 && rest[0] == 0xff {
		marker := rest[1]
		if marker == 0xff { // fill byte
			rest = rest[1:]
			continue
		}
		if marker == 0xda || marker < 0xc0 || marker >= 0xd0 && marker <= 0xd9 {
			break // the coded data, or a marker without a length
		}
		n := 2 + (int(rest[2])<<8 | int(rest[3]))
		if n < 4 || n > len(rest) {
			break
		}
		seg := rest[:n]
		if marker == 0xee && n >= 16 && string(seg[4:9]) == "Adobe" {
			return data
		}
		if marker != 0xe0 || n < 9 || string(seg[4:8]) != "JFIF" {
			out = append(out, seg...)
		}
		rest = rest[n:]
	}
	return append(out, rest...)
}

// chunkPixels is how many pixels pixelReader unpacks at once: a row can be
// as long as the pixel limit, so it is not unpacked whole.
const chunkPixels = 1024

// pixelReader gives the samples of one pixel after another.
type pixelReader struct {
	m      *rawImage
	n      int // samples of a pixel
	stride int64
	row    int64 // offset of the row in m.data
	// buf holds the samples of the pixels from x0 to x0+cnt.
	buf     []uint16
	x0, cnt int
	lut     [4][]uint16 // samples after the Decode array, or nil
	val     [4]uint16
}

// stride returns the bytes of a row.
func (m *rawImage) stride() int64 {
	return (int64(m.w)*int64(m.cs.comps())*int64(m.bpc) + 7) / 8
}

// reader returns a reader for a caller that decodes w x h pixels.
func (m *rawImage) reader(w, h int) *pixelReader {
	n := m.cs.comps()
	p := &pixelReader{m: m, n: n, stride: m.stride()}
	p.buf = make([]uint16, n*min(m.w, chunkPixels))
	// A table for 16 bits is worth it only for more pixels than it has
	// entries.
	if m.bpc <= 8 || m.converts() && w >= 1<<16/h {
		for c := range n {
			p.lut[c] = make([]uint16, 1<<m.bpc)
			for v := range p.lut[c] {
				p.lut[c][v] = m.decoded(c, uint16(v))
			}
		}
	}
	return p
}

// converts reports whether 16-bit samples are not the components themselves.
func (m *rawImage) converts() bool {
	return m.decode != nil || m.cs.cal != nil || m.depth != 0 && m.depth != 16
}

// decoded applies the Decode array, and the curve of a CalGray or CalRGB
// space, to sample v of component c. The result is a colour component from
// 0 to 65535, or an index into the palette.
func (m *rawImage) decoded(c int, v uint16) uint16 {
	bits := m.bpc
	if m.depth != 0 {
		bits = m.depth
	}
	top := float64(uint32(1)<<bits - 1)
	if m.cs.palette != nil {
		x := float64(v)
		if m.decode != nil {
			x = m.decode[0] + x*(m.decode[1]-m.decode[0])/top
		}
		// An index out of the table is moved to the nearest one in it.
		last := len(m.cs.palette)/int(m.cs.model) - 1
		return uint16(clamp01(x/float64(max(last, 1)))*float64(last) + 0.5)
	}
	if m.decode == nil && m.cs.cal == nil {
		most := uint32(1)<<bits - 1
		return uint16((uint32(v)*65535 + most/2) / most)
	}
	x := float64(v) / top
	if m.decode != nil {
		lo, hi := m.decode[2*c], m.decode[2*c+1]
		x = clamp01(lo + x*(hi-lo))
	}
	return uint16(m.cs.curve(c, x)*65535 + 0.5)
}

// seek moves to row y.
func (p *pixelReader) seek(y int) {
	p.row = int64(y) * p.stride
	p.cnt = 0
}

// raw returns the samples of pixel x of the row as stored. They are valid
// until the next call.
func (p *pixelReader) raw(x int) []uint16 {
	if x < p.x0 || x >= p.x0+p.cnt {
		p.fill(x)
	}
	i := (x - p.x0) * p.n
	return p.buf[i : i+p.n]
}

// fill unpacks the pixels from x0 on into p.buf. Bits past the end of the
// data are 1.
func (p *pixelReader) fill(x0 int) {
	p.x0, p.cnt = x0, min(chunkPixels, p.m.w-x0)
	first := int64(x0) * int64(p.n)
	buf := p.buf[:p.cnt*p.n]
	data := p.m.data
	at := func(off int64) uint16 {
		if off < int64(len(data)) {
			return uint16(data[off])
		}
		return 0xff
	}
	switch bpc := p.m.bpc; bpc {
	case 8:
		off := p.row + first
		if off+int64(len(buf)) <= int64(len(data)) {
			for i, v := range data[off:][:len(buf)] {
				buf[i] = uint16(v)
			}
			return
		}
		for i := range buf {
			buf[i] = at(off + int64(i))
		}
	case 16:
		off := p.row + 2*first
		for i := range buf {
			buf[i] = at(off+2*int64(i))<<8 | at(off+2*int64(i)+1)
		}
	default:
		mask := uint16(1)<<bpc - 1
		for i := range buf {
			bit := (first + int64(i)) * int64(bpc)
			buf[i] = at(p.row+bit/8) >> (8 - bpc - int(bit%8)) & mask
		}
	}
}

// decode applies the Decode array to the samples of a pixel. The result is
// valid until the next call.
func (p *pixelReader) decode(raw []uint16) []uint16 {
	val := p.val[:len(raw)]
	if p.lut[0] != nil {
		for c, v := range raw {
			val[c] = p.lut[c][v]
		}
		return val
	}
	for c, v := range raw {
		if p.m.converts() {
			v = p.m.decoded(c, v)
		}
		val[c] = v
	}
	return val
}

// to8 rounds a 16-bit component to 8 bits.
func to8(v uint16) uint8 { return uint8((uint32(v) + 128) / 257) }

// alpha returns a stencil mask (opaque where a sample decodes to 0, which
// paints) or a soft mask as an alpha image.
func (m *rawImage) alpha() *image.Alpha {
	out := image.NewAlpha(image.Rect(0, 0, m.w, m.h))
	p := m.reader(m.w, m.h)
	for y := range m.h {
		p.seek(y)
		row := out.Pix[y*out.Stride:][:m.w]
		for x := range row {
			v := p.decode(p.raw(x))[0]
			switch {
			case !m.stencil:
				row[x] = to8(v)
			case v < 0x8000:
				row[x] = 0xff
			}
		}
	}
	return out
}

// rgb converts the components of a pixel, as pixelReader.decode returns
// them, to RGB. CMYK is converted as image/color does, at 8 bits.
func (cs *imageSpace) rgb(v []uint16) (r, g, b uint16) {
	switch {
	case cs.model == modelGray:
		return v[0], v[0], v[0]
	case cs.model == modelRGB && cs.cal != nil:
		return cs.cal.rgb(v)
	case cs.model == modelRGB:
		return v[0], v[1], v[2]
	}
	r8, g8, b8 := color.CMYKToRGB(to8(v[0]), to8(v[1]), to8(v[2]), to8(v[3]))
	return uint16(r8) * 257, uint16(g8) * 257, uint16(b8) * 257
}

// colors returns an Indexed space's palette in RGB, or nil.
func (cs *imageSpace) colors() []color.RGBA {
	if cs.palette == nil {
		return nil
	}
	n := int(cs.model)
	pal := make([]color.RGBA, len(cs.palette)/n)
	var v [4]uint16
	for i := range pal {
		for c := range n {
			v[c] = uint16(cs.curve(c, float64(cs.palette[i*n+c])/255)*65535 + 0.5)
		}
		r, g, b := cs.rgb(v[:n])
		pal[i] = color.RGBA{to8(r), to8(g), to8(b), 0xff}
	}
	return pal
}

// calSpace is a CalGray or CalRGB space (ISO 32000-1, 8.6.5.2 and 8.6.5.3).
type calSpace struct {
	gamma [3]float64
	// toRGB takes linear components, after gamma, to linear sRGB.
	toRGB [9]float64
}

// d65 is the white point of sRGB.
var d65 = [3]float64{0.95047, 1, 1.08883}

// calibrated reads the dictionary of a CalGray or CalRGB space. Entries
// that are missing or make no sense take their defaults.
func (d *imageDecoder) calibrated(model colorModel, p Dict) *calSpace {
	cal := &calSpace{gamma: [3]float64{1, 1, 1}}
	var gamma []float64
	if g, ok := Num(d.get(p["Gamma"])); ok {
		gamma = []float64{g}
	} else {
		gamma = d.floats(p["Gamma"], 3)
	}
	for i, g := range gamma {
		if g > 0 {
			cal.gamma[i] = g
		}
	}
	if model == modelGray {
		return cal // white stays white whatever the white point is
	}
	white := d65
	if w := d.floats(p["WhitePoint"], 3); w != nil && w[0] > 0 && w[1] > 0 && w[2] > 0 {
		white = [3]float64(w)
	}
	// The spec lists the matrix by columns.
	m := [9]float64{1, 0, 0, 0, 1, 0, 0, 0, 1}
	if v := d.floats(p["Matrix"], 9); v != nil {
		m = [9]float64{v[0], v[3], v[6], v[1], v[4], v[7], v[2], v[5], v[8]}
	}
	// Bradford adaptation of the white point to sRGB's, then XYZ to linear
	// sRGB (IEC 61966-2-1).
	cone := [9]float64{0.8951, 0.2664, -0.1614, -0.7502, 1.7135, 0.0367, 0.0389, -0.0685, 1.0296}
	unCone := [9]float64{0.9869929, -0.1470543, 0.1599627, 0.4323053, 0.5183603, 0.0492912, -0.0085287, 0.0400428, 0.9684867}
	from, to := mulVec3(cone, white), mulVec3(cone, d65)
	scale := [9]float64{0: to[0] / from[0], 4: to[1] / from[1], 8: to[2] / from[2]}
	fromXYZ := [9]float64{3.2404542, -1.5371385, -0.4985314, -0.9692660, 1.8760108, 0.0415560, 0.0556434, -0.2040259, 1.0572252}
	cal.toRGB = mul3(fromXYZ, mul3(unCone, mul3(scale, mul3(cone, m))))
	return cal
}

// mul3 returns the product of two 3x3 matrices in row order.
func mul3(a, b [9]float64) (m [9]float64) {
	for i := range 9 {
		r, c := i/3*3, i%3
		m[i] = a[r]*b[c] + a[r+1]*b[c+3] + a[r+2]*b[c+6]
	}
	return m
}

// mulVec3 returns the product of a 3x3 matrix in row order and a vector.
func mulVec3(m [9]float64, v [3]float64) (out [3]float64) {
	for i := range 3 {
		out[i] = m[3*i]*v[0] + m[3*i+1]*v[1] + m[3*i+2]*v[2]
	}
	return out
}

// curve applies the per-component part of the space to a component from 0
// to 1: for CalRGB the gamma, so that rgb needs only a matrix, for CalGray
// the whole way to an sRGB grey, and nothing for the other spaces.
func (cs *imageSpace) curve(c int, x float64) float64 {
	if cs.cal == nil {
		return x
	}
	x = math.Pow(x, cs.cal.gamma[c])
	if cs.model == modelGray {
		return srgbEncode(x)
	}
	return x
}

// srgbEncode is the sRGB transfer function, from linear light.
func srgbEncode(x float64) float64 {
	if x <= 0.0031308 {
		return 12.92 * x
	}
	return 1.055*math.Pow(x, 1/2.4) - 0.055
}

// srgbTable is srgbEncode from 16 bits to 16 bits.
var srgbTable = sync.OnceValue(func() *[1 << 16]uint16 {
	t := new([1 << 16]uint16)
	for i := range t {
		t[i] = uint16(srgbEncode(float64(i)/65535)*65535 + 0.5)
	}
	return t
})

// rgb converts linear CalRGB components to sRGB.
func (cal *calSpace) rgb(v []uint16) (r, g, b uint16) {
	t := srgbTable()
	x := mulVec3(cal.toRGB, [3]float64{float64(v[0]), float64(v[1]), float64(v[2])})
	return t[uint16(clamp01(x[0]/65535)*65535+0.5)], t[uint16(clamp01(x[1]/65535)*65535+0.5)], t[uint16(clamp01(x[2]/65535)*65535+0.5)]
}

// opaque converts the image without a mask.
func (m *rawImage) opaque() image.Image {
	rect := image.Rect(0, 0, m.w, m.h)
	p := m.reader(m.w, m.h)
	// each calls fn for every pixel, in order.
	each := func(fn func(v []uint16)) {
		for y := range m.h {
			p.seek(y)
			for x := range m.w {
				fn(p.decode(p.raw(x)))
			}
		}
	}
	i := 0
	switch {
	case m.cs.palette != nil:
		var pal color.Palette
		for _, c := range m.cs.colors() {
			pal = append(pal, c)
		}
		out := image.NewPaletted(rect, pal)
		each(func(v []uint16) {
			out.Pix[i] = uint8(v[0])
			i++
		})
		return out
	case m.cs.model == modelCMYK:
		out := image.NewCMYK(rect)
		each(func(v []uint16) {
			px := out.Pix[i : i+4 : i+4]
			px[0], px[1], px[2], px[3] = to8(v[0]), to8(v[1]), to8(v[2]), to8(v[3])
			i += 4
		})
		return out
	case m.cs.model == modelGray && m.bpc == 16:
		out := image.NewGray16(rect)
		each(func(v []uint16) {
			out.Pix[i], out.Pix[i+1] = uint8(v[0]>>8), uint8(v[0])
			i += 2
		})
		return out
	case m.cs.model == modelGray:
		out := image.NewGray(rect)
		each(func(v []uint16) {
			out.Pix[i] = to8(v[0])
			i++
		})
		return out
	case m.bpc == 16:
		out := image.NewRGBA64(rect)
		each(func(v []uint16) {
			r, g, b := m.cs.rgb(v)
			put64(out.Pix[i:i+8:i+8], r, g, b, 0xffff)
			i += 8
		})
		return out
	}
	out := image.NewRGBA(rect)
	each(func(v []uint16) {
		r, g, b := m.cs.rgb(v)
		px := out.Pix[i : i+4 : i+4]
		px[0], px[1], px[2], px[3] = to8(r), to8(g), to8(b), 0xff
		i += 4
	})
	return out
}

// put64 stores a pixel of an RGBA64 or NRGBA64 image.
func put64(px []uint8, r, g, b, a uint16) {
	px[0], px[1], px[2], px[3] = uint8(r>>8), uint8(r), uint8(g>>8), uint8(g)
	px[4], px[5], px[6], px[7] = uint8(b>>8), uint8(b), uint8(a>>8), uint8(a)
}

// masked converts the image with an alpha plane or a colour key (one of
// them nil). matte is nil or the colour that a soft mask's image was
// blended with.
func (d *imageDecoder) masked(m *rawImage, alpha *image.Alpha, key []int64, matte []float64) (image.Image, error) {
	w, h := m.w, m.h
	if alpha != nil {
		w, h = max(w, alpha.Rect.Dx()), max(h, alpha.Rect.Dy())
		if err := d.checkSize(int64(w), int64(h)); err != nil {
			return nil, err
		}
		if err := d.charge(pixelWork(w, h) - pixelWork(m.w, m.h) - pixelWork(alpha.Rect.Dx(), alpha.Rect.Dy())); err != nil {
			return nil, err
		}
	}
	if d.err != nil {
		return nil, d.err
	}
	var out8 *image.NRGBA
	var out16 *image.NRGBA64
	if m.bpc == 16 {
		out16 = image.NewNRGBA64(image.Rect(0, 0, w, h))
	} else {
		out8 = image.NewNRGBA(image.Rect(0, 0, w, h))
	}
	pal := m.cs.colors()
	decodes := m.w // of a row; repeated pixels keep their colour
	if matte != nil {
		decodes = w
	}
	p := m.reader(decodes, h)
	i := 0
	for y := range h {
		p.seek(scaled(y, m.h, h))
		var arow []uint8
		if alpha != nil {
			arow = alpha.Pix[scaled(y, alpha.Rect.Dy(), h)*alpha.Stride:][:alpha.Rect.Dx()]
		}
		var r, g, b uint16
		last := -1
		for x := range w {
			a := uint8(0xff)
			if arow != nil {
				a = arow[scaled(x, len(arow), w)]
			}
			// A repeated pixel keeps its colour, unless the mask changes it.
			if sx := scaled(x, m.w, w); sx != last || matte != nil {
				last = sx
				raw := p.raw(sx)
				if key != nil && keyed(raw, key) {
					a = 0
				}
				v := p.decode(raw)
				if matte != nil && a != 0 {
					unblend(v, matte, a)
				}
				if pal != nil {
					c := pal[v[0]]
					r, g, b = uint16(c.R)*257, uint16(c.G)*257, uint16(c.B)*257
				} else {
					r, g, b = m.cs.rgb(v)
				}
			}
			if out16 != nil {
				put64(out16.Pix[i:i+8:i+8], r, g, b, uint16(a)*257)
				i += 8
				continue
			}
			px := out8.Pix[i : i+4 : i+4]
			px[0], px[1], px[2], px[3] = to8(r), to8(g), to8(b), a
			i += 4
		}
	}
	if out16 != nil {
		return out16, nil
	}
	return out8, nil
}

// scaled returns which of n rows or columns covers number i of size,
// where size is at least n.
func scaled(i, n, size int) int {
	if n == size {
		return i
	}
	return int(int64(i) * int64(n) / int64(size))
}

// keyed reports whether a pixel's samples are all in a colour key's
// ranges.
func keyed(raw []uint16, key []int64) bool {
	for c, v := range raw {
		if int64(v) < key[2*c] || int64(v) > key[2*c+1] {
			return false
		}
	}
	return true
}

// unblend undoes the blending of v with the matte colour at alpha a:
// v = matte + (v - matte)/a (ISO 32000-1, 11.6.5.3).
func unblend(v []uint16, matte []float64, a uint8) {
	for c := range v {
		x, m := float64(v[c])/65535, matte[c]
		v[c] = uint16(clamp01(m+(x-m)*255/float64(a))*65535 + 0.5)
	}
}
