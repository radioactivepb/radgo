package widget

import (
	"context"
	"errors"
	"image"
	"image/color"
	"testing"

	"git.radon.win/radon/radlib-go/v2/web/html"
	"git.radon.win/radon/radui-go/v2/a11y"
	"git.radon.win/radon/radui-go/v2/gfx"
	"git.radon.win/radon/radui-go/v2/text"
	"git.radon.win/radon/radui-go/v2/window"
)

func sampleDoc() []Block {
	return []Block{
		{Kind: BlockHeading, Level: 1, Spans: []Span{Plain("Shopping notes")}, Source: 0, SourceEnd: 17},
		{Kind: BlockParagraph, Spans: []Span{Plain("Mix "), B("bold"), Plain(", "), I("italic"), Plain(", "),
			Code("code"), Plain(" and a "), Link("link", "https://example.com"), Plain(".")}, Source: 18, SourceEnd: 60},
		{Kind: BlockHeading, Level: 2, Spans: []Span{Plain("Lists")}},
		{Kind: BlockList, Tight: true, Children: []Block{
			{Kind: BlockItem, Children: []Block{{Kind: BlockParagraph, Spans: []Span{Plain("Apples")}}}},
			{Kind: BlockItem, Children: []Block{
				{Kind: BlockParagraph, Spans: []Span{Plain("Pears, with a nested list")}},
				{Kind: BlockList, Tight: true, Children: []Block{
					{Kind: BlockItem, Children: []Block{{Kind: BlockParagraph, Spans: []Span{Plain("Conference")}}}},
				}},
			}},
		}},
		{Kind: BlockList, Ordered: true, Start: 9, Tight: true, Children: []Block{
			{Kind: BlockItem, Children: []Block{{Kind: BlockParagraph, Spans: []Span{Plain("Nine")}}}},
			{Kind: BlockItem, Children: []Block{{Kind: BlockParagraph, Spans: []Span{Plain("Ten")}}}},
		}},
		{Kind: BlockList, Tight: true, Children: []Block{
			{Kind: BlockItem, Task: true, Checked: true, Children: []Block{{Kind: BlockParagraph, Spans: []Span{Plain("Done task")}}}, Source: 200, SourceEnd: 215},
			{Kind: BlockItem, Task: true, Children: []Block{{Kind: BlockParagraph, Spans: []Span{Plain("Open task")}}}},
		}},
		{Kind: BlockQuote, Children: []Block{{Kind: BlockParagraph, Spans: []Span{Plain("A quoted remark that is long enough to wrap onto a second line in a narrow window.")}}}},
		{Kind: BlockCode, Lang: "go", Code: "func main() {\n\tfmt.Println(\"hi\")\n}\n"},
		{Kind: BlockTable, HeaderRows: 1, Align: []text.Align{text.AlignLeft, text.AlignRight},
			Rows: [][]Block{
				{{Spans: []Span{Plain("Item")}}, {Spans: []Span{Plain("Price")}}},
				{{Spans: []Span{Plain("Tea")}}, {Spans: []Span{Plain("3.50")}}},
				{{Spans: []Span{Plain("Cake")}}, {Spans: []Span{Plain("12.00")}}},
			}},
		{Kind: BlockRule},
		{Kind: BlockImage, Image: "pic.png", Spans: []Span{Plain("a picture")}},
		{Kind: BlockImage, Image: "missing.png", Spans: []Span{Plain("missing picture")}},
	}
}

func TestDocView(t *testing.T) {
	d := NewDocView()
	var links []any
	var tasks []bool
	d.OnLink = func(x any) { links = append(links, x) }
	d.OnTask = func(b *Block, v bool) { tasks = append(tasks, v) }
	d.LoadImage = func(src any) image.Image {
		if src != "pic.png" {
			return nil
		}
		m := image.NewRGBA(image.Rect(0, 0, 80, 40))
		for i := range m.Pix {
			m.Pix[i] = 200
		}
		m.Set(0, 0, color.RGBA{255, 0, 0, 255})
		return m
	}
	d.SetBlocks(sampleDoc())
	sv := NewScrollView(Padded(Pad(16), d))
	r, _ := newTestRoot(t, 420, 1100, sv)
	r.Layout()
	snapshot(t, r, "docview")

	tr := r.AccessTree("doc")
	if n := find(tr, a11y.RoleHeading, "Shopping notes"); n == nil || n.Level != 1 {
		t.Errorf("heading node:\n%s", dump(tr))
	}
	if find(tr, a11y.RoleImage, "a picture") == nil {
		t.Errorf("image node:\n%s", dump(tr))
	}
	// Ordered list numbers start at Start.
	found := false
	Walk(d, func(w Widget) bool {
		if l, ok := w.(*Label); ok && l.Text() == "10." {
			found = true
		}
		return true
	})
	if !found {
		t.Error("ordered list item 10. missing")
	}
	// Task checkbox toggles the block and reports it.
	var cb *Checkbox
	Walk(d, func(w Widget) bool {
		if c, ok := w.(*Checkbox); ok && cb == nil {
			cb = c
		}
		return true
	})
	if cb == nil || !cb.Checked() {
		t.Fatal("no ticked task checkbox")
	}
	cr := cb.WindowRect()
	click(r, cr.X+cr.W/2, cr.Y+cr.H/2)
	if len(tasks) != 1 || tasks[0] || d.Blocks()[5].Children[0].Checked {
		t.Errorf("task toggle: %v, block %v", tasks, d.Blocks()[5].Children[0].Checked)
	}
	// Source mapping both ways.
	rect, ok := d.SourceRect(20)
	if !ok || rect.Y <= 0 {
		t.Fatalf("SourceRect(20) = %v %v", rect, ok)
	}
	if off, ok := d.SourceAt(gfx.Point{X: rect.X + 2, Y: rect.Y + 2}); !ok || off != 18 {
		t.Errorf("SourceAt = %d %v", off, ok)
	}
	if _, ok := d.SourceRect(205); !ok {
		t.Errorf("SourceRect inside a task item failed")
	}
	if _, ok := d.SourceRect(5000); ok {
		t.Errorf("SourceRect past the end succeeded")
	}
	// Custom replaces one kind.
	d.Custom = func(b *Block) Widget {
		if b.Kind == BlockRule {
			return NewLabel("custom rule")
		}
		return nil
	}
	d.Rebuild()
	got := false
	Walk(d, func(w Widget) bool {
		if l, ok := w.(*Label); ok && l.Text() == "custom rule" {
			got = true
		}
		return true
	})
	if !got {
		t.Error("Custom widget not used")
	}
}

func TestDocViewSourceBlock(t *testing.T) {
	v := NewMarkdownView("# Head\n\nPara one.\n\n- item\n")
	newTestRoot(t, 400, 300, v)
	b, r, ok := v.SourceBlock(10)
	if !ok || b.Kind != BlockParagraph || r.H <= 0 {
		t.Fatalf("SourceBlock(10) = %v %v %v", b, r, ok)
	}
	b2, r2, ok := v.BlockAt(gfx.Point{X: r.X + 2, Y: r.Y + 2})
	if !ok || b2 != b || r2 != r {
		t.Errorf("BlockAt = %v %v %v", b2, r2, ok)
	}
	if _, _, ok := v.SourceBlock(7); ok {
		t.Error("a blank line between blocks belongs to a block")
	}
}

func testPicture() image.Image {
	m := image.NewRGBA(image.Rect(0, 0, 40, 20))
	for i := range m.Pix {
		m.Pix[i] = 200
	}
	return m
}

// docImages returns the Image widgets in d.
func docImages(d *DocView) []*Image {
	var ims []*Image
	Walk(d, func(w Widget) bool {
		if im, ok := w.(*Image); ok {
			ims = append(ims, im)
		}
		return true
	})
	return ims
}

func TestDocViewLoadImageAsync(t *testing.T) {
	d := NewDocView()
	dones := map[any]func(image.Image){}
	d.LoadImageAsync = func(_ context.Context, src any, done func(image.Image)) { dones[src] = done }
	d.SetBlocks([]Block{
		{Kind: BlockParagraph, Spans: []Span{Plain("before")}},
		{Kind: BlockImage, Image: "a.png", Spans: []Span{Plain("first picture")}},
		{Kind: BlockImage, Image: "b.png", Spans: []Span{Plain("second picture")}},
	})
	r, _ := newTestRoot(t, 300, 400, d)
	if len(dones) != 2 || len(docImages(d)) != 0 {
		t.Fatalf("loader calls %d, images %d", len(dones), len(docImages(d)))
	}
	para := d.Children()[0]

	ch := make(chan struct{})
	go func() { dones["a.png"](testPicture()); close(ch) }()
	<-ch
	if len(docImages(d)) != 0 {
		t.Fatal("picture shown before the frame")
	}
	r.Frame()
	ims := docImages(d)
	if len(ims) != 1 || ims[0].Label != "first picture" {
		t.Fatalf("after frame: %d images", len(ims))
	}
	if d.Children()[0] != para {
		t.Error("the paragraph was rebuilt")
	}
	if find(r.AccessTree("doc"), a11y.RoleImage, "first picture") == nil {
		t.Error("no image node")
	}
	// nil keeps the alternative text; later calls are ignored.
	dones["b.png"](nil)
	dones["b.png"](testPicture())
	dones["a.png"](nil)
	r.Frame()
	if n := len(docImages(d)); n != 1 {
		t.Errorf("after nil and repeated calls: %d images", n)
	}
}

func TestDocViewLoadImageAsyncBeforeAttach(t *testing.T) {
	d := NewDocView()
	d.LoadImageAsync = func(_ context.Context, src any, done func(image.Image)) { done(testPicture()) }
	d.SetBlocks([]Block{{Kind: BlockImage, Image: "a.png", Spans: []Span{Plain("pic")}}})
	r, _ := newTestRoot(t, 300, 400, d)
	r.Frame()
	if n := len(docImages(d)); n != 1 {
		t.Fatalf("%d images", n)
	}
}

func TestDocViewLoadImageAsyncReplaced(t *testing.T) {
	d := NewDocView()
	var done func(image.Image)
	d.LoadImageAsync = func(_ context.Context, src any, f func(image.Image)) { done = f }
	d.SetBlocks([]Block{{Kind: BlockImage, Image: "a.png", Spans: []Span{Plain("pic")}}})
	r, _ := newTestRoot(t, 300, 400, d)
	old, oldSlot := done, d.Children()[0].(*docImageSlot)
	d.SetBlocks([]Block{{Kind: BlockImage, Image: "b.png", Spans: []Span{Plain("other")}}})
	old(testPicture())
	r.Frame()
	if n := len(docImages(d)); n != 0 {
		t.Fatalf("stale picture shown: %d images", n)
	}
	// The detached slot itself must not take the picture either.
	for _, c := range oldSlot.Children() {
		if _, ok := c.(*Image); ok {
			t.Fatal("the replaced slot took the picture")
		}
	}
	// The sync loader still wins when it answers.
	d.LoadImage = func(src any) image.Image { return testPicture() }
	d.Rebuild()
	if n := len(docImages(d)); n != 1 {
		t.Fatalf("LoadImage: %d images", n)
	}
}

// TestDocViewLoadImageAsyncCancel: a load's context is cancelled when
// its block leaves the document (replaced or removed by SetBlocks, or
// rebuilt), and when done has been called; a block SetBlocks keeps
// keeps its load, and taking the view out of its window cancels
// nothing.
func TestDocViewLoadImageAsyncCancel(t *testing.T) {
	d := NewDocView()
	ctxs := map[any]context.Context{}
	dones := map[any]func(image.Image){}
	d.LoadImageAsync = func(ctx context.Context, src any, done func(image.Image)) {
		ctxs[src], dones[src] = ctx, done
	}
	pic := func(src string) Block {
		return Block{Kind: BlockImage, Image: src, Spans: []Span{Plain(src)}}
	}
	quoted := func(src string) Block { // an image nested in a quote
		return Block{Kind: BlockQuote, Children: []Block{pic(src)}}
	}
	live := func(src string) bool { return ctxs[src].Err() == nil }

	d.SetBlocks([]Block{pic("a"), quoted("b"), pic("c"), pic("d")})
	r, _ := newTestRoot(t, 300, 400, d)
	for _, s := range []string{"a", "b", "c", "d"} {
		if !live(s) {
			t.Fatalf("%s cancelled before anything changed", s)
		}
	}
	// "a" and "d" are kept, "b" (nested) is replaced, "c" is removed.
	d.SetBlocks([]Block{pic("a"), quoted("b2"), pic("d")})
	if !live("a") || !live("d") || !live("b2") {
		t.Errorf("kept loads cancelled: a %v d %v b2 %v", ctxs["a"].Err(), ctxs["d"].Err(), ctxs["b2"].Err())
	}
	if !errors.Is(ctxs["b"].Err(), context.Canceled) || !errors.Is(ctxs["c"].Err(), context.Canceled) {
		t.Errorf("dropped loads not cancelled: b %v c %v", ctxs["b"].Err(), ctxs["c"].Err())
	}
	// A dropped load's done is ignored.
	dones["b"](testPicture())
	r.Frame()
	if n := len(docImages(d)); n != 0 {
		t.Errorf("dropped load shown: %d images", n)
	}

	// done cancels its own context, and the picture is still shown.
	dones["a"](testPicture())
	if ctxs["a"].Err() == nil {
		t.Error("done did not release the context")
	}
	r.Frame()
	if n := len(docImages(d)); n != 1 {
		t.Errorf("after done: %d images", n)
	}

	// Out of the window: nothing is cancelled, and the picture comes
	// when the view is shown again.
	r.SetContent(NewLabel("elsewhere"))
	if !live("d") {
		t.Error("detaching the view cancelled a load")
	}
	dones["d"](testPicture())
	r.SetContent(d)
	r.Frame()
	if n := len(docImages(d)); n != 2 {
		t.Errorf("after coming back: %d images", n)
	}

	// Rebuild replaces every block; SetBlocks(nil) drops them all.
	old := ctxs["b2"]
	d.Rebuild()
	if !errors.Is(old.Err(), context.Canceled) {
		t.Error("Rebuild did not cancel the old load")
	}
	if !live("b2") { // Rebuild asked again for b2
		t.Error("Rebuild's new load cancelled")
	}
	d.SetBlocks(nil)
	if live("b2") {
		t.Error("SetBlocks(nil) did not cancel")
	}
}

func TestDocViewImageLink(t *testing.T) {
	d := NewDocView()
	d.LoadImage = func(src any) image.Image { return testPicture() }
	var links []any
	d.OnLink = func(x any) { links = append(links, x) }
	d.SetBlocks([]Block{
		{Kind: BlockImage, Image: "a.png", Link: "https://x.org/", Spans: []Span{Plain("linked")}},
		{Kind: BlockImage, Image: "b.png", Spans: []Span{Plain("plain")}},
	})
	r, _ := newTestRoot(t, 300, 300, d)
	tr := r.AccessTree("doc")
	if find(tr, a11y.RoleLink, "linked") == nil || find(tr, a11y.RoleImage, "plain") == nil {
		t.Fatalf("access tree:\n%s", dump(tr))
	}
	w := d.Children()[0].WidgetBase().WindowRect()
	click(r, w.X+w.W/2, w.Y+w.H/2)
	w = d.Children()[1].WidgetBase().WindowRect()
	click(r, w.X+w.W/2, w.Y+w.H/2)
	if len(links) != 1 || links[0] != "https://x.org/" {
		t.Errorf("links: %v", links)
	}
	// A changed Link is a different block: SetBlocks rebuilds it.
	old := d.Children()[0]
	bs := append([]Block(nil), d.Blocks()...)
	bs[0].Link = "https://y.org/"
	d.SetBlocks(bs)
	if d.Children()[0] == old {
		t.Error("block with a new Link kept its widget")
	}
}

// clickLinks clicks the middle of every link area of the RichTexts in d.
func clickLinks(r *Root, d *DocView) int {
	n := 0
	Walk(d, func(w Widget) bool {
		if rt, ok := w.(*RichText); ok {
			o := rt.WindowRect()
			for _, l := range rt.Links() {
				click(r, o.X+l.Rect.X+l.Rect.W/2, o.Y+l.Rect.Y+l.Rect.H/2)
				n++
			}
		}
		return true
	})
	return n
}

// TestDocViewImageLinkNoPicture: a linked image whose picture is not
// shown (no loader, or one still loading) keeps its link on the
// alternative text, or on a stand-in when there is none.
func TestDocViewImageLinkNoPicture(t *testing.T) {
	blocks := []Block{
		{Kind: BlockImage, Image: "a.png", Link: "https://x.org/", Spans: []Span{Plain("Read more")}},
		{Kind: BlockImage, Image: "b.png", Link: "https://z.org/"},
		{Kind: BlockImage, Image: "c.png", Link: 7},
		{Kind: BlockImage, Image: "d.png", Spans: []Span{Plain("plain")}},
	}
	for _, async := range []bool{false, true} {
		d := NewDocView()
		if async {
			d.LoadImageAsync = func(context.Context, any, func(image.Image)) {} // never answers
		}
		var links []any
		d.OnLink = func(x any) { links = append(links, x) }
		d.SetBlocks(blocks)
		r, _ := newTestRoot(t, 400, 400, d)
		tr := r.AccessTree("doc")
		for _, name := range []string{"Read more", "https://z.org/", "image"} {
			if find(tr, a11y.RoleLink, name) == nil {
				t.Errorf("async %v: no link node %q:\n%s", async, name, dump(tr))
			}
		}
		if n := clickLinks(r, d); n != 3 {
			t.Errorf("async %v: %d link areas", async, n)
		}
		if len(links) != 3 || links[0] != "https://x.org/" || links[1] != "https://z.org/" || links[2] != 7 {
			t.Errorf("async %v: links %v", async, links)
		}
	}
}

// TestHTMLBlocksLinkedImageNoLoader: <a><img></a> from HTMLBlocks stays
// followable in a DocView with no image loader.
func TestHTMLBlocksLinkedImageNoLoader(t *testing.T) {
	d := NewDocView(mustHTMLBlocks(t, html.ParseString(`<a href="https://x.org/"><img src="y.png" alt="z"></a>`), nil)...)
	var links []any
	d.OnLink = func(x any) { links = append(links, x) }
	r, _ := newTestRoot(t, 300, 300, d)
	if find(r.AccessTree("doc"), a11y.RoleLink, "z") == nil {
		t.Errorf("no link node:\n%s", dump(r.AccessTree("doc")))
	}
	clickLinks(r, d)
	if len(links) != 1 || links[0] != "https://x.org/" {
		t.Errorf("links: %v", links)
	}
}

// TestDocViewLoadImageAsyncOldSlice: the picture takes its alternative
// text and link from the blocks as they were when it was asked for,
// even when the caller reuses the slice it handed to SetBlocks before.
func TestDocViewLoadImageAsyncOldSlice(t *testing.T) {
	d := NewDocView()
	var done func(image.Image)
	d.LoadImageAsync = func(_ context.Context, src any, f func(image.Image)) { done = f }
	var links []any
	d.OnLink = func(x any) { links = append(links, x) }
	a := []Block{{Kind: BlockImage, Image: "a.png", Link: "https://x.org/", Spans: []Span{Plain("pic")}}}
	b := append([]Block(nil), a...)
	d.SetBlocks(a)
	r, _ := newTestRoot(t, 300, 300, d)
	d.SetBlocks(b) // the same blocks: the slot is kept
	// The caller reuses a for its next document.
	a[0].Spans = []Span{Plain("stale")}
	a[0].Link = "https://stale.org/"
	done(testPicture())
	r.Frame()
	tr := r.AccessTree("doc")
	if find(tr, a11y.RoleLink, "pic") == nil {
		t.Fatalf("access tree:\n%s", dump(tr))
	}
	var im *docLinkImage
	Walk(d, func(w Widget) bool {
		if x, ok := w.(*docLinkImage); ok {
			im = x
		}
		return true
	})
	w := im.WindowRect()
	click(r, w.X+w.W/2, w.Y+w.H/2)
	if len(links) != 1 || links[0] != "https://x.org/" {
		t.Errorf("links: %v", links)
	}
}

// TestDocViewImageLinkKeyboard: a linked picture takes the focus and
// follows its link on Enter, keypad Enter or Space; with no
// alternative text it is named by its address.
func TestDocViewImageLinkKeyboard(t *testing.T) {
	d := NewDocView()
	d.LoadImage = func(src any) image.Image { return testPicture() }
	var links []any
	d.OnLink = func(x any) { links = append(links, x) }
	d.SetBlocks([]Block{{Kind: BlockImage, Image: "a.png", Link: "https://x.org/"}})
	r, _ := newTestRoot(t, 300, 300, d)
	im, ok := d.Children()[0].(*docLinkImage)
	if !ok {
		t.Fatalf("child is %T", d.Children()[0])
	}
	if find(r.AccessTree("doc"), a11y.RoleLink, "https://x.org/") == nil {
		t.Errorf("unnamed link:\n%s", dump(r.AccessTree("doc")))
	}
	press(r, window.KeyTab, 0)
	if r.Focus() != Widget(im) {
		t.Fatalf("focus on %T", r.Focus())
	}
	for _, k := range []window.Key{window.KeyEnter, window.KeyKPEnter, window.KeySpace} {
		press(r, k, 0)
	}
	press(r, window.KeyA, 0)
	if len(links) != 3 {
		t.Errorf("links: %v", links)
	}
}
