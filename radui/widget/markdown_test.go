package widget

import (
	"runtime"
	"strings"
	"testing"

	"git.radon.win/radon/radgo/radlib/doc/markdown"
	"git.radon.win/radon/radgo/radui/text"
)

const mdSample = `# Notes

Some *emphasis*, **strong**, ***both***, ~~struck~~, ` + "`code`" + `,
a [link](https://example.com "title") and a footnote[^1].

## Tasks

- [x] Buy milk
- [ ] Write the *report*
  1. draft
  2. edit

> Quoted, with a hard  
> break.

| Name | Qty |
|:-----|----:|
| Tea  |   2 |

![logo](logo.png)

` + "```go\nfmt.Println(\"hi\")\n```" + `

---

[^1]: The note.
`

func TestMarkdownBlocks(t *testing.T) {
	bs := MarkdownBlocks(markdown.Parse([]byte(mdSample), nil))
	var kinds []BlockKind
	for _, b := range bs {
		kinds = append(kinds, b.Kind)
	}
	want := []BlockKind{BlockHeading, BlockParagraph, BlockHeading, BlockList, BlockQuote, BlockTable,
		BlockImage, BlockCode, BlockRule, BlockRule, BlockList}
	if len(kinds) != len(want) {
		t.Fatalf("kinds %v, want %v", kinds, want)
	}
	for i := range want {
		if kinds[i] != want[i] {
			t.Fatalf("kinds %v, want %v", kinds, want)
		}
	}
	p := bs[1]
	styles := map[string]Span{}
	for _, s := range p.Spans {
		styles[s.Text] = s
	}
	if styles["emphasis"].Style != Italic || styles["strong"].Style != Bold || styles["both"].Style != BoldItalic {
		t.Errorf("emphasis styles: %+v", p.Spans)
	}
	if !styles["struck"].Strikethrough || styles["code"].Style != Mono || styles["link"].Link != "https://example.com" {
		t.Errorf("inline styles: %+v", p.Spans)
	}
	if fr := styles["1"]; fr.Link != "footnote:1" || fr.Position != text.Superscript || fr.Scale != 0 {
		t.Errorf("footnote reference: %+v", p.Spans)
	}
	if got := mdSample[p.Source:p.SourceEnd]; !strings.HasPrefix(got, "Some *emphasis*") || !strings.HasSuffix(got, "footnote[^1].") {
		t.Errorf("paragraph source %q", got)
	}
	l := bs[3]
	if !l.Tight || len(l.Children) != 2 || !l.Children[0].Task || !l.Children[0].Checked || l.Children[1].Checked {
		t.Errorf("task list: %+v", l)
	}
	if nested := l.Children[1].Children[1]; nested.Kind != BlockList || !nested.Ordered || nested.Start != 1 {
		t.Errorf("nested list: %+v", nested)
	}
	if q := bs[4].Children[0].Spans; !strings.Contains(spansText(q), "hard\nbreak") {
		t.Errorf("hard break: %q", spansText(q))
	}
	if tb := bs[5]; len(tb.Rows) != 2 || len(tb.Align) != 2 || tb.Rows[1][1].Spans[0].Text != "2" {
		t.Errorf("table: %+v", tb)
	}
	if bs[6].Image != "logo.png" || spansText(bs[6].Spans) != "logo" {
		t.Errorf("image: %+v", bs[6])
	}
	if bs[7].Lang != "go" || bs[7].Code != "fmt.Println(\"hi\")\n" {
		t.Errorf("code: %+v", bs[7])
	}
	if fn := bs[10]; !fn.Ordered || fn.Start != 1 || spansText(fn.Children[0].Children[0].Spans) != "The note." {
		t.Errorf("footnotes: %+v", fn)
	}
}

func spansText(ss []Span) string {
	var b strings.Builder
	for _, s := range ss {
		b.WriteString(s.Text)
	}
	return b.String()
}

func TestMarkdownView(t *testing.T) {
	v := NewMarkdownView(mdSample)
	var edits []string
	v.OnEdit = func(s string) { edits = append(edits, s) }
	ed := NewTextArea()
	ed.SetText(mdSample)
	ed.Select(3, 3)
	v.OnReplace = func(start, end int, s string) { ed.Replace(start, end, s) }
	tasks := 0
	v.OnTask = func(*Block, bool) { tasks++ } // must not replace the source edit
	r, _ := newTestRoot(t, 480, 900, NewScrollView(Padded(Pad(16), v)))
	r.Layout()
	snapshot(t, r, "markdown")
	var boxes []*Checkbox
	Walk(v, func(w Widget) bool {
		if c, ok := w.(*Checkbox); ok {
			boxes = append(boxes, c)
		}
		return true
	})
	if len(boxes) != 2 {
		t.Fatalf("%d task boxes", len(boxes))
	}
	br := boxes[1].WindowRect()
	click(r, br.X+br.W/2, br.Y+br.H/2)
	if len(edits) != 1 || !strings.Contains(edits[0], "- [x] Write the *report*") || !strings.Contains(edits[0], "- [x] Buy milk") {
		t.Fatalf("edit after ticking: %q", edits)
	}
	if ed.Text() != edits[0] {
		t.Fatalf("Replace in the editor gave a different text")
	}
	if a, b := ed.Selection(); a != 3 || b != 3 {
		t.Errorf("editor caret moved to %d,%d", a, b)
	}
	br = boxes[0].WindowRect()
	click(r, br.X+br.W/2, br.Y+br.H/2)
	if !strings.Contains(v.Markdown(), "- [ ] Buy milk") {
		t.Fatalf("unticking: %q", v.Markdown())
	}
	if tasks != 2 {
		t.Errorf("OnTask called %d times, want 2", tasks)
	}
	// Scroll sync: the table's rectangle is found from an offset in it.
	i := strings.Index(mdSample, "| Tea")
	if rect, ok := v.SourceRect(i); !ok || rect.H <= 0 {
		t.Errorf("SourceRect in the table: %v %v", rect, ok)
	}
}

// TestMarkdownViewReuse checks that SetMarkdown keeps the widgets of
// unchanged blocks, and that a kept task box edits the right bytes after
// text before it grew.
func TestMarkdownViewReuse(t *testing.T) {
	src := "# Title\n\nIntro.\n\n- [ ] milk\n- [ ] bread\n\nEnd.\n"
	v := NewMarkdownView(src)
	var got string
	v.OnEdit = func(s string) { got = s }
	newTestRoot(t, 400, 400, v)
	before := append([]Widget(nil), v.Children()...)
	src = strings.Replace(src, "Intro.", "A longer intro.", 1)
	v.SetMarkdown(src)
	after := v.Children()
	if len(after) != len(before) {
		t.Fatalf("children %d, want %d", len(after), len(before))
	}
	for i, w := range after {
		if (w == before[i]) != (i != 1) {
			t.Errorf("child %d reused = %v", i, w == before[i])
		}
	}
	list := &v.Blocks()[2]
	if v.WidgetFor(list) != after[2] {
		t.Error("WidgetFor misses a kept block")
	}
	var cb *Checkbox
	Walk(after[2], func(w Widget) bool {
		if c, ok := w.(*Checkbox); ok && cb == nil {
			cb = c
		}
		return true
	})
	cb.SetChecked(true)
	cb.OnChange(true)
	if want := strings.Replace(src, "[ ] milk", "[x] milk", 1); got != want {
		t.Errorf("edit after reuse:\n%q\nwant\n%q", got, want)
	}
	// The same slice changed in place rebuilds.
	bs := v.Blocks()
	bs[0].Spans = []Span{Plain("New")}
	v.SetBlocks(bs)
	if v.Children()[0] == after[0] {
		t.Error("in-place change kept the old widget")
	}
}

// TestMarkdownMergeLinear checks that merging many inline nodes of one
// style into one span costs memory in proportion to the text, not its
// square: each merge used to copy the whole span so far (#111).
func TestMarkdownMergeLinear(t *testing.T) {
	const n = 200000
	for _, tc := range []struct {
		name, unit string
		want       int // bytes of the paragraph's one span
	}{
		// "a" and a space per line; the last line ending is not text.
		{"soft breaks", "a\n", 2*n - 1},
		// "a" and "\n" per line; the last backslash is literal.
		{"hard breaks", "a\\\n", 2 * n},
		{"same links", "[a](u)", n},
	} {
		t.Run(tc.name, func(t *testing.T) {
			src := strings.Repeat(tc.unit, n)
			// No node limit: 200000 links are 400000+ nodes, past
			// radlib's DefaultMaxNodes (#209), which would cut the
			// paragraph; this test is about the merge, not the parser.
			doc := markdown.Parse([]byte(src), &markdown.Options{MaxNodes: -1})
			var before, after runtime.MemStats
			runtime.ReadMemStats(&before)
			bs := MarkdownBlocks(doc)
			runtime.ReadMemStats(&after)
			want := tc.want
			if len(bs) != 1 || len(bs[0].Spans) != 1 || len(bs[0].Spans[0].Text) != want {
				var spans, got int
				if len(bs) > 0 {
					spans = len(bs[0].Spans)
					if spans > 0 {
						got = len(bs[0].Spans[0].Text)
					}
				}
				t.Fatalf("got %d blocks, first with %d spans, first span %d bytes; want 1 paragraph of one %d-byte span", len(bs), spans, got, want)
			}
			// The quadratic merge allocated gigabytes here; the linear
			// one allocates a few small strings per node.
			const limit = 32 << 20
			if got := after.TotalAlloc - before.TotalAlloc; got > limit {
				t.Errorf("MarkdownBlocks allocated %d MiB, want at most %d MiB", got>>20, limit>>20)
			}
		})
	}
}
