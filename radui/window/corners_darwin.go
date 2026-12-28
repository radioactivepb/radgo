package window

// cornersChanged is for SetCorners: macOS rounds every titled window, which
// ours are also without decorations, and has no public way to stop it.
func (cw *cocoaWindow) cornersChanged() bool { return cw.w.corners != CornersSquare }

var _ cornersBackend = (*cocoaWindow)(nil)
