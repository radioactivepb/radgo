//go:build linux

package window

import "testing"

// RenderTest is the fixture of the Renderer tests for package window_test,
// which can use package widget.
type RenderTest struct{ f *renderFixture }

func NewRenderTest(t *testing.T, o Options) *RenderTest {
	return &RenderTest{newRenderFixture(t, renderWlOptions{serverDeco: true}, o)}
}

// NewTitleBarTest is NewRenderTest where RadUI draws the title bar.
func NewTitleBarTest(t *testing.T, o Options) *RenderTest {
	return &RenderTest{newRenderFixture(t, renderWlOptions{}, o)}
}
func (x *RenderTest) Window() *Window   { return x.f.w }
func (x *RenderTest) FailEnd(e error)   { x.f.r.endErr = e }
func (x *RenderTest) FailReady(e error) { x.f.r.readyErr = e }
func (x *RenderTest) Kinds() []string   { return x.f.kinds() }
func (x *RenderTest) Events() []Event   { return x.f.events() }
func (x *RenderTest) Opening(on bool)   { x.f.r.opening = on }

// Popups returns the number of open popups of the window.
func (x *RenderTest) Popups() int { return len(x.f.w.children) }
