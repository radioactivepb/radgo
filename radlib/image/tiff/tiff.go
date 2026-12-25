package tiff

import (
	"errors"
	"image/color"

	"git.radon.win/radon/radgo/radlib/internal/errs"
)

// DefaultMaxPixels is the largest width times height of one page a
// Decoder with no MaxPixels decodes: 2^26 pixels (512 MiB as RGBA64).
const DefaultMaxPixels = 1 << 26

// DefaultMaxPages is the longest IFD chain a Decoder with no MaxPages
// reads.
const DefaultMaxPages = 1024

const (
	maxIFDEntries = 4096     // entries in one IFD
	maxChunks     = 1 << 20  // strips or tiles in one page
	maxMetaBytes  = 16 << 20 // ICC and XMP, read by File.ICC and File.XMP
	// maxJPEGTables bounds a page's JPEGTables. Real tables are under
	// 1 KiB; only the DQT and DHT segments are kept and handed to
	// image/jpeg with each strip or tile.
	maxJPEGTables = 64 << 10
)

var (
	// ErrFormat reports data that is not a TIFF file or whose structure
	// is broken: a bad header, an IFD loop, a value past the end of the
	// file, a missing required tag or inconsistent strip or tile arrays.
	ErrFormat = errors.New("tiff: invalid TIFF")

	// ErrTooLarge reports a page over MaxPixels, an IFD chain over
	// MaxPages, too many strips or tiles, or a stream over the bound
	// Decode reads from an io.Reader.
	ErrTooLarge = errors.New("tiff: image too large")

	// ErrUnsupported reports a valid TIFF feature this package does not
	// read or write; it matches errors.ErrUnsupported. See the package
	// doc for the list.
	ErrUnsupported = errs.Unsupported("tiff: unsupported TIFF feature")
)

// Compression is the TIFF Compression tag (259).
type Compression uint16

const (
	CompressionNone        Compression = 1     // no compression
	CompressionCCITTRLE    Compression = 2     // CCITT 1D run lengths without EOL codes, TIFF 6.0 section 10 (decode only)
	CompressionCCITTGroup3 Compression = 3     // CCITT Group 3 fax (T.4), 1D or 2D as T4Options says (decode only)
	CompressionCCITTGroup4 Compression = 4     // CCITT Group 4 fax (T.6) (decode only)
	CompressionLZW         Compression = 5     // LZW, TIFF 6.0 section 13
	CompressionJPEG        Compression = 7     // JPEG, TIFF Technical Note 2 (decode only)
	CompressionDeflate     Compression = 8     // zlib (Adobe Deflate); 32946 reads as this
	CompressionPackBits    Compression = 32773 // PackBits run-length (decode only)
)

// Photometric is the TIFF PhotometricInterpretation tag (262).
type Photometric uint16

const (
	PhotometricWhiteIsZero Photometric = 0 // grey, 0 is white
	PhotometricBlackIsZero Photometric = 1 // grey, 0 is black
	PhotometricRGB         Photometric = 2
	PhotometricPalette     Photometric = 3 // indexes into Page.Palette
	PhotometricSeparated   Photometric = 5 // CMYK
	PhotometricYCbCr       Photometric = 6 // only with CompressionJPEG
)

// Alpha says what a page's extra sample means (ExtraSamples, tag 338).
type Alpha uint8

const (
	AlphaNone         Alpha = iota // no alpha channel
	AlphaAssociated                // premultiplied alpha
	AlphaUnassociated              // straight alpha
)

// Page describes one image (IFD) of a file. The unexported fields hold
// where its strips or tiles are; use File.Decode to read the pixels.
type Page struct {
	Width, Height int
	// BitsPerSample is the bits of each sample: 1, 2, 4, 8 or 16 for the
	// pages this package decodes.
	BitsPerSample   int
	SamplesPerPixel int
	Photometric     Photometric
	Compression     Compression
	// Predictor is 1 (none) or 2 (horizontal differencing).
	Predictor int
	// Planar is true for PlanarConfiguration 2: each sample in its own
	// strips or tiles.
	Planar bool
	// Tiled is true for tiled pages; TileWidth and TileHeight are the
	// tile size. For strips, TileHeight is RowsPerStrip and TileWidth
	// the page width.
	Tiled                 bool
	TileWidth, TileHeight int
	Alpha                 Alpha
	// Palette is the ColorMap of a palette page, 8-bit (each 16-bit entry
	// shifted right 8), with 2^BitsPerSample entries.
	Palette color.Palette
	// XResolution and YResolution are pixels per ResolutionUnit (2 inch,
	// 3 centimetre, 1 none); zero when absent.
	XResolution, YResolution float64
	ResolutionUnit           int

	// Orientation says how the stored pixels are turned (tag 274), 1 to 8
	// as in EXIF: 1, also when the page does not say, is upright.
	// File.Decode returns the pixels as stored; image/exif's Orient turns
	// them.
	Orientation int
	// Reduced is set for a smaller copy of another image of the file, such
	// as a thumbnail or a preview, and Mask for a transparency mask of
	// another (NewSubfileType, or the older SubfileType for Reduced). Some
	// writers set them on pages that are neither.
	Reduced, Mask bool
	// HasSubIFDs is set for a page with directories of its own (tag 330),
	// which Pages does not list. Camera raw files often keep the full
	// picture there, behind a small one.
	HasSubIFDs bool
	// DNG is set for a page with a DNGVersion tag: the file is a camera
	// raw file in Adobe's DNG format, which this package does not develop.
	DNG bool
	// Camera is set when the page's Exif directory says how a picture was
	// taken: its exposure time, F-number, ISO speed or focal length.
	//
	// Experimental: what counts may change.
	Camera bool

	sampleFormat int
	fillOrder2   bool
	t4Options    int   // of a Group 3 page
	offsets      entry // StripOffsets or TileOffsets
	counts       entry // StripByteCounts or TileByteCounts
	// Where the ICC profile, XMP packet and JPEGTables are; read only
	// when asked for (File.ICC, File.XMP, File.Decode), so Open's memory
	// does not grow with what every page points at.
	icc, xmp, jpegTables entry
	bpsErr               error // BitsPerSample values that differ
	noPhotometric        bool  // no PhotometricInterpretation tag
}
