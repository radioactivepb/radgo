package widget

import (
	"context"
	"image"
	"math"
	"reflect"
	"slices"
	"strconv"
	"strings"
	"sync"
	"unicode/utf8"

	"git.radon.win/radon/radgo/radui/a11y"
	"git.radon.win/radon/radgo/radui/gfx"
	"git.radon.win/radon/radgo/radui/text"
	"git.radon.win/radon/radgo/radui/window"
)

// BlockKind is the kind of a Block.
type BlockKind uint8

const (
	BlockParagraph BlockKind = iota // Spans as a wrapped paragraph
	BlockHeading                    // Spans at heading Level 1 to 6
	BlockQuote                      // Children, indented behind a bar
	BlockList                       // Children are BlockItems
	BlockItem                       // a list item holding Children
	BlockCode                       // Code in monospace, Lang naming its language
	BlockRule                       // a horizontal line
	BlockTable                      // Rows of cells, each a paragraph Block
	BlockImage                      // Image, with Spans as its text alternative
)

// Block is one block of a document shown by DocView: a paragraph, a
// heading, a list, a code block and so on, with inline content as
// Spans. It is the shape Markdown, HTML or any other markup converts
// into; fields that do not apply to a Kind are ignored.
type Block struct {
	// Kind says what the block is and so which fields apply.
	Kind BlockKind
	// Spans is the inline content of paragraphs, headings and table
	// cells, and the alternative text of images.
	Spans []Span
	// Level is a heading's level, 1 (largest) to 6.
	Level int
	// Children are the blocks inside a quote or list item, or the items
	// of a list.
	Children []Block
	// Ordered lists number their items from Start; Tight lists put less
	// space between items.
	Ordered bool
	Start   int
	Tight   bool
	// Task items show a checkbox, ticked when Checked; DocView.OnTask
	// hears when the user toggles it.
	Task, Checked bool
	// Code is a code block's text and Lang its language, for
	// DocView.Highlight.
	Code, Lang string
	// Rows are a table's rows of cells; the first HeaderRows rows are
	// headings. Align gives each column's alignment.
	Rows       [][]Block
	HeaderRows int
	Align      []text.Align
	// Image is an image block's source, passed to DocView.LoadImage.
	Image any
	// Link, if not nil, makes an image block a link: clicking the
	// picture, or pressing Enter or Space on it, passes Link to
	// DocView.OnLink, as a link span does. While the picture is not
	// shown (no loader, a loader that answered nil, or one still
	// loading), the alternative text is the link; with no alternative
	// text, the link address (when Link is a string) or "image" stands
	// in for it. Other kinds ignore it.
	Link any
	// Source and SourceEnd are the block's byte range in the text it
	// came from, for keeping an editor and its preview in step
	// (DocView.SourceRect, SourceAt). They may be left zero.
	Source, SourceEnd int
	// Data is for the application.
	Data any
}

// DocView shows a document of Blocks, styled from the theme: headings,
// paragraphs with rich text and links, quotes, bulleted, numbered and
// task lists, code blocks, tables, rules and images. It is the
// rendering half of a Markdown preview, and fits any markup that
// converts to Blocks. Put it in a ScrollView for long documents.
//
// Screen readers know a task's checkbox by the task: its name is the
// text of the item's first paragraph, or Strings.Done for a task with no
// text.
//
// Set the hooks before SetBlocks (or call Rebuild after changing
// LoadImage, Highlight or Custom); OnLink and OnTask may change at any
// time.
//
// Screen readers get a list as a list of items. An item and its first
// paragraph are one node, read with the marker ("bullet, first item") and
// saying its place in the list; links, a nested list and further blocks
// are under it, and a task's checkbox keeps a node of its own.
//
// Make one with NewDocView; the zero DocView is not usable.
type DocView struct {
	Flex
	// Zoomable lets the user make the text larger or smaller with a
	// pinch (two fingers on a touchscreen or a touchpad); see SetZoom.
	// In a ScrollView the point under the pinch stays where it is.
	//
	// Experimental: may change.
	Zoomable bool
	// OnLink is called with a link span's target when it is clicked. When
	// the document comes from elsewhere, treat the target as untrusted:
	// check its scheme (http, https, mailto) before opening it.
	OnLink func(target any)
	// OnTask is called when the user ticks or unticks a task item's box.
	OnTask func(item *Block, checked bool)
	// LoadImage returns the picture for an image block's source, or for
	// the Src of an inline image (Span.Image) that has no picture yet;
	// nil, or a nil result, shows the alternative text instead. An
	// inline image's alternative text links to its Src when the span
	// has no Link of its own, so the picture can still be opened.
	// Each paragraph keeps its own full-size copy of an inline picture,
	// so return pictures near the size they are shown at.
	LoadImage func(src any) image.Image
	// LoadImageAsync, if set, loads pictures in the background. For an
	// image block or inline image that LoadImage does not answer
	// (LoadImage is nil or returns nil), the view shows the alternative
	// text and calls LoadImageAsync on the UI goroutine with a context,
	// the source and a done function. The loader must not block: it
	// starts the work (in a goroutine, say) and calls done once with
	// the picture, or with nil to keep the alternative text. done may be
	// called from any goroutine, also before LoadImageAsync returns;
	// calls after the first are ignored. The picture replaces the
	// alternative text at the root's next frame, through Root.Post,
	// without rebuilding any other block, so selections and layout
	// elsewhere are kept (an inline picture lays out its own paragraph
	// again and clears that paragraph's selection). A picture that
	// arrives before the view is in a window is shown once it is.
	// Rebuild calls the loader again for every image, so a loader
	// should cache what it fetched.
	//
	// ctx is cancelled when the image block's widget, or the paragraph
	// holding the inline image, leaves the document: when SetBlocks or
	// Rebuild replaces or removes the block (SetBlocks keeps the widget,
	// and the load, of a block equal to the one shown before). A loader
	// should then stop fetching; done may still be called and is
	// ignored. Taking the view out of its window does not cancel, as
	// the view may be shown again and the picture is shown when it is:
	// to stop every load of a view that is thrown away, call
	// SetBlocks(nil). ctx is also cancelled once done has been called,
	// to release it.
	LoadImageAsync func(ctx context.Context, src any, done func(image.Image))
	// Highlight, if set, colours a code block: it returns the code as
	// spans (Mono style is applied to spans without a style).
	Highlight func(code, lang string) []Span
	// Custom, if set, may return the widget for a block, replacing the
	// built-in one; returning nil keeps the default. Use it for diagrams,
	// embedded widgets or a different look for one kind.
	Custom func(b *Block) Widget

	// taskEdit runs before OnTask; MarkdownView edits its source here,
	// so an application's OnTask does not replace that.
	taskEdit func(item *Block, checked bool)
	// findHook, if set, is told when the blocks change (a FindBar).
	findHook func()

	listLevel int            // lists being built around the current one, for bullets
	block     a11y.TextBlock // the quote being built, for its paragraphs

	pinchZoom float64 // the zoom a pinch began at, 0 outside one

	blocks []Block
	top    []docTop    // one per top-level block
	heads  TypeScale   // the type scale headings were built with
	built  []*docBuilt // every block with a widget, outermost first
	kinds  []BlockKind // the kinds of the children, for spacing
	cur    []*docBuilt // collects d.built while building one block
	slots  []*docLoad  // collects docTop.slots while building one block
}

// docBuilt ties a block to its widget. Widgets that act on their block
// (task boxes) read it through here, so reusing a widget for an equal
// block in a new document only needs b repointed.
type docBuilt struct {
	b *Block
	w Widget
}

// docTop is the widget of one top-level block and the docBuilt entries
// made while building it.
type docTop struct {
	b     *Block
	w     Widget
	built []*docBuilt
	slots []*docLoad // the async images in w, cancelled when w is dropped
}

// The limits of DocView.SetZoom.
const (
	minDocZoom = 0.5
	maxDocZoom = 4
)

// Zoom returns how many times as large the view's text is as the
// theme's: 1 unless SetZoom or a pinch changed it.
//
// Experimental: may change.
func (d *DocView) Zoom() float64 {
	if d.textZoom == 0 {
		return 1
	}
	return d.textZoom
}

// SetZoom makes the text z times as large as the theme's, from 0.5 to 4,
// and lays the document out again at that size, with the spacing that
// follows the text. Pictures, and spans with a Size of their own, keep
// theirs. In a ScrollView the reader keeps their place.
//
// Experimental: may change.
func (d *DocView) SetZoom(z float64) { d.zoomTo(z, 0) }

// zoomTo is SetZoom keeping the point of the view that is at below the
// top of the ScrollView around it, if one is (0: the top of the view).
func (d *DocView) zoomTo(z, at float64) {
	if math.IsNaN(z) {
		z = 1
	}
	z = max(minDocZoom, min(maxDocZoom, z))
	if z == d.Zoom() {
		return
	}
	if sv := d.scroller(); sv != nil {
		sv.holdPlaceAt(at)
	}
	if z == 1 {
		z = 0
	}
	d.textZoom = z
	d.retheme()
}

// scroller is the nearest ScrollView around the view, or nil.
func (d *DocView) scroller() *ScrollView {
	for p := d.parent; p != nil; p = p.WidgetBase().parent {
		if sv, ok := p.(*ScrollView); ok {
			return sv
		}
	}
	return nil
}

// Event zooms a Zoomable view with a pinch (Widget).
func (d *DocView) Event(e Event) bool {
	g, ok := e.(*GestureEvent)
	if !ok || !d.Zoomable {
		return false
	}
	switch g.Kind {
	case window.GesturePinchBegin:
		d.pinchZoom = d.Zoom()
	case window.GesturePinchUpdate:
		if d.pinchZoom == 0 {
			return false
		}
		if !(g.Scale > 0) || math.IsInf(g.Scale, 0) {
			return true
		}
		// Steps of a twentieth: a pinch reports many sizes, and each
		// one is a new layout of the text.
		at := 0.0
		if sv := d.scroller(); sv != nil {
			at = d.WindowRect().Y + g.Pos.Y - sv.WindowRect().Y
		}
		d.zoomTo(math.Round(d.pinchZoom*g.Scale*20)/20, at)
	case window.GesturePinchEnd:
		d.pinchZoom = 0
	default:
		return false
	}
	return true
}

// NewDocView returns a view of blocks.
func NewDocView(blocks ...Block) *DocView {
	d := &DocView{}
	d.Axis = Vertical
	d.SetBlocks(blocks)
	return d
}

// Blocks returns the document.
func (d *DocView) Blocks() []Block { return d.blocks }

// SetBlocks replaces the document. Top-level blocks equal to ones
// shown before, apart from their Source range and Data, keep their
// widgets, so a
// live preview that is fed the whole document after every keystroke
// only lays out what changed (and keeps text selections and scroll
// position in unchanged parts). Blocks are compared at the start and
// end of the document; everything between the first and last change is
// built anew. Because of this reuse, a Custom hook must not keep the
// *Block it is given: read it while building, or look blocks up again
// from Blocks. Passing the slice Blocks returned, changed in place,
// rebuilds everything.
func (d *DocView) SetBlocks(blocks []Block) {
	if len(d.blocks) > 0 && len(blocks) > 0 && &d.blocks[0] == &blocks[0] {
		d.blocks = blocks
		d.Rebuild()
		return
	}
	old := d.top
	d.blocks = blocks
	pre := 0
	for pre < len(old) && pre < len(blocks) && blockSame(old[pre].b, &blocks[pre]) {
		pre++
	}
	suf := 0
	for suf < len(old)-pre && suf < len(blocks)-pre && blockSame(old[len(old)-1-suf].b, &blocks[len(blocks)-1-suf]) {
		suf++
	}
	top := make([]docTop, len(blocks))
	keep := func(i int, o docTop) {
		m := map[*Block]*Block{}
		pairBlocks(o.b, &blocks[i], m)
		for _, e := range o.built {
			if nb, ok := m[e.b]; ok {
				e.b = nb
			}
		}
		o.b = &blocks[i]
		top[i] = o
	}
	for i := 0; i < pre; i++ {
		keep(i, old[i])
	}
	for i := pre; i < len(blocks)-suf; i++ {
		top[i] = d.buildTop(&blocks[i])
	}
	for j := 0; j < suf; j++ {
		keep(len(blocks)-1-j, old[len(old)-1-j])
	}
	d.finish(top)
}

// Rebuild recreates the widgets from the blocks, after a hook changed.
func (d *DocView) Rebuild() {
	top := make([]docTop, len(d.blocks))
	for i := range d.blocks {
		top[i] = d.buildTop(&d.blocks[i])
	}
	d.finish(top)
}

func (d *DocView) buildTop(b *Block) docTop {
	d.cur, d.slots = nil, nil
	w := d.build(b)
	t := docTop{b: b, w: w, built: d.cur, slots: d.slots}
	d.cur, d.slots = nil, nil
	return t
}

// finish shows the top-level widgets of top, cancelling the image
// loads of old widgets that top does not keep.
func (d *DocView) finish(top []docTop) {
	var keep map[*docLoad]bool
	for _, t := range d.top {
		for _, s := range t.slots {
			if keep == nil {
				keep = map[*docLoad]bool{}
				for _, nt := range top {
					for _, ns := range nt.slots {
						keep[ns] = true
					}
				}
			}
			if !keep[s] {
				s.drop()
			}
		}
	}
	d.top = top
	d.built = d.built[:0]
	kids := make([]Widget, 0, len(top))
	kinds := make([]BlockKind, 0, len(top))
	for _, t := range top {
		d.built = append(d.built, t.built...)
		if t.w != nil {
			kids = append(kids, t.w)
			kinds = append(kinds, t.b.Kind)
		}
	}
	d.SetChildren(kids...)
	d.kinds = kinds
	d.applySpacing()
	if d.findHook != nil {
		d.findHook()
	}
}

func (d *DocView) buildAll(bs []Block) ([]Widget, []BlockKind) {
	ws := make([]Widget, 0, len(bs))
	kinds := make([]BlockKind, 0, len(bs))
	for i := range bs {
		if w := d.build(&bs[i]); w != nil {
			ws = append(ws, w)
			kinds = append(kinds, bs[i].Kind)
		}
	}
	return ws, kinds
}

func (d *DocView) build(b *Block) Widget {
	var w Widget
	if d.Custom != nil {
		w = d.Custom(b)
	}
	if w == nil {
		w = d.buildDefault(b)
	}
	if w != nil {
		d.addBuilt(&docBuilt{b, w})
	}
	return w
}

func (d *DocView) addBuilt(e *docBuilt) {
	d.cur = append(d.cur, e)
}

// blockSame reports whether a and b show the same thing: equal in
// every field but Source, SourceEnd and Data, which are not shown.
func blockSame(a, b *Block) bool {
	if a.Kind != b.Kind || a.Level != b.Level || a.Ordered != b.Ordered || a.Start != b.Start ||
		a.Tight != b.Tight || a.Task != b.Task || a.Checked != b.Checked || a.Code != b.Code ||
		a.Lang != b.Lang || a.HeaderRows != b.HeaderRows || len(a.Spans) != len(b.Spans) ||
		len(a.Children) != len(b.Children) || len(a.Rows) != len(b.Rows) || len(a.Align) != len(b.Align) {
		return false
	}
	for i := range a.Spans {
		x, y := &a.Spans[i], &b.Spans[i]
		if x.Text != y.Text || x.Style != y.Style || x.Size != y.Size || x.Scale != y.Scale ||
			x.Color != y.Color || x.Muted != y.Muted || x.Background != y.Background ||
			x.Underline != y.Underline || x.Strikethrough != y.Strikethrough || x.Position != y.Position ||
			!anySame(x.Link, y.Link) || !inlineSame(x.Image, y.Image) {
			return false
		}
	}
	for i := range a.Align {
		if a.Align[i] != b.Align[i] {
			return false
		}
	}
	for i := range a.Children {
		if !blockSame(&a.Children[i], &b.Children[i]) {
			return false
		}
	}
	for i := range a.Rows {
		if len(a.Rows[i]) != len(b.Rows[i]) {
			return false
		}
		for j := range a.Rows[i] {
			if !blockSame(&a.Rows[i][j], &b.Rows[i][j]) {
				return false
			}
		}
	}
	return anySame(a.Image, b.Image) && anySame(a.Link, b.Link)
}

// inlineSame reports whether two inline images show the same thing.
func inlineSame(a, b *InlineImage) bool {
	if a == nil || b == nil {
		return a == b
	}
	return a.Width == b.Width && a.Height == b.Height && a.Descent == b.Descent &&
		anySame(a.Src, b.Src) && anySame(a.Image, b.Image)
}

func anySame(a, b any) bool {
	if a == nil || b == nil {
		return a == nil && b == nil
	}
	return reflect.DeepEqual(a, b)
}

// pairBlocks maps each block in a's tree to its twin in b's, which
// blockSame found to have the same shape.
func pairBlocks(a, b *Block, m map[*Block]*Block) {
	m[a] = b
	for i := range a.Children {
		pairBlocks(&a.Children[i], &b.Children[i], m)
	}
	for i := range a.Rows {
		for j := range a.Rows[i] {
			pairBlocks(&a.Rows[i][j], &b.Rows[i][j], m)
		}
	}
}

func (d *DocView) rich(spans []Span) *RichText {
	t := NewRichText(spans...)
	d.setupRich(t)
	return t
}

func (d *DocView) setupRich(t *RichText) {
	t.Selectable = true
	t.block = d.block
	t.OnLink = func(target any) {
		if d.OnLink != nil {
			d.OnLink(target)
		}
	}
}

// para returns a paragraph of spans whose inline images are loaded
// through LoadImage and LoadImageAsync.
func (d *DocView) para(spans []Span) *RichText {
	spans, waiting := d.inlineImages(spans)
	t := d.rich(spans)
	var loads []*docLoad
	for _, i := range waiting {
		orig := spans[i]
		spans[i].Link = waitingLink(orig.Link, orig.Image.Src) // the alternative text until the picture comes
		loads = append(loads, d.startLoad(orig.Image.Src, func() bool { return t.Root() != nil }, func(img image.Image) {
			im := *orig.Image
			im.Image = img
			sp := orig
			sp.Image = &im
			t.spans[i] = sp
			t.SetSpans(t.spans...) // the text changed: the selection goes
		}))
	}
	// The paragraph stays a plain *RichText in the tree, so exporters
	// and apps that look for one (pdfexport's links and page breaks)
	// find it; the hook posts pictures that came before it was in a
	// window.
	t.onAttach = func() {
		for _, l := range loads {
			l.attached(t.Root())
		}
	}
	return t
}

// waitingLink is the link of an inline image's alternative text while
// its picture is not shown: the span's own link, or else the picture's
// address, so the picture can still be opened.
func waitingLink(link, src any) any {
	if link == nil {
		return src
	}
	return link
}

// inlineImages resolves the inline images of spans through LoadImage.
// It returns spans itself when there are none to resolve, otherwise a
// copy, and the indexes of the images still waiting for a picture that
// LoadImageAsync should load. An image with no picture shows its
// alternative text, linked to its address when it has no link of its
// own.
func (d *DocView) inlineImages(spans []Span) ([]Span, []int) {
	var out []Span
	var waiting []int
	for i := range spans {
		s := &spans[i]
		if s.Image == nil || s.Image.Image != nil || s.Image.Src == nil {
			continue
		}
		if out == nil {
			out = append([]Span(nil), spans...)
		}
		if d.LoadImage != nil {
			if img := d.LoadImage(s.Image.Src); img != nil {
				im := *s.Image
				im.Image = img
				out[i].Image = &im
				continue
			}
		}
		if d.LoadImageAsync != nil {
			waiting = append(waiting, i)
		} else {
			out[i].Link = waitingLink(s.Link, s.Image.Src)
		}
	}
	if out == nil {
		return spans, nil
	}
	return out, waiting
}

// typeScale returns the theme's type scale, or the default before the
// view is in a tree.
func (d *DocView) typeScale() TypeScale {
	if t := d.Theme(); t != nil {
		return t.Type
	}
	return defaultTypeScale
}

func (d *DocView) buildDefault(b *Block) Widget {
	switch b.Kind {
	case BlockParagraph:
		return d.para(b.Spans)
	case BlockHeading:
		lv := min(max(b.Level, 1), 6)
		d.heads = d.typeScale()
		spec := d.heads[TypeH1+TypeRole(lv-1)]
		spans := make([]Span, len(b.Spans))
		for i, s := range b.Spans {
			if s.Scale == 0 && s.Size == 0 {
				s.Scale = spec.Scale
			}
			if spec.Style == Bold || spec.Style == BoldItalic {
				switch s.Style {
				case Regular:
					s.Style = Bold
				case Italic:
					s.Style = BoldItalic
				}
			}
			if lv == 6 && s.Color.A == 0 {
				s.Muted = true
			}
			spans[i] = s
		}
		t := d.para(spans)
		t.HeadingLevel = lv
		if lv <= 2 {
			return newDocBox(docUnderline, t)
		}
		return t
	case BlockQuote:
		outer := d.block
		d.block = a11y.TextBlockQuote
		box := d.column(b.Children, 0.8)
		d.block = outer
		q := newDocBox(docQuote, box)
		q.SetThemeFunc(func(t *Theme) *Theme {
			n := *t
			n.Text = t.TextMuted
			return &n
		})
		return q
	case BlockList:
		return d.list(b)
	case BlockItem:
		return d.column(b.Children, 0.8)
	case BlockCode:
		var spans []Span
		if d.Highlight != nil {
			spans = d.Highlight(b.Code, b.Lang)
		}
		if spans == nil {
			spans = []Span{{Text: b.Code}}
		}
		col := 0
		for i := range spans {
			if spans[i].Style == Regular {
				spans[i].Style = Mono
			}
			spans[i].Text, col = expandTabs(spans[i].Text, col)
		}
		// Drop the final newline: it would add an empty line.
		if n := len(spans); n > 0 {
			if t := spans[n-1].Text; len(t) > 0 && t[len(t)-1] == '\n' {
				spans[n-1].Text = t[:len(t)-1]
			}
		}
		t := d.rich(spans)
		t.block = a11y.TextBlockCode
		return newDocBox(docCode, t)
	case BlockRule:
		s := NewSeparator()
		return s
	case BlockTable:
		return d.table(b)
	case BlockImage:
		alt := joinSpans(b.Spans)
		if d.LoadImage != nil {
			if img := d.LoadImage(b.Image); img != nil {
				return d.imageWidget(alt, b.Link, img)
			}
		}
		w := d.rich(altSpans(b.Spans, b.Link))
		if d.LoadImageAsync == nil {
			return w
		}
		return d.asyncImage(b.Image, alt, b.Link, w)
	}
	return nil
}

// joinSpans joins the text of spans.
func joinSpans(spans []Span) string {
	var b strings.Builder
	for _, s := range spans {
		b.WriteString(s.Text)
	}
	return b.String()
}

// altSpans returns the alternative text of an image block, shown while
// its picture is not: muted italics, each span a link to link when it
// has none of its own. A linked image with no alternative text gets one
// span (the address, or "image") so the link can still be followed.
func altSpans(spans []Span, link any) []Span {
	out := make([]Span, len(spans), max(len(spans), 1))
	for i, s := range spans {
		s.Muted = true
		if s.Style == Regular {
			s.Style = Italic
		}
		if s.Link == nil {
			s.Link = link
		}
		out[i] = s
	}
	if link != nil && strings.TrimSpace(joinSpans(spans)) == "" {
		out = append(out[:0], Span{Text: linkName(link), Style: Italic, Muted: true, Link: link})
	}
	return out
}

// linkName names a link that has no text: its address when it is a
// string, otherwise "image".
func linkName(link any) string {
	if s, ok := link.(string); ok && strings.TrimSpace(s) != "" {
		return s
	}
	return "image"
}

// imageWidget shows img, labelled with its alternative text alt, as a
// link to link when that is not nil.
func (d *DocView) imageWidget(alt string, link any, img image.Image) Widget {
	if link != nil {
		im := &docLinkImage{d: d, link: link}
		im.SetImage(img)
		im.AlignSelf = AlignStart
		if strings.TrimSpace(alt) == "" {
			alt = linkName(link)
		}
		im.Label = alt
		return im
	}
	im := NewImage(img)
	im.AlignSelf = AlignStart
	im.Label = alt
	return im
}

// docLinkImage is the picture of an image block with a Link: a click
// on it, or the accessible click action, goes to DocView.OnLink.
type docLinkImage struct {
	Image
	d       *DocView
	link    any
	press   bool
	keyDown bool // Enter or Space went down on the picture
}

// Cursor is the hand, as over a link span.
func (im *docLinkImage) Cursor() window.Cursor { return window.CursorPointer }

// Attached makes the picture focusable, so the link can be followed
// from the keyboard.
func (im *docLinkImage) Attached() { im.SetFocusable(true) }

// Overflows reports true: the focus ring is drawn past the bounds.
func (im *docLinkImage) Overflows() bool { return true }

// Paint draws the picture and, when focused, the focus ring.
func (im *docLinkImage) Paint(p *Painter) {
	im.Image.Paint(p)
	if im.Focused() && im.Root().WindowFocused() {
		p.FocusRing(im.Bounds(), p.Theme.Radius)
	}
}

// Event follows the link on a left click released over the picture,
// or on Enter or Space released after being pressed on it.
func (im *docLinkImage) Event(e Event) bool {
	switch e := e.(type) {
	case *PointerEvent:
		if e.Button != window.ButtonLeft {
			return false
		}
		switch e.Kind {
		case PointerDown:
			im.press = true
			return true
		case PointerUp:
			if im.press && contains(im.Bounds(), e.Pos) {
				im.follow()
			}
			im.press = false
			return true
		}
	case *KeyEvent:
		if e.Key != window.KeySpace && e.Key != window.KeyEnter && e.Key != window.KeyKPEnter {
			return false
		}
		if e.Pressed && !e.Repeat {
			im.keyDown = true
		} else if !e.Pressed && im.keyDown {
			im.keyDown = false
			if !im.keyLost() {
				im.follow()
			}
		}
		return true
	case *FocusEvent:
		if !e.Focused {
			im.keyDown = false
		}
	}
	return false
}

func (im *docLinkImage) follow() {
	if im.d.OnLink != nil {
		im.d.OnLink(im.link)
	}
}

// Access describes the picture as a link, named by its alternative text
// or, with none, by its address.
func (im *docLinkImage) Access(c *AccessContext) {
	c.Node.Role = a11y.RoleLink
	c.Node.Actions = []a11y.Action{a11y.Click}
}

// AccessRequest follows the link for the click action.
func (im *docLinkImage) AccessRequest(key int, r a11y.Request) bool {
	if key != -1 || r.Kind != a11y.DoAction || r.Action != a11y.Click {
		return false
	}
	im.follow()
	return true
}

// asyncImage returns a slot showing w (the alternative text) and asks
// LoadImageAsync for the picture of src, which replaces w in the slot
// when it comes. alt and link are kept for the picture; the slot keeps
// no *Block, as SetBlocks may hand out a new slice.
func (d *DocView) asyncImage(src any, alt string, link any, w Widget) Widget {
	s := &docImageSlot{d: d, alt: alt, link: link}
	s.Axis = Vertical
	s.SetChildren(w)
	s.load = d.startLoad(src, func() bool { return s.Root() != nil }, func(img image.Image) {
		s.SetChildren(s.d.imageWidget(s.alt, s.link, img))
	})
	return s
}

// startLoad asks LoadImageAsync for the picture of src and returns the
// load, which the block being built owns: it is cancelled when that
// block's widget leaves the document. inWindow and show run on the UI
// goroutine: show puts the picture in place once inWindow reports the
// widget is in a window.
func (d *DocView) startLoad(src any, inWindow func() bool, show func(image.Image)) *docLoad {
	ctx, cancel := context.WithCancel(context.Background())
	l := &docLoad{cancel: cancel, inWindow: inWindow, show: show}
	d.slots = append(d.slots, l)
	d.LoadImageAsync(ctx, src, l.done)
	return l
}

// docImageSlot holds an image block loaded by LoadImageAsync: the
// alternative text until the picture comes, then the picture.
type docImageSlot struct {
	Flex
	d    *DocView
	alt  string // the picture's accessible name; read on the UI goroutine only
	link any    // the block's Link; read on the UI goroutine only
	load *docLoad
}

// Attached posts a picture that came before the slot was in a window.
func (s *docImageSlot) Attached() { s.load.attached(s.Root()) }

// docLoad is one picture being loaded by LoadImageAsync, for an image
// block or an inline image.
type docLoad struct {
	cancel   context.CancelFunc // cancels the loader's context; safe from any goroutine
	inWindow func() bool        // UI goroutine: the widget showing the picture is in a window
	show     func(image.Image)  // UI goroutine: puts the picture in place

	mu      sync.Mutex
	root    *Root // where to post the picture; set on the UI goroutine
	called  bool  // done was called
	img     image.Image
	applied bool // the picture was shown, or there was none
	dropped bool // the widget left the document; done is ignored
}

// drop cancels the load when its widget leaves the document; a later
// done is ignored.
func (l *docLoad) drop() {
	l.mu.Lock()
	l.dropped = true
	l.mu.Unlock()
	l.cancel()
}

// done takes the loader's answer, from any goroutine, and posts it to
// the UI goroutine if the widget is in a window; otherwise attached
// posts it.
func (l *docLoad) done(img image.Image) {
	l.mu.Lock()
	if l.called || l.dropped {
		l.mu.Unlock()
		return
	}
	l.called, l.img = true, img
	r := l.root
	l.mu.Unlock()
	l.cancel()
	if r != nil && img != nil {
		r.Post(l.apply)
	}
}

// attached records the root to post to and posts an answer that came
// before the widget was in a window. It runs on the UI goroutine.
func (l *docLoad) attached(r *Root) {
	l.mu.Lock()
	l.root = r
	pending := l.called && l.img != nil && !l.applied
	l.mu.Unlock()
	if pending && r != nil {
		r.Post(l.apply)
	}
}

// apply shows the picture; it runs on the UI goroutine.
func (l *docLoad) apply() {
	if !l.inWindow() {
		return // replaced or removed since; attached posts again if it comes back
	}
	l.mu.Lock()
	img, applied := l.img, l.applied
	l.applied = true
	l.mu.Unlock()
	if applied || img == nil {
		return
	}
	l.show(img)
}

// expandTabs replaces tabs with spaces to the next multiple of four
// columns; col is the column s starts at, and the column it ends at is
// returned.
func expandTabs(s string, col int) (string, int) {
	if !strings.Contains(s, "\t") {
		if i := strings.LastIndexByte(s, '\n'); i >= 0 {
			return s, utf8.RuneCountInString(s[i+1:])
		}
		return s, col + utf8.RuneCountInString(s)
	}
	var b strings.Builder
	for _, r := range s {
		switch r {
		case '\t':
			n := 4 - col%4
			b.WriteString("    "[:n])
			col += n
		case '\n':
			b.WriteRune(r)
			col = 0
		default:
			b.WriteRune(r)
			col++
		}
	}
	return b.String(), col
}

// column builds blocks into a vertical box with gapEm ems between them.
func (d *DocView) column(bs []Block, gapEm float64) *docColumn {
	kids, kinds := d.buildAll(bs)
	c := &docColumn{gapEm: gapEm, kinds: kinds}
	c.Axis = Vertical
	c.SetChildren(kids...)
	return c
}

func (d *DocView) list(b *Block) Widget {
	gap := 0.8
	if b.Tight {
		gap = 0.3
	}
	items := &docColumn{gapEm: gap, list: true}
	items.Axis = Vertical
	digits := len(strconv.Itoa(max(b.Start, 0) + len(b.Children)))
	depth := d.listLevel
	d.listLevel++
	defer func() { d.listLevel-- }()
	var rows []Widget
	for i := range b.Children {
		it := &b.Children[i]
		e := &docBuilt{b: it}
		var marker Widget
		switch {
		case it.Task:
			cb := NewCheckbox("", nil)
			cb.SetChecked(it.Checked)
			cb.OnChange = func(v bool) {
				it := e.b // the widget may now show a later, equal block
				it.Checked = v
				if d.taskEdit != nil {
					d.taskEdit(it, v)
				}
				if d.OnTask != nil {
					d.OnTask(it, v)
				}
			}
			marker = cb
		case b.Ordered:
			l := NewLabel(strconv.Itoa(b.Start+i) + ".")
			l.Align = text.AlignRight
			marker = l
		default:
			l := NewLabel([]string{"•", "◦", "▪"}[depth%3])
			l.Align = text.AlignRight
			marker = l
		}
		var body Widget
		if d.Custom != nil {
			body = d.Custom(it)
		}
		if body == nil {
			body = d.column(it.Children, gap) // tight lists keep items' blocks close too
		}
		e.w = body
		d.addBuilt(e)
		row := &docItem{marker: marker, body: body, digits: digits, ordered: b.Ordered, task: it.Task,
			pos: i + 1, count: len(b.Children)}
		if it.Task && len(it.Children) > 0 {
			row.text = joinSpans(it.Children[0].Spans)
		}
		row.SetChildren(marker, body)
		marker.WidgetBase().accItem = row
		if col, ok := body.(*docColumn); ok && len(col.children) > 0 {
			col.children[0].WidgetBase().accItem = row
		}
		row.nameTask()
		rows = append(rows, row)
	}
	items.SetChildren(rows...)
	return items
}

func (d *DocView) table(b *Block) Widget {
	cols := 0
	for _, r := range b.Rows {
		cols = max(cols, len(r))
	}
	if cols == 0 {
		return nil
	}
	g := NewGrid(cols)
	g.ColGap, g.RowGap = 1, 1
	g.Padding = Pad(1)
	var cells []Widget
	for ri, r := range b.Rows {
		head := ri < b.HeaderRows
		for ci := 0; ci < cols; ci++ {
			var spans []Span
			var cb *Block
			if ci < len(r) {
				cb = &r[ci]
				spans = cb.Spans
			}
			if head {
				sp := make([]Span, len(spans))
				for i, s := range spans {
					if s.Style == Regular {
						s.Style = Bold
					}
					sp[i] = s
				}
				spans = sp
			}
			t := d.para(spans)
			if ci < len(b.Align) {
				t.Align = b.Align[ci]
			}
			cell := &docCell{head: head, stripe: !head && (ri-b.HeaderRows)%2 == 1}
			cell.Axis = Vertical
			cell.SetChildren(t)
			t.page = cell.fill
			if cb != nil {
				d.addBuilt(&docBuilt{cb, cell})
			}
			cells = append(cells, cell)
		}
	}
	g.SetChildren(cells...)
	tb := newDocBox(docTable, g)
	tb.AlignSelf = AlignStart // as wide as its columns, not the page
	return tb
}

// applySpacing sets the gaps and heading margins from the theme.
func (d *DocView) applySpacing() {
	t := d.Theme()
	if t == nil {
		return
	}
	spaceBlocks(&d.Flex, d.kinds, 1, t)
}

// ThemeChanged recomputes the spacing, and rebuilds the headings when
// the theme's type scale gives them another size or style.
func (d *DocView) ThemeChanged() {
	d.applySpacing()
	if t := d.Theme(); t != nil && t.Type != d.heads && len(d.top) > 0 && d.hasHeadings() {
		d.Rebuild()
	}
}

func (d *DocView) hasHeadings() bool {
	for _, k := range d.kinds {
		if k == BlockHeading {
			return true
		}
	}
	return false
}

func spaceBlocks(f *Flex, kinds []BlockKind, gapEm float64, t *Theme) {
	em := t.FontSize
	f.Gap = gapEm * em
	for i, w := range f.Children() {
		if i >= len(kinds) {
			break
		}
		b := w.WidgetBase()
		b.Margin = Insets{}
		if kinds[i] == BlockHeading && i > 0 {
			b.Margin.Top = 0.6 * em
		}
	}
	f.Relayout()
}

// SourceBlock returns the innermost block whose source range holds
// offset and its rectangle in the view's coordinates, for scrolling a
// preview to match an editor: the block's Source and SourceEnd tell how
// far into it the offset lies.
func (d *DocView) SourceBlock(offset int) (*Block, gfx.Rect, bool) {
	r, best := d.sourceRect(offset)
	if best < 0 {
		return nil, gfx.Rect{}, false
	}
	return d.built[best].b, r, true
}

// BlockAt returns the innermost block with a source range under p,
// given in the view's coordinates, and its rectangle; ok is false where
// there is none.
func (d *DocView) BlockAt(p gfx.Point) (b *Block, r gfx.Rect, ok bool) {
	best := d.blockAt(p)
	if best < 0 {
		return nil, gfx.Rect{}, false
	}
	return d.built[best].b, d.viewRect(d.built[best].w), true
}

func (d *DocView) viewRect(w Widget) gfx.Rect {
	wr := w.WidgetBase().WindowRect()
	me := d.WindowRect()
	return gfx.Rect{X: wr.X - me.X, Y: wr.Y - me.Y, W: wr.W, H: wr.H}
}

// SourceRect returns the rectangle, in the view's coordinates, of the
// innermost block whose source range holds offset, for scrolling a
// preview to an editor's caret.
func (d *DocView) SourceRect(offset int) (gfx.Rect, bool) {
	r, best := d.sourceRect(offset)
	return r, best >= 0
}

func (d *DocView) sourceRect(offset int) (gfx.Rect, int) {
	best := -1
	for i, e := range d.built {
		if offset < e.b.Source || offset >= e.b.SourceEnd {
			continue
		}
		if best < 0 || e.b.SourceEnd-e.b.Source <= d.built[best].b.SourceEnd-d.built[best].b.Source {
			best = i
		}
	}
	if best < 0 {
		return gfx.Rect{}, -1
	}
	return d.viewRect(d.built[best].w), best
}

// SourceAt returns the source offset of the innermost block under p,
// given in the view's coordinates, for jumping from the preview to the
// editor; ok is false where no block with a source range lies.
func (d *DocView) SourceAt(p gfx.Point) (offset int, ok bool) {
	best := d.blockAt(p)
	if best < 0 {
		return 0, false
	}
	return d.built[best].b.Source, true
}

func (d *DocView) blockAt(p gfx.Point) int {
	me := d.WindowRect()
	at := gfx.Point{X: p.X + me.X, Y: p.Y + me.Y}
	best := -1
	for i, e := range d.built {
		if e.b.SourceEnd <= e.b.Source || !contains(e.w.WidgetBase().WindowRect(), at) {
			continue
		}
		if best < 0 || e.b.SourceEnd-e.b.Source <= d.built[best].b.SourceEnd-d.built[best].b.Source {
			best = i
		}
	}
	return best
}

// WidgetFor returns the widget built for b (a pointer into Blocks), or
// nil.
func (d *DocView) WidgetFor(b *Block) Widget {
	for _, e := range d.built {
		if e.b == b {
			return e.w
		}
	}
	return nil
}

// docColumn is a vertical run of blocks inside a quote or list, or, with
// list set, the items of a list.
type docColumn struct {
	Flex
	gapEm float64
	kinds []BlockKind
	list  bool
}

// Access describes a list's column to assistive technology (Accessible):
// a list. Other columns have no node.
func (c *docColumn) Access(ac *AccessContext) {
	if c.list {
		ac.Node.Role = a11y.RoleList
	}
}

// ThemeChanged recomputes the spacing between the column's blocks from the
// theme's font size.
func (c *docColumn) ThemeChanged() {
	if t := c.Theme(); t != nil {
		spaceBlocks(&c.Flex, c.kinds, c.gapEm, t)
	}
}

type docBoxKind uint8

const (
	docUnderline docBoxKind = iota // h1, h2: a line under the text
	docQuote                       // a bar on the left
	docCode                        // a tinted, rounded panel
	docTable                       // the grid's lines
)

// docBox decorates one child.
type docBox struct {
	Base
	kind  docBoxKind
	child Widget
}

func newDocBox(kind docBoxKind, child Widget) *docBox {
	b := &docBox{kind: kind, child: child}
	b.SetChildren(child)
	return b
}

func (b *docBox) insets() Insets {
	t := b.Theme()
	em := t.FontSize
	switch b.kind {
	case docUnderline:
		return Insets{Bottom: 0.35 * em}
	case docQuote:
		return Insets{Left: em}
	case docCode:
		return Insets{Top: 0.7 * em, Right: em, Bottom: 0.7 * em, Left: em}
	}
	return Insets{}
}

// Measure measures the child inside the box's insets; blocks fill the
// available width except tables.
func (b *docBox) Measure(c Constraints) Size {
	in := b.insets()
	cc := c
	cc.MinW, cc.MinH = 0, 0
	cc.MaxW = max(0, c.MaxW-in.Left-in.Right)
	cc.MaxH = max(0, c.MaxH-in.Top-in.Bottom)
	s := MeasureChild(b.child, cc)
	w := s.W + in.Left + in.Right
	if b.kind != docTable {
		w = max(w, c.MaxW) // blocks span the column, except tables
		if w > 1e9 {
			w = s.W + in.Left + in.Right
		}
	}
	return c.Clamp(Size{w, s.H + in.Top + in.Bottom})
}

// Arrange places the child inside the box's insets.
func (b *docBox) Arrange() {
	in := b.insets()
	b.child.WidgetBase().SetRect(in.Shrink(b.Bounds()))
}

// Paint draws the box's decoration: underline rule, quote bar, code background
// or table border colour.
func (b *docBox) Paint(p *Painter) {
	t := p.Theme
	r := b.Bounds()
	switch b.kind {
	case docUnderline:
		p.Fill(gfx.Rect{Y: r.H - 1, W: r.W, H: 1}, t.Border)
	case docQuote:
		p.FillRound(gfx.Rect{W: 3, H: r.H}, 1.5, t.BorderStrong)
	case docCode:
		p.FillRound(r, t.Radius, Mix(t.Field, t.Text, 0.05))
		p.StrokeRound(r, t.Radius, 1, t.Border)
	case docTable:
		p.Fill(r, t.Border)
	}
}

// docCell is a table cell's background.
type docCell struct {
	Flex
	head, stripe bool
}

// ThemeChanged recomputes the cell padding from the theme's font size.
func (c *docCell) ThemeChanged() {
	if t := c.Theme(); t != nil {
		c.Padding = Insets{Top: 0.35 * t.FontSize, Right: 0.7 * t.FontSize, Bottom: 0.35 * t.FontSize, Left: 0.7 * t.FontSize}
		c.Relayout()
	}
}

// Paint fills the cell with the header, stripe or plain window background.
func (c *docCell) Paint(p *Painter) { p.Fill(c.Bounds(), c.fill(p.Theme)) }

// fill is the cell's background colour.
func (c *docCell) fill(t *Theme) gfx.Color {
	switch {
	case c.head:
		return Mix(t.Window, t.Text, 0.06)
	case c.stripe:
		return Mix(t.Window, t.Text, 0.025)
	}
	return t.Window
}

// docItem is a list item: a marker column and the item's blocks.
type docItem struct {
	Base
	marker, body  Widget
	digits        int
	ordered, task bool
	pos, count    int    // the item is pos of count in its list, from 1
	text          string // the text of a task's first block
}

// stringsChanged names a task's checkbox again, for one that the Root's
// Strings names.
func (it *docItem) stringsChanged() { it.nameTask() }

// nameTask names a task's checkbox after its task: the first paragraph
// as screen readers read it, or with a Custom body the text of the
// item's first block, or, with neither, Strings.Done.
func (it *docItem) nameTask() {
	cb, ok := it.marker.(*Checkbox)
	if !ok || !it.task {
		return
	}
	name := it.text
	if col, ok := it.body.(*docColumn); ok && len(col.children) > 0 {
		if t, ok := col.children[0].(*RichText); ok {
			name = t.accString()
		}
	}
	if strings.TrimSpace(name) == "" {
		name = stringsOf(it).Done
	}
	cb.Label = name
}

func (it *docItem) markerW() float64 {
	em := it.Theme().FontSize
	if it.ordered {
		return 0.6*em*float64(it.digits) + 0.6*em
	}
	return 1.4 * em
}

// Measure sizes the marker column plus the item's body.
func (it *docItem) Measure(c Constraints) Size {
	mw := it.markerW()
	gap := 0.5 * it.Theme().FontSize
	ms := MeasureChild(it.marker, Loose(Size{mw, Inf}))
	bc := Constraints{MaxW: max(0, c.MaxW-mw-gap), MaxH: Inf}
	bs := MeasureChild(it.body, bc)
	return c.Clamp(Size{mw + gap + bs.W, max(ms.H, bs.H)})
}

// Arrange places the marker, lined up with the body's first line, and the
// body.
func (it *docItem) Arrange() {
	it.nameTask() // a picture that came in the text may have changed it
	mw := it.markerW()
	gap := 0.5 * it.Theme().FontSize
	ms := MeasureChild(it.marker, Loose(Size{mw, Inf}))
	// Line the marker up with the body's first line.
	line := it.Theme().Body().Metrics().LineHeight()
	y := max(0, (line-ms.H)/2)
	x := mw - ms.W
	if it.task {
		x = max(0, mw-ms.W)
	}
	it.marker.WidgetBase().SetRect(gfx.Rect{X: x, Y: y, W: ms.W, H: ms.H})
	it.body.WidgetBase().SetRect(gfx.Rect{X: mw + gap, W: max(0, it.rect.W-mw-gap), H: it.rect.H})
}

// The accessibility of a list item: one node, a11y.RoleListItem, for the
// marker and the first paragraph together, so that a screen reader reads
// "bullet, first item" in one stop (#300). The paragraph's links and
// pictures are that node's children, as are the item's other blocks, a
// nested list among them. A task's checkbox is a control and keeps its
// own node. An item that does not begin with a paragraph has only its
// marker as its text.

// lead is the paragraph the item's node reads, or nil.
func (it *docItem) lead() *RichText {
	col, ok := it.body.(*docColumn)
	if !ok || len(col.children) == 0 || len(col.kinds) == 0 || col.kinds[0] != BlockParagraph || !accPlain(col) {
		return nil
	}
	t, ok := col.children[0].(*RichText)
	if !ok || t.HeadingLevel > 0 || !accPlain(t) {
		return nil
	}
	return t
}

// accPlain reports whether nothing was set on w that needs a node of its
// own to say: a name, a tooltip, focus or a state.
func accPlain(w Widget) bool {
	b := w.WidgetBase()
	return !b.hidden && !b.disabled && !b.focusable && b.Label == "" && b.Tooltip == "" && !b.accBusy && !b.accInvalid
}

// merged reports whether the item's node says what w would, so that w
// gets none of its own.
func (it *docItem) merged(w Widget) bool {
	if w == it.marker {
		return !it.task
	}
	t := it.lead()
	return t != nil && w == Widget(t)
}

// prefix is what the item's node reads before the paragraph: the marker
// and a space. A task has its checkbox instead.
func (it *docItem) prefix() string {
	if l, ok := it.marker.(*Label); ok && !it.task {
		return l.text + " "
	}
	return ""
}

// Access describes the list item to assistive technology (Accessible):
// its marker and first paragraph, and where in its list it is.
func (it *docItem) Access(c *AccessContext) {
	n := c.Node
	prefix := it.prefix()
	if t := it.lead(); t != nil {
		// The paragraph describes itself into the item's node, where it
		// is, and its links get IDs under the item's.
		sub := *c
		body, r := it.body.WidgetBase().rect, t.rect
		sub.origin = gfx.Point{X: c.origin.X + body.X + r.X, Y: c.origin.Y + body.Y + r.Y}
		t.Access(&sub)
		c.virtual = sub.virtual
		if prefix != "" && n.Text != nil {
			marker := moved(it.marker.WidgetBase().rect, c.origin.X, c.origin.Y)
			n.Text = prefixText(n.Text, prefix, marker)
			n.Name = n.Text.Value
		}
	} else {
		// A Text here too, as it tells a document's list from one to pick
		// from, which macOS shows as a table.
		n.Name = strings.TrimSpace(prefix)
		tx := &a11y.Text{Runs: []a11y.TextRun{}}
		if n.Name != "" {
			if r := moved(it.marker.WidgetBase().rect, c.origin.X, c.origin.Y); !r.Intersect(c.clip).Empty() {
				end := gfx.Rect{X: r.X + r.W, Y: r.Y, H: r.H}
				tx.Lines = []a11y.TextLine{{Bounds: end, X: []float64{end.X}}}
				tx = prefixText(tx, n.Name, r)
			} else {
				tx.Value = n.Name
			}
		}
		n.Text, n.Refuses = tx, a11y.KindsOf(a11y.SetSelection)
	}
	n.Role, n.Level = a11y.RoleListItem, 0
	n.Pos, n.SetSize = it.pos, it.count
}

// AccessRequest follows a link in the item's first paragraph, or selects
// its text (AccessActor).
func (it *docItem) AccessRequest(key int, r a11y.Request) bool {
	t := it.lead()
	if t == nil {
		return false
	}
	if key == -1 && r.Kind == a11y.SetSelection {
		// The marker cannot be selected.
		n := len(it.prefix())
		r.Start, r.End = max(0, r.Start-n), max(0, r.End-n)
	}
	return t.AccessRequest(key, r)
}

// prefixText is tx with prefix, a marker drawn at marker (window
// coordinates) and mostly a space, before it. tx is not changed: its
// slices are kept by the paragraph.
func prefixText(tx *a11y.Text, prefix string, marker gfx.Rect) *a11y.Text {
	p := len(prefix)
	out := *tx
	out.Value = prefix + tx.Value
	out.Caret, out.SelStart, out.SelEnd = tx.Caret+p, tx.SelStart+p, tx.SelEnd+p
	out.Runs = slices.Clone(tx.Runs)
	for i := range out.Runs {
		out.Runs[i].Start += p
		out.Runs[i].End += p
	}
	out.Lines = slices.Clone(tx.Lines)
	for i := range out.Lines {
		l := &out.Lines[i]
		first := l.Start == 0
		l.Start += p
		l.End += p
		if !first || l.XStart != 0 {
			if l.XStart > 0 {
				l.XStart += p
			}
			continue
		}
		// The first line begins with the marker.
		l.Start = 0
		xs := make([]float64, p, p+len(l.X))
		for k := range xs {
			xs[k] = math.NaN() // inside a character
		}
		runes, k := float64(utf8.RuneCountInString(prefix)-1), 0
		for at := range prefix {
			xs[at] = marker.X + marker.W*float64(k)/max(runes, 1)
			k++
		}
		l.X = append(xs, l.X...)
		l.Bounds = union(marker, l.Bounds)
	}
	return &out
}
