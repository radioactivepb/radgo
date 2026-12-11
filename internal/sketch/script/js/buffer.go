package js

// NewArrayBuffer returns an ArrayBuffer of r that takes ownership of data:
// the caller must not use data afterwards. Its length is charged to the
// agent; past Limits.HeapBytes it returns a RangeError *Exception and
// allocates nothing.
func (r *Realm) NewArrayBuffer(data []byte) (*Object, error) { panic("unimplemented") }

// BufferSource is the bytes behind an ArrayBuffer, SharedArrayBuffer,
// TypedArray or DataView (WebIDL BufferSource and [AllowShared]).
type BufferSource struct {
	// Bytes aliases the buffer's store. It is valid only until JavaScript
	// next runs (a detach, resize or transfer may replace the store) and
	// must not be kept. nil when detached or out of bounds.
	Bytes []byte
	// Shared is true for a SharedArrayBuffer store: other agents may
	// write it concurrently (not before multi-agent support lands).
	Shared   bool
	Detached bool
}

// BufferSourceOf returns the bytes behind v and true, or false if v is
// not a buffer or view. It never runs JavaScript.
func BufferSourceOf(v Value) (BufferSource, bool) { panic("unimplemented") }

// DetachArrayBuffer is DetachArrayBuffer(o, key): postMessage transfer,
// $262.detachArrayBuffer. key must match [[ArrayBufferDetachKey]]
// (undefined for ordinary buffers); otherwise TypeError.
func (r *Realm) DetachArrayBuffer(o *Object, key Value) error { panic("unimplemented") }
