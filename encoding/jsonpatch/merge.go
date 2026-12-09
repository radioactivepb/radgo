package jsonpatch

// MergePatch applies the JSON Merge Patch patch to doc (RFC 7396 section
// 2) and returns the result. If patch is an object, each member with a
// null value removes that member of doc, and each other member is merged
// recursively into doc's member of the same name (which is replaced by an
// empty object first if it is not an object). If patch is not an object,
// the result is patch itself; arrays are always replaced whole. doc and
// patch are trees of the types encoding/json decodes into an any.
//
// MergePatch does not modify doc or patch, and the result shares no maps
// or slices with either. It never fails on well-formed input: every merge
// patch applies to every document. It returns an error wrapping
// jsonpointer.ErrUnsupportedType for a Go type outside a JSON tree and a
// *LimitError past MaxDepth, MaxNodes or MaxWork. opt may be nil.
func MergePatch(doc, patch any, opt *Options) (any, error) {
	return nil, errUnimplemented
}

// MergePatchJSON is MergePatch for JSON text: it decodes doc and patch,
// numbers kept as json.Number, applies patch and returns the result as
// compact JSON. Numbers are written exactly as they appeared and object
// members keep their order, with added members at the end. Besides
// MergePatch's errors it returns errors wrapping ErrInvalidJSON or
// ErrDuplicateKey for bad input and a *LimitError past MaxInputSize. opt
// may be nil.
func MergePatchJSON(doc, patch []byte, opt *Options) ([]byte, error) {
	return nil, errUnimplemented
}

// CreateMergePatch returns a JSON Merge Patch that turns src into dst:
// MergePatch(src, result) is Equal to dst. If both are objects the patch
// holds, recursively, the members that differ: removed members as null,
// changed or added members as their new values, with arrays and
// differently typed values written whole. Otherwise the patch is dst
// itself. If src and dst are Equal the patch is an empty object (when dst
// is an object) or dst.
//
// RFC 7396 cannot set a member to null, so if dst has a null member that
// src lacks or that differs in src, CreateMergePatch returns an error
// wrapping ErrNotRepresentable rather than a patch that would remove it.
// Nulls inside arrays are fine, since arrays are written whole. It also
// returns errors wrapping jsonpointer.ErrUnsupportedType and *LimitError
// as MergePatch does. The result shares no maps or slices with src or dst.
// opt may be nil.
func CreateMergePatch(src, dst any, opt *Options) (any, error) {
	return nil, errUnimplemented
}

// CreateMergePatchJSON is CreateMergePatch for JSON text: it decodes src
// and dst, numbers kept as json.Number, and returns the patch as compact
// JSON with members in dst's order. Two numbers that are Equal but
// written differently (1 and 1.0) count as unchanged. Besides
// CreateMergePatch's errors it returns errors wrapping ErrInvalidJSON or
// ErrDuplicateKey for bad input and a *LimitError past MaxInputSize. opt
// may be nil.
func CreateMergePatchJSON(src, dst []byte, opt *Options) ([]byte, error) {
	return nil, errUnimplemented
}
