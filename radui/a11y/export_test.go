package a11y

// SplitLinks is what the macOS adapter makes its elements of, for the
// tests that build their tree with package widget.
func SplitLinks(t *Tree) *Tree {
	var p axPieces
	return p.split(t)
}
