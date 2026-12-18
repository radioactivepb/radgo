package widget

import (
	"bytes"
	"errors"
	"image"
	"image/color"
	"image/color/palette"
	"image/gif"
	"image/png"
	"os"
	"testing"
	"time"

	"git.radon.win/radon/radlib-go/v2/image/gifanim"
	"git.radon.win/radon/radui-go/v2/gfx"
)

// animImgColors are the colours of animImgGIF's frames.
var animImgColors = []color.RGBA{{255, 0, 0, 255}, {0, 255, 0, 255}, {0, 0, 255, 255}}

// animImgGIF returns a 4x4 GIF of one solid frame per animImgColors,
// each shown 100ms, played loops times (0 forever).
func animImgGIF(t testing.TB, loops int) []byte {
	g := &gif.GIF{LoopCount: loops}
	switch loops {
	case 0:
	case 1:
		g.LoopCount = -1 // image/gif: play once
	default:
		g.LoopCount = loops - 1 // image/gif counts repeats
	}
	for _, c := range animImgColors {
		p := image.NewPaletted(image.Rect(0, 0, 4, 4), palette.Plan9)
		for i := range p.Pix {
			p.Pix[i] = uint8(p.Palette.Index(c))
		}
		g.Image = append(g.Image, p)
		g.Delay = append(g.Delay, 10)
	}
	var b bytes.Buffer
	if err := gif.EncodeAll(&b, g); err != nil {
		t.Fatal(err)
	}
	return b.Bytes()
}

// animImgRig is an animated Image in a Root on a test clock.
type animImgRig struct {
	r   *Root
	im  *Image
	now time.Time
}

func newAnimImgRig(t *testing.T, loops int, wrap func(*Image) Widget) *animImgRig {
	a, err := DecodeAnimation(animImgGIF(t, loops), nil)
	if err != nil {
		t.Fatal(err)
	}
	g := &animImgRig{im: &Image{}, now: time.Unix(1000, 0)}
	g.im.SetAnimation(a)
	content := Widget(g.im)
	if wrap != nil {
		content = wrap(g.im)
	}
	g.r, _ = newTestRoot(t, 100, 100, content)
	g.r.clock = func() time.Time { return g.now }
	g.r.Frame()
	return g
}

// step moves the clock by d and runs a frame.
func (g *animImgRig) step(d time.Duration) {
	g.now = g.now.Add(d)
	g.r.Frame()
}

// frame returns the index in animImgColors of the frame shown.
func (g *animImgRig) frame(t *testing.T) int {
	t.Helper()
	c := g.im.src.Pixel(1, 1)
	for i, want := range animImgColors {
		if c.R == want.R && c.G == want.G && c.B == want.B {
			return i
		}
	}
	t.Fatalf("pixel %v is no frame's colour", c)
	return -1
}

func TestAnimatedImagePlays(t *testing.T) {
	g := newAnimImgRig(t, 0, nil)
	if !g.im.Animated() {
		t.Fatal("not Animated")
	}
	if f := g.frame(t); f != 0 {
		t.Fatalf("first frame %d", f)
	}
	g.step(50 * time.Millisecond)
	if f := g.frame(t); f != 0 {
		t.Fatalf("advanced early: frame %d at 50ms", f)
	}
	want := []int{1, 2, 0, 1} // loops forever
	for i, w := range want {
		g.step(50 * time.Millisecond)
		g.step(50 * time.Millisecond)
		if f := g.frame(t); f != w {
			t.Fatalf("step %d: frame %d, want %d", i, f, w)
		}
	}
}

func TestAnimatedImageLoopCount(t *testing.T) {
	g := newAnimImgRig(t, 1, nil)
	for i := 0; i < 10; i++ {
		g.step(100 * time.Millisecond)
	}
	if f := g.frame(t); f != 2 {
		t.Fatalf("after one play shows frame %d, want the last (2)", f)
	}
	if d := g.r.Deadline(); d != -1 {
		t.Fatalf("finished animation keeps the loop awake: Deadline %v", d)
	}
}

func TestAnimatedImageHiddenStops(t *testing.T) {
	g := newAnimImgRig(t, 0, func(im *Image) Widget { return Column(im) })
	g.step(100 * time.Millisecond)
	if f := g.frame(t); f != 1 {
		t.Fatalf("frame %d, want 1", f)
	}
	col := g.im.Parent().(*Flex)
	col.SetHidden(true) // an ancestor, not the Image itself
	for i := 0; i < 5; i++ {
		g.step(100 * time.Millisecond)
	}
	f := g.frame(t)
	if f > 2 {
		t.Fatalf("frame %d", f)
	}
	if d := g.r.Deadline(); d != -1 {
		t.Fatalf("hidden animation keeps the loop awake: Deadline %v", d)
	}
	g.step(time.Second)
	if g.frame(t) != f {
		t.Fatal("advanced while hidden")
	}
	col.SetHidden(false)
	g.step(0) // painted: the shown frame now stays its full time
	g.step(100 * time.Millisecond)
	if got := g.frame(t); got != (f+1)%3 {
		t.Fatalf("after showing again frame %d, want %d", got, (f+1)%3)
	}
}

func TestAnimatedImageOffscreenStops(t *testing.T) {
	var sv *ScrollView
	g := newAnimImgRig(t, 0, func(im *Image) Widget {
		filler := NewImage(image.NewRGBA(image.Rect(0, 0, 10, 400)))
		sv = NewScrollView(Column(filler, im))
		return sv
	})
	for i := 0; i < 5; i++ {
		g.step(100 * time.Millisecond)
	}
	if f := g.frame(t); f != 0 {
		t.Fatalf("offscreen image advanced to frame %d", f)
	}
	if d := g.r.Deadline(); d != -1 {
		t.Fatalf("offscreen animation keeps the loop awake: Deadline %v", d)
	}
	sv.ScrollTo(gfx.Point{Y: 400})
	g.step(0)
	g.step(100 * time.Millisecond)
	if f := g.frame(t); f != 1 {
		t.Fatalf("scrolled into view: frame %d, want 1", f)
	}
	sv.ScrollTo(gfx.Point{})
	for i := 0; i < 5; i++ {
		g.step(100 * time.Millisecond)
	}
	if f := g.frame(t); f > 2 {
		t.Fatalf("frame %d", f)
	}
	if d := g.r.Deadline(); d != -1 {
		t.Fatalf("scrolled away, animation keeps the loop awake: Deadline %v", d)
	}
}

// An Image leaving the tree drops its pending frame timer, so the loop
// can sleep, and plays on once it is back in a tree and painted.
func TestAnimatedImageDetachReattach(t *testing.T) {
	g := newAnimImgRig(t, 0, func(im *Image) Widget { return Column(im) })
	g.step(100 * time.Millisecond)
	if f := g.frame(t); f != 1 {
		t.Fatalf("frame %d, want 1", f)
	}
	col := g.im.Parent().(*Flex)
	col.Remove(g.im)
	g.step(0)
	if d := g.r.Deadline(); d != -1 {
		t.Fatalf("detached animation keeps the loop awake: Deadline %v", d)
	}
	if a := g.im.play; a == nil || a.cancel != nil {
		t.Fatal("detached Image kept its frame timer")
	}
	for i := 0; i < 5; i++ {
		g.step(100 * time.Millisecond)
	}
	if f := g.frame(t); f != 1 {
		t.Fatalf("advanced while detached: frame %d", f)
	}
	col.Add(g.im)
	g.step(0) // painted: the shown frame now stays its full time
	if d := g.r.Deadline(); d <= 0 {
		t.Fatalf("reattached: Deadline %v, want the frame timer", d)
	}
	g.step(50 * time.Millisecond)
	if f := g.frame(t); f != 1 {
		t.Fatalf("reattached: advanced early to frame %d", f)
	}
	g.step(50 * time.Millisecond)
	if f := g.frame(t); f != 2 {
		t.Fatalf("reattached: frame %d, want 2", f)
	}
	g.step(100 * time.Millisecond)
	if f := g.frame(t); f != 0 {
		t.Fatalf("reattached: frame %d, want 0", f)
	}
}

func TestAnimatedImagePaused(t *testing.T) {
	g := newAnimImgRig(t, 0, nil)
	g.im.SetPaused(true)
	for i := 0; i < 5; i++ {
		g.step(100 * time.Millisecond)
	}
	if f := g.frame(t); f != 0 || !g.im.Paused() {
		t.Fatalf("paused image at frame %d (Paused %v)", f, g.im.Paused())
	}
	if d := g.r.Deadline(); d != -1 {
		t.Fatalf("paused animation keeps the loop awake: Deadline %v", d)
	}
	g.im.SetPaused(false)
	g.step(0)
	g.step(100 * time.Millisecond)
	if f := g.frame(t); f != 1 {
		t.Fatalf("resumed: frame %d, want 1", f)
	}
}

func TestAnimatedImageSetImageEnds(t *testing.T) {
	g := newAnimImgRig(t, 0, nil)
	g.im.SetImage(image.NewRGBA(image.Rect(0, 0, 2, 2)))
	if g.im.Animated() {
		t.Fatal("still Animated after SetImage")
	}
	for i := 0; i < 3; i++ {
		g.step(100 * time.Millisecond)
	}
	if d := g.r.Deadline(); d != -1 {
		t.Fatalf("Deadline %v after SetImage", d)
	}
	g.im.SetAnimation(nil)
	if g.im.src != nil {
		t.Fatal("SetAnimation(nil) left a picture")
	}
}

func TestDecodeAnimationFormats(t *testing.T) {
	still := new(bytes.Buffer)
	if err := png.Encode(still, image.NewRGBA(image.Rect(0, 0, 3, 2))); err != nil {
		t.Fatal(err)
	}
	read := func(name string) []byte {
		b, err := os.ReadFile("testdata/anim/" + name)
		if err != nil {
			t.Fatal(err)
		}
		return b
	}
	for _, c := range []struct {
		name   string
		data   []byte
		frames int
	}{
		{"gif", animImgGIF(t, 0), 3},
		{"apng", read("a_RGBA_d2_b0.png"), 5},
		{"webp", read("anim_ll.webp"), 0},
		{"still png", still.Bytes(), 1},
	} {
		a, err := DecodeAnimation(c.data, nil)
		if err != nil {
			t.Errorf("%s: %v", c.name, err)
			continue
		}
		if c.frames > 0 && len(a.Frames) != c.frames || len(a.Frames) == 0 {
			t.Errorf("%s: %d frames, want %d", c.name, len(a.Frames), c.frames)
		}
		im := &Image{}
		im.SetAnimation(a)
		if im.src == nil || im.src.W != a.Width || im.src.H != a.Height {
			t.Errorf("%s: no picture of %dx%d", c.name, a.Width, a.Height)
		}
		if im.Animated() != (len(a.Frames) > 1) {
			t.Errorf("%s: Animated %v with %d frames", c.name, im.Animated(), len(a.Frames))
		}
	}
	if _, err := DecodeAnimation([]byte("not an image at all"), nil); !errors.Is(err, ErrAnimationFormat) {
		t.Errorf("garbage: %v, want ErrAnimationFormat", err)
	}
	// 4x4x3 frames at 4 bytes per pixel is 192 bytes, plus the canvas.
	if _, err := DecodeAnimation(animImgGIF(t, 0), &AnimationOptions{MaxBytes: 100}); !errors.Is(err, gifanim.ErrTooLarge) {
		t.Errorf("over MaxBytes: %v, want gifanim.ErrTooLarge", err)
	}
}

// animCopyFrame must give the pixels gfx.FromImage gives.
func TestAnimCopyFrameMatchesFromImage(t *testing.T) {
	src := image.NewNRGBA(image.Rect(0, 0, 16, 16))
	for i := range src.Pix {
		src.Pix[i] = uint8(i * 37)
	}
	want := gfx.FromImage(src)
	got := gfx.NewSurface(16, 16)
	animCopyFrame(got, src)
	if !bytes.Equal(got.Pix, want.Pix) {
		t.Fatal("animCopyFrame differs from gfx.FromImage")
	}
}
