package widget

import (
	"regexp"
	"strings"
	"testing"

	"git.radon.win/radon/radgo/radlib/doc/markdown"
	"git.radon.win/radon/radgo/radui/window"
)

// The clipboard HTML here is written by hand after the structure of what
// the programs put there: their wrappers, classes, conditional comments
// and mso styles.

// wordItem is a list paragraph of Word for Windows.
func wordItem(pos, list, font, mark, text string) string {
	return `<p class=MsoListParagraphCxSp` + pos + ` style='margin-left:.5in;mso-add-space:auto;
text-indent:-.25in;mso-list:` + list + `'><![if !supportLists]><span
style='font-family:` + font + `;mso-fareast-font-family:` + font + `;mso-bidi-font-family:
` + font + `'><span style='mso-list:Ignore'>` + mark + `<span style='font:7.0pt "Times New Roman"'>&nbsp;&nbsp;&nbsp;&nbsp;&nbsp;&nbsp;&nbsp;
</span></span></span><![endif]>` + text + `<o:p></o:p></p>
`
}

func wordDoc(body string) string {
	return `<html xmlns:v="urn:schemas-microsoft-com:vml"
xmlns:o="urn:schemas-microsoft-com:office:office"
xmlns:w="urn:schemas-microsoft-com:office:word"
xmlns="http://www.w3.org/TR/REC-html40">
<head>
<meta http-equiv=Content-Type content="text/html; charset=utf-8">
<meta name=ProgId content=Word.Document>
<link rel=File-List href="file:///C:/Users/a/AppData/Local/Temp/msohtmlclip1/01/clip_filelist.xml">
<!--[if gte mso 9]><xml><w:WordDocument><w:View>Normal</w:View></w:WordDocument></xml><![endif]-->
<style>
<!--
 /* Style Definitions */
 p.MsoNormal {mso-style-unhide:no; margin:0in; font-family:"Calibri",sans-serif;}
@list l0:level1 {mso-level-number-format:bullet;}
-->
</style>
</head>
<body lang=EN-US link="#0563C1" vlink="#954F72" style='tab-interval:.5in;word-wrap:break-word'>
<!--StartFragment-->
` + body + `
<!--EndFragment-->
</body>
</html>`
}

const (
	symbol = "Symbol"
	normal = `<p class=MsoNormal style='margin-bottom:8.0pt'>`
	docs   = `<meta charset='utf-8'><meta charset="utf-8"><b style="font-weight:normal;" id="docs-internal-guid-0f1e2d3c-7fff-1a2b-3c4d-5e6f708192a3">`
	docsP  = `<p dir="ltr" style="line-height:1.38;margin-top:0pt;margin-bottom:0pt;">`
	plain  = `<span style="font-size:11pt;font-family:Arial,sans-serif;color:#000000;background-color:transparent;font-weight:400;font-style:normal;font-variant:normal;text-decoration:none;vertical-align:baseline;white-space:pre;white-space:pre-wrap;">`
)

func docsSpan(weight, style, decoration, font, text string) string {
	return `<span style="font-size:11pt;font-family:` + font + `;color:#000000;background-color:transparent;font-weight:` + weight +
		`;font-style:` + style + `;font-variant:normal;text-decoration:` + decoration + `;vertical-align:baseline;white-space:pre-wrap;">` + text + `</span>`
}

func docsItem(level, text string) string {
	return `<li dir="ltr" style="list-style-type:disc;font-size:11pt;font-family:Arial,sans-serif;font-weight:400;font-style:normal;text-decoration:none;white-space:pre;" aria-level="` + level +
		`"><p dir="ltr" style="line-height:1.38;margin-top:0pt;margin-bottom:0pt;" role="presentation">` + plain + text + `</span></p></li>`
}

func onlineItem(tag, start, level, id, text string) string {
	return `<div class="ListContainerWrapper SCXW1234 BCX8"><` + tag + ` class="BulletListStyle1 SCXW1234 BCX8" role="list"` + start +
		`><li data-leveltext="%1." data-font="" data-listid="` + id + `" data-list-defn-props="{&quot;335552541&quot;:1}" aria-setsize="-1" data-aria-posinset="1" data-aria-level="` + level +
		`" role="listitem" class="OutlineElement Ltr SCXW1234 BCX8" style="margin:0px"><p class="Paragraph SCXW1234 BCX8" style="font-weight:normal;font-style:normal">` +
		`<span data-contrast="auto" class="TextRun SCXW1234 BCX8" style="font-weight:normal"><span class="NormalTextRun SCXW1234 BCX8">` + text +
		`</span></span><span class="EOP SCXW1234 BCX8" data-ccp-props="{}" style="font-size:12pt">&nbsp;</span></p></li></` + tag + `></div>`
}

func pasteInto(t testing.TB, src string) *RichEditor {
	t.Helper()
	e, r := richEditorRoot(t, "")
	r.SetClipboardData(map[string][]byte{window.MimeText: []byte("the plain text"), "text/html": []byte(src)})
	e.Paste()
	richReload(t, e)
	return e
}

func TestRichPasteWordProcessors(t *testing.T) {
	for _, c := range []struct{ name, src, want string }{
		{"Word text", wordDoc(normal + `Some <b>bold<span style='mso-spacerun:yes'>&nbsp; </span>words</b>, <i style='mso-bidi-font-style:normal'>italic</i>,
<u>under</u> and <s>struck</s>.<span style='mso-spacerun:yes'>&nbsp; </span>Then <a href="https://x.org/a">a link</a><span
style='mso-tab-count:1'>&nbsp;&nbsp;&nbsp;&nbsp;&nbsp;&nbsp; </span>tab.<o:p></o:p></p>
<p class=MsoNormal><o:p>&nbsp;</o:p></p>
` + normal + `Run <span style='font-family:"Courier New"'>go test</span> now<o:p></o:p></p>`),
			"Some **bold words**, *italic*, under and ~~struck~~. Then [a link](https://x.org/a) tab.\n\nRun `go test` now\n"},
		{"Word lists", wordDoc(normal + `Before<o:p></o:p></p>` +
			wordItem("First", "l0 level1 lfo1", symbol, "·", "one") +
			wordItem("Middle", "l0 level2 lfo1", `"Courier New"`, "o", "<b>deep</b> two") +
			wordItem("Middle", "l0 level3 lfo1", "Wingdings", "§", "deeper") +
			wordItem("Last", "l0 level1 lfo1", symbol, "·", "three") + normal + `After<o:p></o:p></p>`),
			"Before\n\n- one\n  - **deep** two\n    - deeper\n- three\n\nAfter\n"},
		{"Word numbers", wordDoc(wordItem("First", "l1 level1 lfo2", "Calibri", "3.", "three") +
			wordItem("Middle", "l1 level2 lfo2", "Calibri", "a.", "letter") +
			`<p class=MsoListParagraphCxSpMiddle style='margin-left:.5in;mso-add-space:auto'>more<o:p></o:p></p>` +
			wordItem("Last", "l1 level1 lfo2", "Calibri", "4)", "four")),
			"3. three\n   1. letter\n\n      more\n4. four\n"},
		{"Word headings", wordDoc(`<h1 style='mso-list:l2 level1 lfo3'><a name="_Toc1"></a><![if !supportLists]><span style='mso-list:Ignore'>1<span style='font:7.0pt "Times New Roman"'>&nbsp;&nbsp;&nbsp;
</span></span><![endif]><span style='font-weight:bold'>Intro</span><o:p></o:p></h1>
<h2><o:p>&nbsp;</o:p></h2>
` + normal + `See <a href="#_Toc1">Intro</a><o:p></o:p></p>`),
			"# 1 Intro\n\nSee Intro\n"},
		{"Word table", wordDoc(`<table class=MsoTableGrid border=1 cellspacing=0 cellpadding=0 style='border-collapse:collapse;mso-yfti-tbllook:1184'>
 <tr style='mso-yfti-irow:0;mso-yfti-firstrow:yes'>
  <td width=312 valign=top style='width:233.75pt;border:solid windowtext 1.0pt'>
  <p class=MsoNormal><b>Name<o:p></o:p></b></p>
  </td>
  <td width=312 valign=top style='width:233.75pt;text-align:right'>
  <p class=MsoNormal align=right>N<o:p></o:p></p>
  </td>
 </tr>
 <tr style='mso-yfti-irow:1;mso-yfti-lastrow:yes'>
  <td><p class=MsoNormal>a | b<o:p></o:p></p></td>
  <td>` + wordItem("First", "l0 level1 lfo1", symbol, "·", "x") + wordItem("Last", "l0 level1 lfo1", symbol, "·", "y") + `</td>
 </tr>
</table>`),
			"| **Name** | N |\n| --- | --: |\n| a \\| b | • x • y |\n"},
		{"Word comments", wordDoc(normal + `Text<span class=MsoCommentReference><span style='font-size:8.0pt'><![if !supportAnnotations]><a
class=msocomanchor id="_anchor_1" href="#_msocom_1" language=JavaScript name="_msoanchor_1">[AB1]</a><![endif]><span
style='mso-special-character:comment'>&nbsp;</span></span></span><span style='display:none;mso-hide:all'>hidden</span>. More<o:p></o:p></p>
<br clear=all style='page-break-before:always'>
` + normal + `Note<a style='mso-footnote-id:ftn1' href="#_ftn1" name="_ftnref1"><span class=MsoFootnoteReference><span
style='mso-special-character:footnote'><![if !supportFootnotes]>[1]<![endif]></span></span></a><o:p></o:p></p>
<div style='mso-element:comment-list'><hr class=msocomoff align=left size=1 width="33%">
<div style='mso-element:comment'><div id="_com_1" class=msocomtxt><p class=MsoCommentText>a comment</p></div></div></div>`),
			"Text. More\n\nNote\\[1\\]\n"},
		{"Docs text", docs + docsP + docsSpan("700", "normal", "none", "Arial,sans-serif", "Bold") + docsSpan("700", "italic", "none", "Arial,sans-serif", " both") +
			docsSpan("400", "normal", "none", "Arial,sans-serif", " plain ") + docsSpan("400", "normal", "line-through", "Arial,sans-serif", "gone") +
			docsSpan("400", "normal", "none", "Arial,sans-serif", " ") + docsSpan("400", "normal", "none", "'Courier New',monospace", "code") +
			`</p><br>` + docsP + `<a href="https://x.org" style="text-decoration:none;">` + docsSpan("400", "normal", "underline", "Arial,sans-serif", "link") + docsSpan("700", "normal", "underline", "Arial,sans-serif", "ed") + `</a></p></b><br class="Apple-interchange-newline">`,
			"**Bold _both_** plain ~~gone~~ `code`\n\n[link**ed**](https://x.org)\n"},
		{"Docs heading", docs + `<h1 dir="ltr" style="line-height:1.38;">` + docsSpan("700", "normal", "none", "Arial", "Title") + `</h1>` + docsP + plain + `Text</span></p></b>`,
			"# Title\n\nText\n"},
		{"Docs lists", docs + `<ul style="margin-top:0;margin-bottom:0;padding-inline-start:48px;">` + docsItem("1", "one") +
			`<ul style="margin-top:0;">` + docsItem("2", "two") + `<ul style="margin-top:0;">` + docsItem("3", "three") + `</ul></ul>` + docsItem("1", "four") + `</ul>` +
			`<ol style="margin-top:0;">` + docsItem("1", "first") + docsItem("1", "second") + `</ol></b>`,
			"- one\n  - two\n    - three\n- four\n\n1. first\n2. second\n"},
		{"Docs checklist", docs + `<ul style="margin-top:0;">` +
			`<li dir="ltr" role="checkbox" aria-checked="false" style="list-style-type:none;" aria-level="1"><img src="data:image/png;base64,iVBORw0KGgo=" width="17.6px" height="17.6px" alt="unchecked" aria-roledescription="checkbox" style="margin-right:3px;" />` +
			`<p dir="ltr" style="display:inline-block;" role="presentation">` + plain + `to do</span></p></li>` +
			`<li dir="ltr" role="checkbox" aria-checked="true" style="list-style-type:none;" aria-level="1"><img src="data:image/png;base64,iVBORw0KGgo=" alt="checked" aria-roledescription="checkbox" />` +
			`<p dir="ltr" role="presentation">` + docsSpan("400", "normal", "line-through", "Arial", "done") + `</p></li></ul></b>`,
			"- [ ] to do\n- [x] ~~done~~\n"},
		{"Docs table", docs + `<div dir="ltr" style="margin-left:0pt;" align="left"><table style="border:none;border-collapse:collapse;"><colgroup><col width="100" /><col width="100" /></colgroup><tbody><tr style="height:0pt"><td style="border:solid #000000 1pt;">` +
			docsP + plain + `A</span></p></td><td>` + docsP + plain + `B</span></p></td></tr><tr><td>` + docsP + plain + `1</span></p></td><td><br></td></tr></tbody></table></div></b>`,
			"| A | B |\n| --- | --- |\n| 1 |  |\n"},
		{"Docs typewriter", docs + docsP + docsSpan("400", "normal", "none", "'Courier New',monospace", "All in one font") + `</p></b>`,
			"All in one font\n"},
		{"Word Online", `<div class="OutlineElement Ltr SCXW1234 BCX8" style="margin:0px"><p class="Paragraph SCXW1234 BCX8" style="font-weight:normal"><span class="TextRun SCXW1234 BCX8" style="font-weight:bold"><span class="NormalTextRun">Bold</span></span><span class="TextRun" style="font-weight:normal"> text</span><span class="EOP SCXW1234 BCX8" data-ccp-props="{}">&nbsp;</span></p></div>` +
			onlineItem("ul", "", "1", "5", "one") + onlineItem("ul", "", "2", "5", "two") + onlineItem("ul", "", "1", "5", "three") +
			onlineItem("ol", ` start="2"`, "1", "6", "second") + onlineItem("ol", ` start="3"`, "1", "6", "third"),
			"**Bold** text\n\n- one\n  - two\n- three\n\n2. second\n3. third\n"},
		{"Browser", `<meta charset='utf-8'><p style="color: rgb(0, 0, 0); font-weight: 400;">A <code style="font-family: monospace;">x <span style="font-weight:700">y</span></code> <strong style="font-weight: 600;">b</strong><span>&nbsp;</span>c</p><pre style="white-space: pre;"><code class="language-go">a  b
c</code></pre>`,
			"A `x y` **b**\u00a0c\n\n```go\na  b\nc\n```\n"},
	} {
		t.Run(c.name, func(t *testing.T) {
			e := pasteInto(t, c.src)
			if got := e.Markdown(); got != c.want {
				t.Errorf("got  %q\nwant %q", got, c.want)
			}
		})
	}
}

// The safety rules hold for styled HTML too.
func TestRichPasteStyledSafe(t *testing.T) {
	e := pasteInto(t, docs+`<p style="x:y"><a href="javascript:alert(1)">`+plain+`bad</span></a> <a href="https://ok.org" style="color:red" onclick="x()">ok</a>`+
		`<script style="x:y">s()</script><img src="file:///C:/a.png" alt="pic" style="width:1px"><img src="data:image/png;base64,AAAA" alt="data"><iframe src="https://x"></iframe>`+
		` &lt;b onclick=x&gt;t&lt;/b&gt;</p></b>`)
	md := e.Markdown()
	for _, bad := range []string{"javascript", "s()", "file:", "data:", "iframe", "onclick=\""} {
		if strings.Contains(md, bad) {
			t.Errorf("%q kept in %q", bad, md)
		}
	}
	if !strings.Contains(md, "[ok](https://ok.org)") || !strings.Contains(e.Text(), "<b onclick=x>t</b>") {
		t.Errorf("Markdown %q", md)
	}
	// Nothing in it: the plain text goes in.
	if e := pasteInto(t, `<p class=MsoNormal><o:p>&nbsp;</o:p></p>`); e.Text() != "the plain text" {
		t.Errorf("empty HTML: %q", e.Text())
	}
}

// Styles that say nothing change nothing.
func TestRichPasteNeutralStyle(t *testing.T) {
	for _, src := range []string{
		`<h2>T <i>i</i></h2><p>a <b>b <i>c</i></b> d<br>e</p><hr><blockquote><p>q</p><ul><li>x</li></ul></blockquote>`,
		`<ul><li>a<ul><li>b</li></ul></li><li><p>c</p><p>d</p></li></ul><ol start="4"><li>e</li></ol>`,
		`<ul><li><input type="checkbox" checked> a</li><li><input type=checkbox>b</li></ul>`,
		`<table><thead><tr><th>a</th><th align=right>b</th></tr></thead><tbody><tr><td>1<br>2</td><td colspan=2><b>x</b></td></tr></tbody><caption>cap</caption></table>`,
		`<div>a<div>b</div>c</div><section><h1>d</h1>e</section>text <q>q</q>`,
		`<pre><code class="language-go">a
  b</code></pre><p><code>x  y</code> <del>z</del> <a href="https://x.org" title="t">l <img src="https://x.org/p.png" alt="p"></a></p>`,
		`<dl><dt>a</dt><dd>b</dd></dl><p>x<sup>2</sup> <u>u</u></p>`,
	} {
		md, err := markdown.FromHTML([]byte(src), nil)
		if err != nil {
			t.Fatal(err)
		}
		want := NewRichEditor(nil)
		want.SetMarkdown(string(md))
		if got := pasteInto(t, `<div style="color:red">`+src+`</div>`); got.Markdown() != want.Markdown() {
			t.Errorf("%s\ngot  %q\nwant %q", src, got.Markdown(), want.Markdown())
		}
	}
}

// A list item's mark is drawn by the list, or stays as text.
func TestRichPasteListMark(t *testing.T) {
	item := func(level, font, mark string) string {
		return wordItem("Middle", "l0 level"+level+" lfo1", font, mark, "text")
	}
	for _, c := range []struct{ marks, want string }{
		{"•", "- text"}, {"-", "- text"}, {"→", "- text"}, {"o", "- text"}, {"", "- text"},
		{"1.", "1. text"}, {"12)", "12. text"}, {"(4)", "4. text"}, {"7", "7. text"}, {"0.", "0. text"},
		{"c.", "3. text"}, {"(b)", "2. text"}, {"A", "1. text"}, {"aa.", "27. text"},
		{"i.", "1. text"}, {"iv.", "4. text"}, {"v.", "5. text"}, {"x.", "10. text"}, {"II.", "2. text"}, {"XIV.", "14. text"},
		{"Article I.", "- Article I. text"}, {"Section 1.01", "- Section 1.01 text"}, {"1.a.", `- 1\.a. text`},
		{"一、", "- 一、 text"}, {"Note:", "- Note: text"}, {"01.", `- 01\. text`}, {"2.3", `- 2\.3 text`},
		{"99999999999999999999.", `- 99999999999999999999\. text`}, {"iiii.", "87. text"},
	} {
		if got := pasteInto(t, wordDoc(item("1", "Calibri", c.marks))).Markdown(); got != c.want+"\n" {
			t.Errorf("mark %q: %q, want %q", c.marks, got, c.want)
		}
	}
	for _, c := range []struct{ name, src, want string }{
		{"symbol font", item("1", "Wingdings", "l"), "- text\n"},
		{"numbers of the items around", item("1", "Calibri", "2.") + item("2", "Calibri", "2.1.") + item("3", "Calibri", "2.1.1") + item("2", "Calibri", "2.2."),
			"2. text\n   1. text\n      1. text\n   2. text\n"},
		{"numbers of other items", item("1", "Calibri", "2.") + item("2", "Calibri", "3.1."), "2. text\n   - 3\\.1. text\n"},
		{"numerals again", item("1", "Calibri", "1.") + item("2", "Calibri", "vii.") + item("2", "Calibri", "viii.") + item("1", "Calibri", "2.") + item("2", "Calibri", "i.") + item("2", "Calibri", "ii."),
			"1. text\n\n   7. text\n   8. text\n\n2. text\n\n   1. text\n   2. text\n"},
		{"part of a lettered list", item("1", "Calibri", "v.") + item("1", "Calibri", "w."), "22. text\n23. text\n"},
		{"part of a list in numerals", item("1", "Calibri", "v.") + item("1", "Calibri", "vi."), "5. text\n6. text\n"},
		{"typewriter font", wordItem("First", "l0 level1 lfo1", "Calibri", "Article I.", `<span style='font-family:"Courier New"'>text</span>`), "- Article I. text\n"},
		{"not Word's", `<p style="mso-list:level1` + strings.Repeat(" a", 100000) + `">text</p>`, "text\n"},
		{"letters go on", item("1", "Calibri", "u.") + "<p class=MsoNormal>x</p>" + item("1", "Calibri", "v."), "21. text\n\nx\n\n22. text\n"},
		{"numerals go on", item("1", "Calibri", "xcix.") + "<p class=MsoNormal>x</p>" + item("1", "Calibri", "c."), "99. text\n\nx\n\n100. text\n"},
	} {
		if got := pasteInto(t, wordDoc(c.src)).Markdown(); got != c.want {
			t.Errorf("%s: %q, want %q", c.name, got, c.want)
		}
	}
}

// A link around many blocks is not copied without end.
func TestRichPasteLinkCopies(t *testing.T) {
	href := "https://x.org/" + strings.Repeat("a", 1<<19)
	e, r := richEditorRoot(t, "")
	r.SetClipboardData(map[string][]byte{"text/html": []byte(`<a style="x:y" href="` + href + `">` + strings.Repeat("<div>x</div>", 200))})
	e.Paste()
	richCheck(t, e)
	if n := strings.Count(e.Text(), "x"); n != 200 {
		t.Errorf("%d of 200 paragraphs", n)
	}
	links := 0
	for _, r := range e.doc.runs {
		if r.link != nil {
			links++
		}
	}
	if links == 0 || links > 4 {
		t.Errorf("%d copies of the link", links)
	}
	// The parser opens it again in each paragraph.
	e, r = richEditorRoot(t, "")
	r.SetClipboardData(map[string][]byte{"text/html": []byte(`<p style="x:y"><a href="` + href + `">` + strings.Repeat("x<p>", 100))})
	e.Paste()
	richCheck(t, e)
	if n := strings.Count(e.Text(), "x"); n != 100 {
		t.Errorf("%d of 100 paragraphs", n)
	}
	// An ordinary one keeps its link everywhere.
	e = pasteInto(t, `<a style="x:y" href="https://x.org"><div>a <b>b</b></div><div>c</div></a>`)
	if got := e.Markdown(); got != "[a **b**](https://x.org)\n\n[c](https://x.org)\n" {
		t.Errorf("link around blocks: %q", got)
	}
}

func TestRichPasteStyleDecls(t *testing.T) {
	var got []string
	styleDecls(`Color : red; font-family:"a;b:c", x; background:url(data:a;b);junk;;font-weight:700 !important; x:"open;y:z`, func(n, v string) {
		got = append(got, n+"="+v)
	})
	want := `color=red|font-family="a;b:c", x|background=url(data:a;b)|font-weight=700|x="open;y:z`
	if s := strings.Join(got, "|"); s != want {
		t.Errorf("got  %s\nwant %s", s, want)
	}
}

// TestRichPasteHostile pastes deep and long styled HTML: work and depth
// stay bounded.
func TestRichPasteHostile(t *testing.T) {
	n := 20000
	if testing.Short() {
		n = 2000
	}
	for _, src := range []string{
		strings.Repeat(`<span style="font-weight:700"><o:p>`, n) + "&nbsp;x",
		strings.Repeat(`<div style="x:y"><ul>`, n) + "<li>x",
		strings.Repeat(`<p style='mso-list:l0 level9 lfo1'>a</p><p style='mso-list:l0 level1 lfo1'>b</p>`, n/20),
		strings.Repeat(`<span style='mso-list:Ignore'>`, n) + "x",
		`<p style="x:y">` + strings.Repeat(`<b>a</b><i>b</i>`, n/4),
		strings.Repeat(`<ul><li data-aria-level=99999999999999999999>x`, n/40),
		strings.Repeat(`<p style='mso-list:l0 level`+"9"+` lfo1'><table><tr><td>`, n/10) + "x",
	} {
		e, r := richEditorRoot(t, "")
		r.SetClipboardData(map[string][]byte{"text/html": []byte(src)})
		e.Paste()
		richCheck(t, e)
		if e.Text() == "" {
			t.Errorf("%.60q pasted as nothing", src)
		}
	}
}

func FuzzRichPasteHTML(f *testing.F) {
	f.Add(wordDoc(wordItem("First", "l0 level1 lfo1", symbol, "·", "one") + wordItem("Last", "l0 level2 lfo1", symbol, "1.", "two")))
	f.Add(docs + `<ul style="x:y">` + docsItem("1", "one") + `<ul>` + docsItem("2", "two") + `</ul></ul></b>`)
	f.Add(onlineItem("ol", ` start="2"`, "2", "6", "second"))
	f.Add(`<p style="font-family:monospace">a<code>b<br></code><a href=x>c<b>d</a><img style="x:y"></p>`)
	f.Fuzz(func(t *testing.T, src string) {
		if len(src) > 1<<14 {
			return
		}
		e := NewRichEditor(nil)
		e.pasteHTML([]byte(src))
		richCheck(t, e)
		// Without what cleanPaste leaves out or adds, every letter
		// FromHTML finds is there.
		if regexp.MustCompile(`(?i)none|mso|comment|aria|href|img|<h[1-6r]`).MatchString(src) {
			return
		}
		md, err := markdown.FromHTML([]byte(src), nil)
		if err != nil {
			return
		}
		d := NewRichEditor(nil)
		d.pasteMarkdown(string(md))
		if got, want := richLetters(e.Text()), richLetters(d.Text()); got != want {
			t.Errorf("letters %q, FromHTML's %q", got, want)
		}
	})
}

// Text whose white space is kept, as code editors and web chat apps put
// it on the clipboard, keeps its line breaks and indentation.
func TestRichPasteWhiteSpace(t *testing.T) {
	const vscode = `<div style="color:#ccc;font-family: Consolas, 'Courier New', monospace;white-space: pre;">`
	const own = `<div style="font-family: 'My Font', monospace;white-space: pre;">`
	code := `<div><span style="color:#569cd6">if</span><span> x:</span></div><div><span>    y  = 1</span></div><br><div><span>    z = 2</span></div></div>`
	for _, c := range []struct{ name, html, want string }{
		{"VS Code", vscode + code, "```\nif x:\n    y  = 1\n\n    z = 2\n```\n"},
		{"font of one's own", own + code, "```\nif x:\n    y  = 1\n\n    z = 2\n```\n"},
		{"one line of code", vscode + `<div><span>a := 1</span></div></div>`, "`a := 1`\n"},
		{"lines in <pre>", `<pre>a := 1<br>b := 2</pre>`, "```\na := 1\nb := 2\n```\n"},
		{"pre-wrap", "<div style=\"white-space: pre-wrap;\">first line\n  second <b>bold\nthird</b></div>",
			"first line\\\n\u00a0\u00a0second **bold\\\nthird**\n"},
		{"pre-wrap span", "<p><span style=\"white-space:pre-wrap\">one\ntwo</span></p>", "one\\\ntwo\n"},
		{"pre-line", "<div style=\"white-space: pre-line\">one\n   two</div>", "one\\\ntwo\n"},
		{"normal again", "<div style=\"white-space:pre-wrap\"><p style=\"white-space: normal\">one\ntwo</p></div>", "one two\n"},
	} {
		if got := pasteInto(t, c.html).Markdown(); got != c.want {
			t.Errorf("%s: %q, want %q", c.name, got, c.want)
		}
	}
}

// Visual Studio Code for Windows writes the spaces of code as no-break
// ones; the code pasted has plain spaces.
func TestRichPasteCodeNoBreakSpaces(t *testing.T) {
	e := pasteInto(t, `<div style="font-family: Consolas, 'Courier New', monospace;white-space: pre;"><div><span>if&#160;x:</span></div><div><span>&#160;&#160;&#160;&#160;y</span></div></div>`)
	if got, want := e.Markdown(), "```\nif x:\n    y\n```\n"; got != want {
		t.Errorf("got %q, want %q", got, want)
	}
}
