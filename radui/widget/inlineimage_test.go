package widget

import (
	"context"
	"errors"
	"image"
	"image/color"
	"strings"
	"testing"

	"git.radon.win/radon/radgo/radlib/doc/markdown"
	"git.radon.win/radon/radgo/radui/a11y"
	"git.radon.win/radon/radgo/radui/gfx"
	"git.radon.win/radon/radgo/radui/text"
	"git.radon.win/radon/radgo/radui/window"
)

// redPicture returns a w×h picture filled with pure red.
func redPicture(w, h int) image.Image {
	m := image.NewRGBA(image.Rect(0, 0, w, h))
	for i := 0; i < len(m.Pix); i += 4 {
		m.Pix[i], m.Pix[i+3] = 255, 255
	}
	return m
}

// inlineBox returns where span k's picture is, in window coordinates.
func inlineBox(t *testing.T, rt *RichText, k int) gfx.Rect {
	t.Helper()
	box, ok := rt.lay.InlineRect(k)
	if !ok {
		t.Fatalf("span %d has no box", k)
	}
	wr := rt.WindowRect()
	box.X += wr.X
	box.Y += wr.Y
	return box
}

func TestRichTextInlineImage(t *testing.T) {
	var links []any
	pic := Span{Text: "a red square", Image: &InlineImage{Image: redPicture(20, 20)}}
	linked := Span{Text: "", Image: &InlineImage{Image: redPicture(10, 10)}, Link: "https://example.com"}
	rt := NewRichText(Plain("A "), pic, Plain(" in text, and "), linked, Plain(" a linked one."))
	rt.Selectable = true
	rt.OnLink = func(v any) { links = append(links, v) }
	r, host := newTestRoot(t, 400, 100, Column(rt).WithPadding(Pad(10)))
	snapshot(t, r, "richtext-inline")

	want := "A " + text.ObjectReplacement + " in text, and " + text.ObjectReplacement + " a linked one."
	if rt.Text() != want {
		t.Fatalf("Text = %q", rt.Text())
	}
	// Geometry: the picture's own size, bottom on the baseline, and the
	// line tall enough to hold it.
	box := inlineBox(t, rt, 1)
	ln := rt.lay.Lines[0]
	if box.W != 20 || box.H != 20 {
		t.Errorf("box %+v, want 20x20", box)
	}
	if got, want := box.Y+box.H, rt.WindowRect().Y+ln.Y; got != want {
		t.Errorf("box bottom %v, want the baseline %v", got, want)
	}
	if ln.Ascent < 20 {
		t.Errorf("line ascent %v below the picture's 20", ln.Ascent)
	}
	// The picture is drawn in its box.
	fb := host.Framebuffer()
	r.Paint(fb)
	c := color.RGBAModel.Convert(fb.At(int(box.X+box.W/2), int(box.Y+box.H/2))).(color.RGBA)
	if c.R < 250 || c.G > 5 || c.B > 5 {
		t.Errorf("middle of the box is %v, want red", c)
	}
	// Selecting everything copies the alternative text in its place.
	rt.Select(0, len(rt.Text()))
	if got := rt.SelectedText(); got != "A a red square in text, and  a linked one." {
		t.Errorf("SelectedText = %q", got)
	}
	// A selection over the picture alone.
	i := strings.Index(rt.Text(), text.ObjectReplacement)
	rt.Select(i, i+len(text.ObjectReplacement))
	if got := rt.SelectedText(); got != "a red square" {
		t.Errorf("picture selected: %q", got)
	}
	// Clicking the left half of the picture puts the caret before it.
	rt.Select(0, 0)
	click(r, box.X+3, box.Y+box.H/2)
	if a, b := rt.Selection(); a != i || b != i {
		t.Errorf("click in the picture's left half: selection %d-%d, want %d", a, b, i)
	}
	// The linked picture: hand cursor and OnLink.
	lbox := inlineBox(t, rt, 3)
	move(r, lbox.X+lbox.W/2, lbox.Y+lbox.H/2)
	if host.cursor != window.CursorPointer {
		t.Errorf("cursor over the linked picture = %v", host.cursor)
	}
	click(r, lbox.X+lbox.W/2, lbox.Y+lbox.H/2)
	if len(links) != 1 || links[0] != "https://example.com" {
		t.Errorf("links = %v", links)
	}
	// Accessibility: the paragraph reads the alternative text, the
	// picture is an image node, the linked one with no text a link
	// named by its address.
	tr := r.AccessTree("rt")
	if find(tr, a11y.RoleLabel, "A a red square in text, and https://example.com a linked one.") == nil {
		t.Errorf("no label with the alternative text:\n%s", dump(tr))
	}
	if find(tr, a11y.RoleImage, "a red square") == nil {
		t.Errorf("no image node:\n%s", dump(tr))
	}
	if find(tr, a11y.RoleLink, "https://example.com") == nil {
		t.Errorf("no link node for the linked picture:\n%s", dump(tr))
	}
}

func TestInlineImageSize(t *testing.T) {
	pic := redPicture(40, 20)
	for _, c := range []struct {
		name  string
		im    InlineImage
		maxW  float64
		wantW float64
		wantH float64
	}{
		{"natural", InlineImage{Image: pic}, 0, 40, 20},
		{"width", InlineImage{Image: pic, Width: 20}, 0, 20, 10},
		{"height", InlineImage{Image: pic, Height: 40}, 0, 80, 40},
		{"both", InlineImage{Image: pic, Width: 10, Height: 30}, 0, 10, 30},
		{"capped", InlineImage{Image: pic}, 30, 30, 15},
		{"fits", InlineImage{Image: pic}, 300, 40, 20},
		{"bad", InlineImage{Image: pic, Width: -1, Height: -1}, 0, 40, 20},
		{"empty", InlineImage{Image: image.NewRGBA(image.Rect(0, 0, 0, 0)), Width: 5}, 0, 5, 0},
		// Absurd sizes (#108 review): no overflow to Inf, no picture
		// taller or wider than MaxInlineImageSide.
		{"huge both", InlineImage{Image: pic, Width: 1e308, Height: 1e308}, 300, 300, 300},
		{"huge width", InlineImage{Image: pic, Width: 1e308}, 0, MaxInlineImageSide, MaxInlineImageSide / 2},
		// Only one side absurd (#108 re-review N1): scaled down to fit,
		// keeping the ratio, not the natural size.
		{"overflow width", InlineImage{Image: redPicture(1, 4), Width: 1e308}, 0, MaxInlineImageSide / 4, MaxInlineImageSide},
		{"overflow height", InlineImage{Image: redPicture(4, 1), Height: 1e308}, 0, MaxInlineImageSide, MaxInlineImageSide / 4},
		{"tall", InlineImage{Image: pic, Width: 10, Height: 1e9}, 0, 10 * (MaxInlineImageSide / 1e9), MaxInlineImageSide},
		{"tall natural", InlineImage{Image: redPicture(1, 100000)}, 0, 1 * (MaxInlineImageSide / 100000.0), MaxInlineImageSide},
	} {
		w, h := imageSize(&c.im, c.maxW)
		if w != c.wantW || h != c.wantH {
			t.Errorf("%s: %vx%v, want %vx%v", c.name, w, h, c.wantW, c.wantH)
		}
	}
	// In a narrow paragraph a wide picture shrinks to its width.
	rt := NewRichText(Span{Text: "wide", Image: &InlineImage{Image: redPicture(400, 100)}})
	newTestRoot(t, 120, 200, Column(rt).WithPadding(Pad(10)))
	box := inlineBox(t, rt, 0)
	if box.W != 100 || box.H != 25 {
		t.Errorf("wide picture box %+v, want 100x25", box)
	}
}

// An inline image with no picture shows its alternative text.
func TestRichTextInlineImageWaiting(t *testing.T) {
	rt := NewRichText(Plain("See "), Span{Text: "the chart", Image: &InlineImage{Src: "chart.png"}}, Plain("."))
	newTestRoot(t, 300, 100, rt)
	if rt.Text() != "See the chart." {
		t.Errorf("Text = %q", rt.Text())
	}
	if _, ok := rt.lay.InlineRect(1); ok {
		t.Error("a picture box with no picture")
	}
}

func TestMarkdownInlineImages(t *testing.T) {
	doc := markdown.Parse([]byte("Text ![a cat](cat.png) and [![logo](logo.png)](https://example.com) here."), nil)
	bs := MarkdownBlocks(doc)
	if len(bs) != 1 || bs[0].Kind != BlockParagraph {
		t.Fatalf("blocks %+v", bs)
	}
	var imgs []Span
	for _, s := range bs[0].Spans {
		if s.Image != nil {
			imgs = append(imgs, s)
		}
	}
	if len(imgs) != 2 {
		t.Fatalf("%d image spans in %+v", len(imgs), bs[0].Spans)
	}
	if imgs[0].Text != "a cat" || imgs[0].Image.Src != "cat.png" || imgs[0].Link != nil {
		t.Errorf("first image %+v %+v", imgs[0], *imgs[0].Image)
	}
	if imgs[1].Text != "logo" || imgs[1].Image.Src != "logo.png" || imgs[1].Link != "https://example.com" {
		t.Errorf("linked image %+v %+v", imgs[1], *imgs[1].Image)
	}
	// Parsed again, the blocks compare equal (a live preview keeps
	// the paragraph).
	again := MarkdownBlocks(markdown.Parse([]byte("Text ![a cat](cat.png) and [![logo](logo.png)](https://example.com) here."), nil))
	if !blockSame(&bs[0], &again[0]) {
		t.Error("the same source gives blocks that differ")
	}
}

// paraOf returns the RichText of the DocView's first block.
func paraOf(t *testing.T, d *DocView) *RichText {
	t.Helper()
	var rt *RichText
	Walk(d, func(w Widget) bool {
		rt, _ = w.(*RichText)
		return rt == nil
	})
	if rt == nil {
		t.Fatal("no paragraph")
	}
	return rt
}

func TestMarkdownViewInlineImageLoader(t *testing.T) {
	const src = "A ![tiny](t.png) picture."
	// No loader: the alternative text, linked to the picture's address.
	v := NewMarkdownView(src)
	var links []any
	v.OnLink = func(x any) { links = append(links, x) }
	r, _ := newTestRoot(t, 300, 100, v)
	rt := paraOf(t, &v.DocView)
	if rt.Text() != "A tiny picture." {
		t.Errorf("no loader: Text %q", rt.Text())
	}
	if n := clickLinks(r, &v.DocView); n != 1 || len(links) != 1 || links[0] != "t.png" {
		t.Errorf("no loader: clicked %d links, got %v", n, links)
	}
	// A loader: the picture flows in the text.
	var asked []any
	v = NewMarkdownView("")
	v.LoadImage = func(s any) image.Image { asked = append(asked, s); return redPicture(12, 12) }
	v.SetMarkdown(src)
	newTestRoot(t, 300, 100, v)
	rt = paraOf(t, &v.DocView)
	if len(asked) != 1 || asked[0] != "t.png" {
		t.Errorf("loader asked for %v", asked)
	}
	if rt.Text() != "A "+text.ObjectReplacement+" picture." {
		t.Errorf("with loader: Text %q", rt.Text())
	}
	if box := inlineBox(t, rt, 1); box.W != 12 || box.H != 12 {
		t.Errorf("box %+v", box)
	}
	// The block keeps no picture: the loader's answer is the view's.
	if v.Blocks()[0].Spans[1].Image.Image != nil {
		t.Error("LoadImage's picture was written into the blocks")
	}
}

func TestDocViewInlineImageAsync(t *testing.T) {
	d := NewDocView()
	dones := map[any]func(image.Image){}
	ctxs := map[any]context.Context{}
	d.LoadImageAsync = func(ctx context.Context, src any, done func(image.Image)) {
		dones[src], ctxs[src] = done, ctx
	}
	para := func(src string) Block {
		return Block{Kind: BlockParagraph, Spans: []Span{Plain("see "), {Text: "alt " + src, Image: &InlineImage{Src: src}}, Plain(" here")}}
	}
	d.SetBlocks([]Block{para("a.png")})
	// Done before the view is in a window: shown once it is.
	dones["a.png"](redPicture(16, 8))
	r, _ := newTestRoot(t, 300, 200, d)
	r.Frame()
	rt := paraOf(t, d)
	if rt.Text() != "see "+text.ObjectReplacement+" here" {
		t.Fatalf("after the early answer: %q", rt.Text())
	}
	if box := inlineBox(t, rt, 1); box.W != 16 || box.H != 8 {
		t.Errorf("box %+v", box)
	}
	if !errors.Is(ctxs["a.png"].Err(), context.Canceled) {
		t.Error("ctx not cancelled after done")
	}

	// Done after: the alternative text first, then the picture at the
	// next frame, in the same widget.
	d.SetBlocks([]Block{para("b.png")})
	rt = paraOf(t, d)
	if rt.Text() != "see alt b.png here" {
		t.Fatalf("waiting: %q", rt.Text())
	}
	w := d.Children()[0]
	ch := make(chan struct{})
	go func() { dones["b.png"](redPicture(10, 10)); close(ch) }()
	<-ch
	r.Frame()
	if d.Children()[0] != w {
		t.Error("the paragraph was rebuilt")
	}
	if rt.Text() != "see "+text.ObjectReplacement+" here" {
		t.Errorf("after the frame: %q", rt.Text())
	}
	if rt.spans[1].Link != nil {
		t.Errorf("the shown picture kept the waiting link %v", rt.spans[1].Link)
	}

	// Replacing the paragraph cancels its load and ignores its answer.
	d.SetBlocks([]Block{para("c.png")})
	d.SetBlocks([]Block{{Kind: BlockParagraph, Spans: []Span{Plain("gone")}}})
	if !errors.Is(ctxs["c.png"].Err(), context.Canceled) {
		t.Error("ctx of a replaced paragraph not cancelled")
	}
	dones["c.png"](redPicture(10, 10))
	r.Frame()
	if paraOf(t, d).Text() != "gone" {
		t.Errorf("after a dropped answer: %q", paraOf(t, d).Text())
	}
}
