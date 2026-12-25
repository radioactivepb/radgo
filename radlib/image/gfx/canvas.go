package gfx

// Canvas is the drawing interface apps program against. *Surface is the
// CPU implementation, radui's gfx/gpu draws on the graphics card and
// gfx/pdfcanvas into a PDF page. The methods of Surface say in detail what
// each call draws.
//
// The state is a transform, a clip, an opacity and a blend mode; Save and
// Restore keep it. Lengths are in user coordinates, which the transform
// maps to device pixels, unless a method says otherwise.
type Canvas interface {
	// Size returns the drawable size in device pixels.
	Size() (w, h int)

	// Save pushes the current transform, clip, opacity and blend mode.
	Save()
	// Restore pops the state of the matching Save, and ends the layer of a
	// matching SaveLayer or SaveFilterLayer. Extra calls are ignored.
	Restore()
	// SaveLayer is Save plus an offscreen layer composited at Restore.
	SaveLayer(alpha float64, mode BlendMode)
	// SaveFilterLayer is SaveLayer with a filter (CSS filter) run over
	// the layer at Restore.
	SaveFilterLayer(alpha float64, mode BlendMode, f Filter)
	// SetAlpha sets the opacity of what is drawn from now on, from 0 to 1.
	SetAlpha(float64)
	// SetBlendMode sets how what is drawn from now on is put on what is
	// there. Some modes clear all of the clip around it: see BlendMode.
	SetBlendMode(BlendMode)
	// Transform returns the current transform.
	Transform() Affine
	// SetTransform replaces the current transform.
	SetTransform(Affine)
	// Concat applies a transform before the current one: later coordinates
	// pass through it first.
	Concat(Affine)
	// Translate moves the origin to (x, y).
	Translate(x, y float64)
	// Scale scales later drawing by sx across and sy down.
	Scale(sx, sy float64)
	// Rotate rotates later drawing by rad radians, clockwise on screen.
	Rotate(rad float64)
	// ClipRect intersects the clip with a rectangle, rounded to whole
	// device pixels; under a rotation, with the box around it.
	ClipRect(Rect)
	// ClipPath intersects the clip with the inside of a path, with
	// anti-aliased edges.
	ClipPath(*Path)
	// ResetClip makes the clip the whole canvas, or the whole layer inside
	// one.
	ResetClip()

	// Clear replaces every pixel in the clip by the color, whatever the
	// opacity and the blend mode.
	Clear(Color)
	// FillRect fills a rectangle.
	FillRect(Rect, Paint)
	// Fill fills a path by its fill rule. An empty path draws nothing.
	Fill(*Path, Paint)
	// Stroke draws the outline of a path; the transform scales its width.
	Stroke(*Path, StrokeStyle, Paint)
	// DrawImage draws all of src scaled into dst.
	DrawImage(src *Surface, dst Rect)
	// DrawMask paints through a coverage mask placed at a device pixel,
	// ignoring the transform. Text uses it for cached glyphs.
	DrawMask(m *Mask, x, y int, paint Paint)
	// DrawShadow paints a path's blurred shadow (offset and blur in
	// device pixels, canvas semantics).
	DrawShadow(p *Path, offset Point, blur float64, c Color)
	// BackdropFilter filters what is already drawn inside a path (CSS
	// backdrop-filter).
	BackdropFilter(p *Path, f Filter)
}

var _ Canvas = (*Surface)(nil)
