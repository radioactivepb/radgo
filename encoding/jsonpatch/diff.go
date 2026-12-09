package jsonpatch

// Diff returns a JSON Patch that turns src into dst: Apply(src, result)
// is Equal to dst. It is an optional part of the sketch (see DESIGN.md);
// the reviewer may defer it.
//
// The patch uses add, remove and replace only; it does not look for moves
// or copies and writes no test operations. Objects are compared member by
// member, in sorted name order so the output is deterministic. Arrays
// keep their common leading and trailing elements, diff elements at the
// same index recursively where both arrays still have them, and remove or
// add the rest; the patch is correct but not always the shortest. A value
// whose JSON type changes is replaced whole. Two numbers that are Equal
// but written differently count as unchanged. If src and dst are Equal
// the patch is empty, not nil.
//
// Diff does not modify src or dst, and the values in the patch share no
// maps or slices with them. It returns errors wrapping
// jsonpointer.ErrUnsupportedType for a Go type outside a JSON tree and a
// *LimitError past MaxDepth, MaxNodes, MaxWork or (for the result)
// MaxOperations. opt may be nil.
func Diff(src, dst any, opt *Options) (Patch, error) {
	return nil, errUnimplemented
}

// DiffJSON is Diff for JSON text: it decodes src and dst, numbers kept as
// json.Number, and returns the patch as JSON (see Patch.MarshalJSON).
// Object members are visited in dst's order, then members removed from
// src in src's order. Besides Diff's errors it returns errors wrapping
// ErrInvalidJSON or ErrDuplicateKey for bad input and a *LimitError past
// MaxInputSize. opt may be nil.
func DiffJSON(src, dst []byte, opt *Options) ([]byte, error) {
	return nil, errUnimplemented
}
