package jsonpatch

// Diff returns a JSON Patch that turns src into dst: applying the result
// to src gives a document Equal to dst. opt may be nil.
//
// The patch uses add, remove and replace only; it does not look for
// moves or copies and writes no test operations. Objects are compared
// member by member, in sorted name order so the output is deterministic:
// removed members become remove, added members add, and changed members
// replace (or recurse, when both old and new values are objects or both
// are arrays). Arrays keep their common leading and trailing elements,
// recurse into positions both arrays still have, then remove surplus
// elements from the back or add new ones at the end; the patch is
// correct and found in linear time, but not always the shortest. A value
// whose JSON type changes is replaced whole. Two numbers that are Equal
// but written differently count as unchanged. If src and dst are Equal
// the result is an empty, non-nil Patch.
//
// src and dst are JSON values as described at Patch.Apply. Errors:
// jsonpointer.ErrUnsupportedType for an unsupported Go value and a
// *LimitError past MaxDepth, MaxNodes, MaxWork or, for the result,
// MaxOperations. Diff does not modify src or dst, and the values in the
// patch share no maps or slices with them. Safe for concurrent use.
//
// Not implemented yet: it returns an error matching errors.ErrUnsupported.
func Diff(src, dst any, opt *Options) (Patch, error) {
	return nil, errUnimplemented
}

// DiffJSON is Diff for JSON text: it decodes src and dst, keeping number
// text, and returns the patch encoded as Patch.MarshalJSON does. In each
// object, changed and added members are visited in dst's order, then
// removed members in src's order (the same order as
// CreateMergePatchJSON). Besides Diff's errors it returns a *SyntaxError
// for input that is not valid JSON, has a duplicate member name or is
// over MaxSize, MaxDepth or MaxNodes. opt may be nil; its UseNumber is
// ignored. Safe for concurrent use.
//
// Not implemented yet: it returns an error matching errors.ErrUnsupported.
func DiffJSON(src, dst []byte, opt *Options) ([]byte, error) {
	return nil, errUnimplemented
}
