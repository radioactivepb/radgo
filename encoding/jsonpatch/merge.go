package jsonpatch

// MergePatch applies the JSON Merge Patch patch to doc and returns the
// result, following the algorithm of RFC 7396 section 2 exactly:
//
//	define MergePatch(Target, Patch):
//	  if Patch is an Object:
//	    if Target is not an Object:
//	      Target = {} # Ignore the contents and set it to an empty Object
//	    for each Name/Value pair in Patch:
//	      if Value is null:
//	        if Name exists in Target:
//	          remove the Name/Value pair from Target
//	      else:
//	        Target[Name] = MergePatch(Target[Name], Value)
//	    return Target
//	  else:
//	    return Patch
//
// So a patch that is not an object (a string, number, boolean, null or
// array) replaces the target whole; arrays are never merged element by
// element. A member whose patch value is null is removed; any other
// member is merged recursively, and where the target has no such member
// (or a non-object one) the merge starts from an empty object, which is
// why {} patched with {"a":{"bb":{"ccc":null}}} gives {"a":{"bb":{}}}
// (RFC 7396 appendix A). A merge patch cannot set a value to null.
//
// doc and patch are JSON values as described at Patch.Apply. Every merge
// patch applies to every document, so the only errors are
// jsonpointer.ErrUnsupportedType for an unsupported Go value and a
// *LimitError past MaxDepth, MaxNodes or MaxWork. opt may be nil.
//
// MergePatch does not modify doc or patch, and the result shares no maps
// or slices with either. Safe for concurrent use.
//
// Not implemented yet: it returns an error matching errors.ErrUnsupported.
func MergePatch(doc, patch any, opt *Options) (any, error) {
	return nil, errUnimplemented
}

// MergePatchJSON is MergePatch for JSON text: it decodes doc and patch,
// keeping number text, applies patch, and returns the result as compact
// JSON, the usual way to serve an HTTP PATCH request with media type
// application/merge-patch+json. Numbers are written exactly as they
// appeared; object members keep doc's order, and members the patch adds
// go at the end in the patch's order; strings are written as described at
// Patch.ApplyJSON. Besides MergePatch's errors it returns a *SyntaxError
// for input that is not valid JSON, has a duplicate member name (Err
// ErrDuplicateKey) or is over MaxSize, MaxDepth or MaxNodes (Err a
// *LimitError). opt may be nil; its UseNumber is ignored. The result does
// not alias the inputs. Safe for concurrent use.
//
// Not implemented yet: it returns an error matching errors.ErrUnsupported.
func MergePatchJSON(doc, patch []byte, opt *Options) ([]byte, error) {
	return nil, errUnimplemented
}

// CreateMergePatch returns a JSON Merge Patch that turns src into dst:
// MergePatch(src, result) is Equal to dst. opt may be nil.
//
// If src and dst are both objects, the patch is an object holding,
// recursively, the members that differ: a member removed from src as
// null, a member added or changed as its new value (written whole unless
// both old and new values are objects, which recurse). Otherwise the
// patch is a copy of dst. If src and dst are Equal the patch is {} when
// both are objects (and dst itself otherwise, which a merge applies as a
// no-op replacement).
//
// Because null means "remove", a null in dst can be kept but never
// written. CreateMergePatch returns an error wrapping
// ErrNotRepresentable if dst holds a null reached from its root through
// objects only (a null inside an array is fine, arrays being written
// whole) unless src holds a null at the same path, with every ancestor on
// that path an object in src too. Examples that fail: src 1, dst
// {"a":null}; src {"a":1}, dst {"a":null}; src {"a":1}, dst
// {"a":{"b":null}}. A null at the root of dst is fine (the patch is
// null, which replaces the document with null).
//
// Two numbers that are Equal but written differently (1 and 1.0) count
// as unchanged. It also returns jsonpointer.ErrUnsupportedType and
// *LimitError errors as MergePatch does. CreateMergePatch does not modify
// src or dst and the result shares no maps or slices with them. Safe for
// concurrent use.
//
// Not implemented yet: it returns an error matching errors.ErrUnsupported.
func CreateMergePatch(src, dst any, opt *Options) (any, error) {
	return nil, errUnimplemented
}

// CreateMergePatchJSON is CreateMergePatch for JSON text: it decodes src
// and dst, keeping number text, and returns the patch as compact JSON.
// In each object of the patch, changed and added members come first in
// dst's order, then removed members (as null) in src's order; DiffJSON
// uses the same order. Besides CreateMergePatch's errors it returns a
// *SyntaxError for input that is not valid JSON, has a duplicate member
// name or is over MaxSize, MaxDepth or MaxNodes. opt may be nil; its
// UseNumber is ignored. Safe for concurrent use.
//
// Not implemented yet: it returns an error matching errors.ErrUnsupported.
func CreateMergePatchJSON(src, dst []byte, opt *Options) ([]byte, error) {
	return nil, errUnimplemented
}
