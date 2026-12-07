package gfx

// Canvas is the drawing interface apps program against. *Surface is the
// CPU implementation; a GPU renderer can implement the same interface later
// without apps changing.
type Canvas interface {
	// Size returns the drawable size in device pixels.
	Size() (w, h int)

	Save()
	Restore()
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

	Clear(Color)
	FillRect(Rect, Paint)
	Fill(*Path, Paint)
	Stroke(*Path, StrokeStyle, Paint)
	DrawImage(src *Surface, dst Rect)
	// DrawMask paints through a coverage mask placed at a device pixel,
	// ignoring the transform. Text uses it for cached glyphs.
	DrawMask(m *Mask, x, y int, paint Paint)
}

var _ Canvas = (*Surface)(nil)
