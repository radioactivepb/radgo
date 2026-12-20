package wpt

import (
	"context"
	"crypto/x509"
	"image"
	"io/fs"
	"net"

	"git.radon.win/radon/radgo/radlib/image/gfx"
)

// DefaultViewport is the WPT reftest viewport, 800 by 600 CSS pixels.
var DefaultViewport = image.Point{X: 800, Y: 600}

// Network is how a Renderer or Engine reaches a WPT server: a dialer that
// maps every WPT host to the server, and the CA of its certificate.
// server.Target satisfies it. A nil Network means files only.
type Network interface {
	DialContext(ctx context.Context, network, addr string) (net.Conn, error)
	RootCAs() *x509.CertPool
}

// RenderRequest asks a Renderer for one screenshot.
type RenderRequest struct {
	// URL is the test or reference URL, as Item.URL ("/css/x/a.html").
	URL string
	// Path is the file to load, relative to FS. FS is the vendored
	// subset root, so relative resources resolve against it.
	Path string // file to load, slash separated
	FS   fs.FS  // vendored subset root; shared, read-only
	// BaseURL and Net are set when the run uses a server: load
	// BaseURL+URL through Net instead of FS.
	BaseURL string  // e.g. "http://web-platform.test:8000", or ""
	Net     Network // nil for files only
	// Viewport is the size in CSS pixels (the test's Item.Viewport, else
	// ReftestOptions.Viewport, else DefaultViewport) and DPR the device
	// pixel ratio (1 unless the test sets one). The image must be exactly
	// Viewport times DPR, rounded down.
	Viewport image.Point // CSS pixels, never zero
	DPR      float64     // device pixels per CSS pixel, at least 1
	// Item is the manifest item when URL is a test, or nil when it is a
	// plain reference file.
	Item *Item
}

// Renderer turns a test or reference file into pixels. The CPU path
// (web/layout, then the display list, then displaylist.Replay onto a
// gfx.Surface) and radui-go's GPU path (read back into a gfx.Surface)
// both implement it.
//
// Render must be deterministic for the same request and safe for
// concurrent use when RunOptions.Parallel is set. ctx carries the test's
// timeout (Item.Timeout times RunOptions.TimeoutMultiplier); running past
// it is ResultTimeout. The image must be opaque: paint on white first, as
// browsers screenshot. An error is ResultError, except ErrReftestWait
// (ResultNotRun); a panic is recovered and is ResultCrash.
//
// The returned Surface is handed over: Run may keep it in its cache until
// the Run ends, so the Renderer must not draw into it again. Units: the
// request is in CSS pixels, the Surface in device pixels.
type Renderer interface {
	Render(ctx context.Context, req RenderRequest) (*gfx.Surface, error)
}

// RendererFunc adapts a function to Renderer.
type RendererFunc func(ctx context.Context, req RenderRequest) (*gfx.Surface, error)

// Render calls f.
func (f RendererFunc) Render(ctx context.Context, req RenderRequest) (*gfx.Surface, error) {
	return f(ctx, req)
}

// Range is an inclusive integer range [Min, Max]. The zero Range is
// [0, 0].
type Range struct {
	Min int // smallest accepted value
	Max int // largest accepted value
}

// Contains reports whether Min <= v <= Max.
func (r Range) Contains(v int) bool { return r.Min <= v && v <= r.Max }

// Fuzzy is WPT's fuzzy annotation: how far two screenshots may differ and
// still count as equal. MaxDifference bounds the largest per-channel
// difference (0-255); TotalPixels bounds the number of differing pixels.
//
// The zero Fuzzy, like wptrunner's ((0,0),(0,0)) and "no annotation",
// means exact equality. It never means "accept everything".
type Fuzzy struct {
	MaxDifference Range // per-channel difference, 0-255
	TotalPixels   Range // number of differing pixels
}

// Equal reports whether d counts as "the same" under f. It is wptrunner's
// check_pass (tools/wptrunner/wptrunner/executors/base.py, checked at
// commit 864e30c49c13): for the zero Fuzzy, d must have no differing
// pixel; otherwise d is equal when TotalPixels is 0 and
// f.TotalPixels.Min is 0, or when MaxDifference is 0 and
// f.MaxDifference.Min is 0, or when both values fall inside their
// ranges. So a range with a non-zero Min rejects identical images, as
// upstream does.
func (f Fuzzy) Equal(d Diff) bool {
	if f == (Fuzzy{}) {
		return d.TotalPixels == 0 && d.MaxDifference == 0
	}
	return (d.TotalPixels == 0 && f.TotalPixels.Min == 0) ||
		(d.MaxDifference == 0 && f.MaxDifference.Min == 0) ||
		(f.MaxDifference.Contains(d.MaxDifference) && f.TotalPixels.Contains(d.TotalPixels))
}

// Widen returns f with s added to both upper bounds. Negative slack
// fields count as zero. Widening the zero Fuzzy turns exact equality into
// [0, s] ranges.
func (f Fuzzy) Widen(s Slack) Fuzzy {
	if s.MaxDifference > 0 {
		f.MaxDifference.Max = min(255, f.MaxDifference.Max+s.MaxDifference)
	}
	if s.TotalPixels > 0 {
		f.TotalPixels.Max += s.TotalPixels
	}
	return f
}

// Slack is blanket extra tolerance a renderer adds to every comparison,
// for example GPU rasterisation differences in radui-go. Per-test
// tolerance belongs in a "fuzzy" line of the expectation file instead.
// The zero Slack adds nothing.
type Slack struct {
	MaxDifference int // added to Fuzzy.MaxDifference.Max, capped at 255
	TotalPixels   int // added to Fuzzy.TotalPixels.Max
}

// Diff is the result of comparing two screenshots, a plain value. Pixel
// coordinates are device pixels from the top left.
type Diff struct {
	MaxDifference int         // largest per-channel difference over R, G, B, 0-255
	TotalPixels   int         // pixels with any of R, G, B different
	Worst         image.Point // first pixel with MaxDifference, in row order
}

// Compare compares two screenshots on R, G and B, as wptrunner does
// after converting to RGB. Alpha is not compared, but every pixel of
// both images must be opaque, so premultiplied and straight values agree;
// otherwise it returns ErrNotOpaque. It returns ErrSizeMismatch when the
// sizes differ and an error when either image is nil. It allocates
// nothing.
//
// This is WPT's metric. displaylist.Compare (MaxDelta, EdgeDelta,
// MaxFraction) is a different, oracle-versus-GPU metric; radui-go may run
// both, but expectations here are judged by this one. Compare only reads
// a and b, keeps no reference to them, and is safe to call concurrently
// on images nobody is drawing into.
func Compare(a, b *gfx.Surface) (Diff, error) {
	panic(unimplemented)
}

// diffImage returns differing pixels in red over a faded copy of a, for
// test artifacts (ArtifactsEnv).
func diffImage(a, b *gfx.Surface) *gfx.Surface {
	panic(unimplemented)
}

// ReftestOptions configures Run.Reftests. The zero value runs every
// reftest from files at the default viewport with no extra slack.
type ReftestOptions struct {
	// Viewport is used for tests without their own viewport-size;
	// DefaultViewport when zero.
	Viewport image.Point
	// Slack widens every resolved fuzzy range; see Slack.
	Slack Slack
	// BaseURL and Net, when set, are passed to the Renderer so it loads
	// through a server (see server.Connect).
	BaseURL string  // server base URL, or "" for files
	Net     Network // nil for files only
	// Filter selects the reftest items to run; nil runs every item of
	// type reftest. Print-reftests are not run (no paged media yet), so
	// they are neither failures nor stale.
	Filter func(*Item) bool
}
