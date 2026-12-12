package pdf

import "testing"

// The documented default limits are exported and are what Open applies.
func TestDefaultLimits(t *testing.T) {
	if DefaultMaxStreamSize != 512<<20 || DefaultMaxDecodeTotal != 16<<30 {
		t.Fatalf("DefaultMaxStreamSize %d, DefaultMaxDecodeTotal %d", DefaultMaxStreamSize, DefaultMaxDecodeTotal)
	}
	r := &Reader{}
	r.applyDefaults(nil)
	if r.opt.MaxStreamSize != DefaultMaxStreamSize || r.opt.MaxDecodeTotal != DefaultMaxDecodeTotal {
		t.Errorf("zero Options: %+v", r.opt)
	}
}
