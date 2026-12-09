package wpt

import (
	"context"
	"image"
	"io/fs"

	"git.radon.win/radon/radlib-go/image/gfx"
)

// DefaultViewport is the WPT reftest viewport, 800 by 600 CSS pixels.
var DefaultViewport = image.Point{X: 800, Y: 600}

// RenderRequest asks a Renderer for one screenshot.
type RenderRequest struct {
	// URL is the test or reference URL, as Item.URL ("/css/x/a.html").
	URL string
	// Path is the file to load, relative to FS. FS is the vendored
	// subset root, so relative resources (images, fonts, stylesheets)
	// resolve against it. A renderer that needs a server instead uses a
	// server.Target and URL.
	Path string
	FS   fs.FS
	// Viewport is the size in CSS pixels; the image must be exactly this
	// size at DPR 1. Never zero in a request made by Run.
	Viewport image.Point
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
// concurrent use when RunOptions.Parallel is set. It returns the image on
// an opaque white background, as browsers screenshot. An error means the
// test result is ResultError; a panic is recovered and is ResultCrash.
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
// [0, 0], which accepts only 0.
type Range struct{ Min, Max int }

// Contains reports whether Min <= v <= Max.
func (r Range) Contains(v int) bool { return r.Min <= v && v <= r.Max }

// Fuzzy is WPT's fuzzy annotation: how far two screenshots may differ and
// still count as equal. MaxDifference bounds the largest per-channel
// difference (0-255) over all pixels; TotalPixels bounds the number of
// pixels that differ at all.
//
// The zero Fuzzy is exact: no pixel may differ. It never means "accept
// everything".
type Fuzzy struct {
	MaxDifference Range
	TotalPixels   Range
}

// Equal reports whether d counts as "the same" under f. As in wptrunner,
// identical images are always equal; otherwise d.MaxDifference and
// d.TotalPixels must both fall inside their ranges, so a range with a
// non-zero Min also catches an annotation that has become too loose.
// A Diff from images of different sizes is never equal.
func (f Fuzzy) Equal(d Diff) bool {
	if d.SizeMismatch {
		return false
	}
	if d.MaxDifference == 0 && d.TotalPixels == 0 {
		return true
	}
	return f.MaxDifference.Contains(d.MaxDifference) && f.TotalPixels.Contains(d.TotalPixels)
}

// Widen returns f with s added to both upper bounds. Run uses it to add a
// renderer's Slack to the test's own annotation. Negative slack fields
// count as zero.
func (f Fuzzy) Widen(s Slack) Fuzzy {
	if s.MaxDifference > 0 {
		f.MaxDifference.Max = min(255, f.MaxDifference.Max+s.MaxDifference)
	}
	if s.TotalPixels > 0 {
		f.TotalPixels.Max += s.TotalPixels
	}
	return f
}

// Slack is extra tolerance a renderer adds on top of every test's fuzzy
// annotation, for example GPU rasterisation differences in radui-go. It
// must be justified next to its use. The zero Slack adds nothing.
type Slack struct {
	MaxDifference int // added to Fuzzy.MaxDifference.Max, capped at 255
	TotalPixels   int // added to Fuzzy.TotalPixels.Max
}

// Diff is the result of comparing two screenshots.
type Diff struct {
	SizeMismatch  bool        // the images differ in size; other fields are zero
	MaxDifference int         // largest per-channel difference, 0-255
	TotalPixels   int         // pixels with any channel different
	Worst         image.Point // first pixel with MaxDifference, in row order
}

// Compare compares two screenshots channel by channel on their stored
// premultiplied values. On the opaque backgrounds reftests use, that is
// the same as comparing straight RGBA. It returns a Diff with
// SizeMismatch and ErrSizeMismatch when the sizes differ, and an error
// when either image is nil. It allocates nothing.
//
// This is WPT's metric. displaylist.Compare (MaxDelta, EdgeDelta,
// MaxFraction) is a different, oracle-versus-GPU metric; radui-go may
// run both, but expectations here are judged by this one.
func Compare(a, b *gfx.Surface) (Diff, error) {
	panic(unimplemented)
}

// DiffImage returns an image the size of a and b with differing pixels
// in red over a faded copy of a, for test artifacts. It returns nil if
// the sizes differ.
func DiffImage(a, b *gfx.Surface) *gfx.Surface {
	panic(unimplemented)
}

// ReftestOptions configures Run.Reftests.
type ReftestOptions struct {
	// Viewport defaults to DefaultViewport when zero.
	Viewport image.Point
	// Slack widens every fuzzy annotation; see Slack.
	Slack Slack
	// Filter selects the reftest items to run; nil runs every item of
	// type reftest. Print-reftests are not run (no paged media yet), so
	// they are neither failures nor stale.
	Filter func(*Item) bool
}
