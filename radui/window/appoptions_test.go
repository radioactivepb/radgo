//go:build !darwin

package window

import "testing"

// NewAppWithOptions keeps its own copy of the options. What macOS does
// with them is in cocoaappoptions_darwin_test.go.
func TestNewAppWithOptions(t *testing.T) {
	o := AppOptions{NoSystemTabs: true, NoSystemFullScreenItem: true}
	want := o
	a := NewAppWithOptions(&o)
	defer a.Close()
	o = AppOptions{}
	if a.opts != want {
		t.Errorf("options %+v, want %+v", a.opts, want)
	}
	for _, a := range []*App{NewAppWithOptions(nil), NewApp()} {
		if a.opts != (AppOptions{}) {
			t.Errorf("default options %+v", a.opts)
		}
		a.Close()
	}
}
