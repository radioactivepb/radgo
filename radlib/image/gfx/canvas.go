package gfx

// Canvas is the drawing interface apps program against. *Surface is the
// CPU implementation; a GPU renderer can implement the same interface later
// without apps changing.
type Canvas interface {
	// Size returns the drawable size in device pixels.
	Size() (w, h int)

	Save()
	Restore()
	// SaveLayer is Save plus an offscreen layer composited at Restore.
	SaveLayer(alpha float64, mode BlendMode)
	// SaveFilterLayer is SaveLayer with a filter (CSS filter) run over
	// the layer at Restore.
	SaveFilterLayer(alpha float64, mode BlendMode, f Filter)
	SetAlpha(float64)
	// SetBlendMode sets how what is drawn from now on is put on what is
	// there. Some modes clear all of the clip around it: see BlendMode.
	SetBlendMode(BlendMode)
	Transform() Affine
	SetTransform(Affine)
	Concat(Affine)
	Translate(x, y float64)
	Scale(sx, sy float64)
	Rotate(rad float64)
	ClipRect(Rect)
	// ClipPath intersects the clip with the inside of a path, with
	// anti-aliased edges.
	ClipPath(*Path)
	ResetClip()

	// Clear replaces every pixel in the clip by the color, whatever the
	// opacity and the blend mode.
	Clear(Color)
	FillRect(Rect, Paint)
	Fill(*Path, Paint)
	Stroke(*Path, StrokeStyle, Paint)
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
