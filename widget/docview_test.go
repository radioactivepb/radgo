package widget

import (
	"image"
	"image/color"
	"testing"

	"git.radon.win/radon/radui-go/a11y"
	"git.radon.win/radon/radui-go/gfx"
	"git.radon.win/radon/radui-go/text"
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
	d.LoadImageAsync = func(src any, done func(image.Image)) { dones[src] = done }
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
	d.LoadImageAsync = func(src any, done func(image.Image)) { done(testPicture()) }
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
	d.LoadImageAsync = func(src any, f func(image.Image)) { done = f }
	d.SetBlocks([]Block{{Kind: BlockImage, Image: "a.png", Spans: []Span{Plain("pic")}}})
	r, _ := newTestRoot(t, 300, 400, d)
	old := done
	d.SetBlocks([]Block{{Kind: BlockImage, Image: "b.png", Spans: []Span{Plain("other")}}})
	old(testPicture())
	r.Frame()
	if n := len(docImages(d)); n != 0 {
		t.Fatalf("stale picture shown: %d images", n)
	}
	// The sync loader still wins when it answers.
	d.LoadImage = func(src any) image.Image { return testPicture() }
	d.Rebuild()
	if n := len(docImages(d)); n != 1 {
		t.Fatalf("LoadImage: %d images", n)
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
