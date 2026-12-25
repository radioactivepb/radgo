package rtf

import (
	"bytes"
	"errors"
	"strings"
	"testing"
	"time"

	"git.radon.win/radon/radgo/radlib/doc/docx"
	"git.radon.win/radon/radgo/radlib/internal/testutil"
)

func read(t *testing.T, s string) *docx.Document {
	t.Helper()
	d, err := Read(strings.NewReader(s), nil)
	if err != nil {
		t.Fatal(err)
	}
	return d
}

func paras(d *docx.Document) []*docx.Paragraph {
	var out []*docx.Paragraph
	for _, b := range d.Blocks {
		if p, ok := b.(*docx.Paragraph); ok {
			out = append(out, p)
		}
	}
	return out
}

func text(p *docx.Paragraph) string {
	var b strings.Builder
	for _, r := range p.Runs {
		b.WriteString(r.Text)
	}
	return b.String()
}

func TestNotRTF(t *testing.T) {
	for _, s := range []string{"", "hello", "{\\rt", "<html>"} {
		if _, err := Read(strings.NewReader(s), nil); !errors.Is(err, ErrFormat) {
			t.Errorf("%q: err = %v, want ErrFormat", s, err)
		}
	}
	if _, err := Read(strings.NewReader("\xef\xbb\xbf\r\n{\\rtf1 x}"), nil); err != nil {
		t.Errorf("BOM and blank lines: %v", err)
	}
}

func TestTooLarge(t *testing.T) {
	s := "{\\rtf1 " + strings.Repeat("x", 100) + "}"
	if _, err := Read(strings.NewReader(s), &Options{MaxSize: 50}); !errors.Is(err, ErrTooLarge) {
		t.Errorf("err = %v, want ErrTooLarge", err)
	}
}

func TestCharacterFormatting(t *testing.T) {
	d := read(t, `{\rtf1\ansi{\fonttbl{\f0 Times;}{\f1\fmodern Courier New;}}{\colortbl;\red255\green0\blue0;}
plain {\b bold} {\i italic \i0 upright} {\ul under}{\ulnone  no} {\strike gone} x{\super 2} H{\sub 2}O {\f1 code} {\cf1 red} {\v hidden}{\deleted removed}end\par}`)
	ps := paras(d)
	if len(ps) != 1 {
		t.Fatalf("%d paragraphs", len(ps))
	}
	want := []docx.Run{
		{Text: "plain "}, {Text: "bold", Bold: true}, {Text: " "}, {Text: "italic ", Italic: true},
		{Text: "upright "}, {Text: "under", Underline: true}, {Text: " no "}, {Text: "gone", Strike: true},
		{Text: " x"}, {Text: "2", Superscript: true}, {Text: " H"}, {Text: "2", Subscript: true},
		{Text: "O "}, {Text: "code", Code: true}, {Text: " "}, {Text: "red", Color: "FF0000"},
		{Text: " end"},
	}
	got := ps[0].Runs
	if len(got) != len(want) {
		t.Fatalf("runs:\n got %+v\nwant %+v", got, want)
	}
	for i := range want {
		if got[i] != want[i] {
			t.Errorf("run %d: got %+v, want %+v", i, got[i], want[i])
		}
	}
}

func TestEncodings(t *testing.T) {
	cases := []struct{ in, want string }{
		{`{\rtf1\ansi caf\'e9 \'93q\'94\par}`, "café “q”"},
		{`{\rtf1\ansi\ansicpg1251 \'cf\'f0\'e8\'e2\'e5\'f2\par}`, "Привет"},
		{`{\rtf1\ansi{\fonttbl{\f0\fcharset0 Arial;}{\f1\fcharset128 MS Mincho;}}\f1 \'93\'fa\'96\'7b\f0  ok\par}`, "日本 ok"},
		{`{\rtf1\ansi{\fonttbl{\f0\fcharset134 SimSun;}}\deff0 \'d6\'d0\'ce\'c4\par}`, "中文"},
		{`{\rtf1\ansi\uc1 \u8364?\u-3913?\par}`, "€\uf0b7"},
		{`{\rtf1\ansi\uc2 a\u20013\'d6\'d0b\par}`, "a中b"},
		{`{\rtf1\ansi\uc0 \u55357\u56832  x\par}`, "😀 x"},
		{`{\rtf1\ansi {\uc1 \u955 ?}\'e9\par}`, "λé"},
		{`{\rtf1\ansi\uc0 a\u-10240 b\u-9216 c\u-10240\u-10240\u-9216 d\par}`, "a\ufffdb\ufffdc\ufffd\U00010000d"},
		{`{\rtf1\ansi a\~b\_c\emdash\endash\bullet\lquote\rquote\ldblquote\rdblquote\tab d\par}`, "a\u00a0b‑c—–•‘’“”\td"},
		{`{\rtf1\ansi a\-b c\{d\}\\\par}`, "ab c{d}\\"},
		{`{\rtf1\mac \'8e\par}`, "é"},
		{`{\rtf1\pc \'82\par}`, "é"},
	}
	for _, c := range cases {
		d := read(t, c.in)
		ps := paras(d)
		if len(ps) == 0 {
			t.Errorf("%s: no paragraph", c.in)
			continue
		}
		if got := text(ps[0]); got != c.want {
			t.Errorf("%s:\n got %q\nwant %q", c.in, got, c.want)
		}
	}
}

func TestSkippedDestinations(t *testing.T) {
	d := read(t, `{\rtf1\ansi{\*\generator Foo;}{\header head}{\footer foot}{\*\unknown junk}{\*\bkmkstart b}
{\pntext\f0 1.\tab}body{\*\atnid x}{\annotation note}{\xe index}{\*\shpinst{\sp{\sn a}{\sv b}}}\par}`)
	if got := strings.TrimSpace(d.Text()); got != "body" {
		t.Errorf("text = %q, want %q", got, "body")
	}
}

func TestInfo(t *testing.T) {
	d := read(t, `{\rtf1\ansi{\info{\title The \'c9t\'e9}{\author Ann}{\subject S}{\operator Op}{\creatim\yr2024\mo3\dy5\hr10\min30}{\revtim\yr2025\mo1\dy2}}x\par}`)
	if d.Title != "The Été" || d.Author != "Ann" || d.Subject != "S" {
		t.Errorf("info = %q %q %q", d.Title, d.Author, d.Subject)
	}
	if want := time.Date(2024, 3, 5, 10, 30, 0, 0, time.UTC); !d.Created.Equal(want) {
		t.Errorf("created = %v", d.Created)
	}
	if want := time.Date(2025, 1, 2, 0, 0, 0, 0, time.UTC); !d.Modified.Equal(want) {
		t.Errorf("modified = %v", d.Modified)
	}
	if strings.Contains(d.Text(), "Op") {
		t.Error("info text leaked into the body")
	}
}

func TestHeadingsAndAlignment(t *testing.T) {
	d := read(t, `{\rtf1\ansi{\stylesheet{\s0 Normal;}{\s1\outlinelevel0 heading 1;}{\s2 Heading 2;}{\s3 Quote;}{\*\cs10 Default Paragraph Font;}}
{\pard\s1 One\par}{\pard\s2 Two\par}{\pard\s3\qc Quote\par}{\pard\outlinelevel2 Three\par}{\pard\qr R\par}{\pard\qj J\par}}`)
	ps := paras(d)
	type want struct {
		heading int
		style   string
		align   string
	}
	ws := []want{{1, "heading 1", ""}, {2, "Heading 2", ""}, {0, "Quote", "center"}, {3, "", ""}, {0, "", "right"}, {0, "", "both"}}
	if len(ps) != len(ws) {
		t.Fatalf("%d paragraphs", len(ps))
	}
	for i, w := range ws {
		if ps[i].Heading != w.heading || ps[i].Style != w.style || ps[i].Align != w.align {
			t.Errorf("paragraph %d: heading %d style %q align %q, want %+v", i, ps[i].Heading, ps[i].Style, ps[i].Align, w)
		}
	}
}

const listTable = `{\*\listtable
{\list\listtemplateid1{\listlevel\levelnfc23\levelstartat1{\leveltext \'01\u8226 ?;}{\levelnumbers;}}{\listlevel\levelnfc0\levelstartat3{\leveltext \'02\'01.;}{\levelnumbers\'01;}}{\listname ;}\listid100}
{\list\listtemplateid2{\listlevel\levelnfc0\levelstartat1{\leveltext \'02\'00.;}{\levelnumbers\'01;}}\listid200}}
{\*\listoverridetable{\listoverride\listid100\listoverridecount0\ls1}{\listoverride\listid200\listoverridecount0\ls2}}`

func TestLists(t *testing.T) {
	d := read(t, `{\rtf1\ansi`+listTable+`
{\listtext\'95\tab}\pard\ls1 bullet\par
{\listtext 3.\tab}\pard\ls1\ilvl1 nested\par
{\listtext 1.\tab}\pard\ls2 numbered\par
\pard plain\par}`)
	ps := paras(d)
	if len(ps) != 4 {
		t.Fatalf("%d paragraphs: %s", len(ps), d.Text())
	}
	want := []*docx.List{{Level: 0, Ordered: false, ID: 1}, {Level: 1, Ordered: true, ID: 1, Start: 3}, {Level: 0, Ordered: true, ID: 2}, nil}
	for i, w := range want {
		g := ps[i].List
		if (g == nil) != (w == nil) || g != nil && *g != *w {
			t.Errorf("paragraph %d (%q): list %+v, want %+v", i, text(ps[i]), g, w)
		}
	}
	if got := text(ps[0]); got != "bullet" {
		t.Errorf("list text leaked: %q", got)
	}
}

func TestTable(t *testing.T) {
	d := read(t, `{\rtf1\ansi before\par
\trowd\trhdr\clmgf\cellx1000\clmrg\cellx2000\cellx3000\pard\intbl A\cell\cell B\cell\row
\trowd\clvmgf\cellx1000\cellx2000\cellx3000\pard\intbl C\cell D\par E\cell F\cell\row
\trowd\clvmrg\cellx1000\cellx2000\cellx3000\pard\intbl\cell G\cell H\cell\row
\pard after\par}`)
	if len(d.Blocks) != 3 {
		t.Fatalf("%d blocks", len(d.Blocks))
	}
	tb, ok := d.Blocks[1].(*docx.Table)
	if !ok {
		t.Fatalf("block 1 is %T", d.Blocks[1])
	}
	if len(tb.Rows) != 3 || !tb.Rows[0].Header || tb.Rows[1].Header {
		t.Fatalf("rows: %+v", tb.Rows)
	}
	r0 := tb.Rows[0].Cells
	if len(r0) != 2 || r0[0].Span != 2 || cellText(r0[0]) != "A" || cellText(r0[1]) != "B" {
		t.Errorf("row 0: %+v", r0)
	}
	r1 := tb.Rows[1].Cells
	if len(r1) != 3 || len(r1[1].Blocks) != 2 || cellText(r1[1]) != "D|E" {
		t.Errorf("row 1: %+v", r1)
	}
	r2 := tb.Rows[2].Cells
	if len(r2) != 3 || !r2[0].Merged || cellText(r2[1]) != "G" {
		t.Errorf("row 2: %+v", r2)
	}
	md := d.Markdown(nil)
	if !strings.Contains(md, "| A |") || !strings.Contains(md, "after") {
		t.Errorf("markdown:\n%s", md)
	}
}

func cellText(c docx.TableCell) string {
	var s []string
	for _, b := range c.Blocks {
		if p, ok := b.(*docx.Paragraph); ok {
			s = append(s, text(p))
		}
	}
	return strings.Join(s, "|")
}

func TestHyperlinks(t *testing.T) {
	d := read(t, `{\rtf1\ansi See {\field{\*\fldinst {HYPERLINK "https://example.com/a b" \\o "tip"}}{\fldrslt {\ul the site}}}, {\field{\*\fldinst HYPERLINK \\l "sec1"}{\fldrslt here}} and {\field{\*\fldinst PAGE}{\fldrslt 7}}.\par}`)
	ps := paras(d)
	var links []string
	for _, r := range ps[0].Runs {
		if r.Link != "" {
			links = append(links, r.Text+"="+r.Link)
		}
	}
	want := "the site=https://example.com/a b,here=#sec1"
	if got := strings.Join(links, ","); got != want {
		t.Errorf("links %q, want %q", got, want)
	}
	if got := text(ps[0]); got != "See the site, here and 7." {
		t.Errorf("text %q", got)
	}
}

func TestHyperlinkInstr(t *testing.T) {
	for in, want := range map[string]string{
		`HYPERLINK "http://x.org"`:            "http://x.org",
		` HYPERLINK http://x.org/ \o "Tip"`:   "http://x.org/",
		`HYPERLINK \l "anchor"`:               "#anchor",
		`HYPERLINK "http://x.org" \l "frag"`:  "http://x.org#frag",
		`HYPERLINK \t "_blank" "http://y.io"`: "http://y.io",
		`PAGEREF x`:                           "",
		``:                                    "",
		`HYPERLINK "unterminated`:             "unterminated",
	} {
		if got := hyperlink(in); got != want {
			t.Errorf("hyperlink(%q) = %q, want %q", in, got, want)
		}
	}
}

func TestNotes(t *testing.T) {
	d := read(t, `{\rtf1\ansi Text{\super\chftn}{\footnote\pard\plain{\super\chftn} The note.\par Second.}{\*\footnote\ftnalt\pard\chftn  End {\b note}}.\par}`)
	ps := paras(d)
	if len(ps) != 1 {
		t.Fatalf("%d paragraphs", len(ps))
	}
	var refs []string
	for _, r := range ps[0].Runs {
		if r.Footnote != 0 {
			refs = append(refs, "f")
		}
		if r.Endnote != 0 {
			refs = append(refs, "e")
		}
	}
	if strings.Join(refs, "") != "fe" || text(ps[0]) != "Text." {
		t.Errorf("runs %+v", ps[0].Runs)
	}
	fn := d.Footnotes[1]
	if len(fn) != 2 || text(fn[0].(*docx.Paragraph)) != "The note." || text(fn[1].(*docx.Paragraph)) != "Second." {
		t.Errorf("footnote %+v", fn)
	}
	en := d.Endnotes[1]
	if len(en) != 1 || text(en[0].(*docx.Paragraph)) != "End note" {
		t.Errorf("endnote %+v", en)
	}
}

func TestPictures(t *testing.T) {
	png := "89504e470d0a1a0a"
	d := read(t, `{\rtf1\ansi a{\*\shppict{\pict\pngblip\picw10\pich20\picwgoal200\pichgoal400\picscalex50\picscaley100 `+png+`
}}{\nonshppict{\pict\wmetafile8 0102}}b{\pict\jpegblip\picw4\pich4\bin3 `+"\xff\xd8\xff"+`}{\pict\dibitmap0 00}{\shp{\*\shpinst\shpleft0\shptop0\shpright400\shpbottom200{\sp{\sn pib}{\sv {\pict\pngblip `+png+`}}}{\sp{\sn fillBlip}{\sv {\pict\pngblip 00}}}}{\shprslt fallback}}\par}`)
	ps := paras(d)
	var imgs []*docx.Image
	for _, r := range ps[0].Runs {
		if r.Image != nil {
			imgs = append(imgs, r.Image)
		}
	}
	if len(imgs) != 3 {
		t.Fatalf("%d images; runs %+v", len(imgs), ps[0].Runs)
	}
	if imgs[0].ContentType != "image/png" || !bytes.Equal(imgs[0].Data, []byte("\x89PNG\r\n\x1a\n")) || imgs[0].Width != 5 || imgs[0].Height != 20 {
		t.Errorf("png: %+v", imgs[0])
	}
	if imgs[1].ContentType != "image/jpeg" || string(imgs[1].Data) != "\xff\xd8\xff" || imgs[1].Width != 3 {
		t.Errorf("jpeg: %+v", imgs[1])
	}
	if imgs[2].ContentType != "image/png" || imgs[2].Width != 20 || imgs[2].Height != 10 {
		t.Errorf("shape picture: %+v", imgs[2])
	}
	if text(ps[0]) != "ab" {
		t.Errorf("text %q", text(ps[0]))
	}
	d, _ = Read(strings.NewReader(`{\rtf1{\pict\pngblip 89504e47}\par}`), &Options{NoImages: true})
	if r := paras(d)[0].Runs; len(r) != 1 || r[0].Image == nil || r[0].Image.Data != nil {
		t.Errorf("NoImages: %+v", r)
	}
}

func TestBreaks(t *testing.T) {
	d := read(t, `{\rtf1 a\line b\page c\sect d}`)
	ps := paras(d)
	if len(ps) != 2 || text(ps[0]) != "a\nbc" || !ps[0].Runs[1].PageBreak || text(ps[1]) != "d" {
		t.Errorf("paragraphs: %+v", ps)
	}
}

func TestPageSetup(t *testing.T) {
	d := read(t, `{\rtf1\paperw11906\paperh16838\margl1134 x}`)
	if d.PageSize.Width != 595.3 || d.PageSize.Height != 841.9 || d.Margins != 56.7 {
		t.Errorf("page %+v margins %v", d.PageSize, d.Margins)
	}
}

func TestMalformed(t *testing.T) {
	for _, s := range []string{
		`{\rtf1 unclosed {\b group`,
		`{\rtf1 extra}}}} closers`,
		`{\rtf1 \'zz \'4`,
		`{\rtf1 \u`,
		`{\rtf1 \bin99999 x}`,
		`{\rtf1 \cell\row\cell}`,
		`{\rtf1 {\footnote {\footnote deep}}}`,
		`{\rtf1 {\field{\fldrslt x}}}`,
		`{\rtf1 ` + strings.Repeat("{", 5000) + "x" + strings.Repeat("}", 5000),
		`{\rtf1 \abcdefghijklmnopqrstuvwxyzabcdefghijklmnop123456789012345 x}`,
	} {
		if _, err := Read(strings.NewReader(s), nil); err != nil {
			t.Errorf("%.40q: %v", s, err)
		}
	}
}

func TestDeepNesting(t *testing.T) {
	s := `{\rtf1 a` + strings.Repeat("{x", 3000) + strings.Repeat("}", 3000) + ` b\par}`
	d := read(t, s)
	if got := text(paras(d)[0]); got != "a"+strings.Repeat("x", 3000)+" b" {
		t.Errorf("got %d characters", len(got))
	}
}

// TestManyRuns checks that a paragraph of many formatting groups reads
// in linear time.
func TestManyRuns(t *testing.T) {
	var b strings.Builder
	b.WriteString(`{\rtf1 `)
	for i := 0; i < 200000; i++ {
		b.WriteString(`{\b0 x}`)
	}
	b.WriteString(`\par}`)
	start := time.Now()
	d := read(t, b.String())
	if el, limit := time.Since(start), testutil.Scale(5*time.Second); el > limit {
		t.Errorf("took %v, want at most %v", el, limit)
	}
	if got := len(text(paras(d)[0])); got != 200000 {
		t.Errorf("%d characters", got)
	}
}

// An edit of Section.Page on a document that was read is written.
func TestSectionPageEditedAfterRead(t *testing.T) {
	in := `{\rtf1\ansi\paperw12240\paperh15840\margl1440 x\par}`
	d, err := Read(strings.NewReader(in), nil)
	if err != nil {
		t.Fatal(err)
	}
	d.Section = &docx.Section{Page: docx.PageSetup{Size: docx.A4, Margins: docx.PageMargins{Top: 20, Right: 20, Bottom: 20, Left: 20}}}
	var out bytes.Buffer
	if err := d.Write(&out); err != nil {
		t.Fatal(err)
	}
	back, err := docx.Read(bytes.NewReader(out.Bytes()), int64(out.Len()), nil)
	if err != nil {
		t.Fatal(err)
	}
	if back.PageSize != docx.A4 || back.Margins != 20 {
		t.Errorf("page %+v, margin %v", back.PageSize, back.Margins)
	}
}
