package markdown_test

import (
	"errors"
	"fmt"
	"os"
	"strings"

	"git.radon.win/radon/radgo/radlib/doc/markdown"
)

func ExampleToHTML() {
	src := []byte("# Hello\n\nSome *emphasis* and ~~strike~~.\n\n- [x] done\n- [ ] todo\n")
	os.Stdout.Write(markdown.ToHTML(src, nil))
	// Output:
	// <h1>Hello</h1>
	// <p>Some <em>emphasis</em> and <del>strike</del>.</p>
	// <ul>
	// <li><input type="checkbox" checked="" disabled="" /> done</li>
	// <li><input type="checkbox" disabled="" /> todo</li>
	// </ul>
}

func ExampleToHTML_commonMark() {
	// Plain CommonMark has no strikethrough or bare-URL autolinks.
	src := []byte("~~no~~ www.example.com\n")
	os.Stdout.Write(markdown.ToHTML(src, &markdown.CommonMark))
	// Output:
	// <p>~~no~~ www.example.com</p>
}

func ExampleOptions_safe() {
	// SafeHTML drops raw HTML and dangerous links in untrusted input.
	opt := markdown.GFM
	opt.SafeHTML = true
	src := []byte("<script>alert(1)</script>\n\n[click](javascript:alert(1))\n")
	os.Stdout.Write(markdown.ToHTML(src, &opt))
	// Output:
	// <!-- raw HTML omitted -->
	// <p><a href="">click</a></p>
}

func ExampleParse() {
	src := "# Title\n\nSee [the docs](https://example.com) for **more**.\n"
	doc := markdown.Parse([]byte(src), nil)
	doc.Walk(func(n *markdown.Node, entering bool) bool {
		if entering {
			fmt.Printf("%-9s %q\n", n.Kind, src[n.Start:n.End])
		}
		return true
	})
	// Output:
	// document  "# Title\n\nSee [the docs](https://example.com) for **more**.\n"
	// heading   "# Title"
	// text      "Title"
	// paragraph "See [the docs](https://example.com) for **more**."
	// text      "See "
	// link      "[the docs](https://example.com)"
	// text      "the docs"
	// text      " for "
	// strong    "**more**"
	// text      "more"
	// text      "."
}

func ExampleNode_Walk() {
	// Collect the outline of a document.
	src := []byte("# Intro\n\ntext\n\n## Setup\n\n## Usage\n")
	doc := markdown.Parse(src, nil)
	doc.Walk(func(n *markdown.Node, entering bool) bool {
		if entering && n.Kind == markdown.Heading {
			fmt.Printf("%s%s (line %d)\n", strings.Repeat("  ", n.Level-1), n.Text(), n.Line)
			return false // skip the heading's children
		}
		return true
	})
	// Output:
	// Intro (line 1)
	//   Setup (line 5)
	//   Usage (line 7)
}

func ExampleRenderHTML() {
	// Change the tree before rendering: make every link open in a
	// tracked redirect.
	doc := markdown.Parse([]byte("Go to <https://example.com>.\n"), nil)
	doc.Walk(func(n *markdown.Node, entering bool) bool {
		if entering && n.Kind == markdown.Link {
			n.Destination = "/out?u=" + n.Destination
		}
		return true
	})
	markdown.RenderHTML(os.Stdout, doc, nil)
	// Output:
	// <p>Go to <a href="/out?u=https://example.com">https://example.com</a>.</p>
}

func ExampleParseErr() {
	// ParseErr tells a caller that a limit cut the document; the tree
	// is still safe to render.
	opt := markdown.GFM
	opt.MaxNodes = 8
	doc, err := markdown.ParseErr([]byte("*a* **b** [c](d) e\n"), &opt)
	if errors.Is(err, markdown.ErrTooLarge) {
		fmt.Println("shown in part:", err)
	}
	markdown.RenderHTML(os.Stdout, doc, &opt)
	// Output:
	// shown in part: markdown: document too large: more than 8 nodes (Options.MaxNodes)
	// <p><em>a</em> **b** [c](d) e</p>
}

func ExampleFromHTML() {
	clip := []byte(`<h2>Notes</h2><p>Some <b>bold</b> text, a <a href="https://example.com">link</a>
and 2*3 = 6.</p><ul><li>one</li><li>two</li></ul>`)
	md, err := markdown.FromHTML(clip, nil)
	if err != nil {
		fmt.Println(err)
		return
	}
	os.Stdout.Write(md)
	// Output:
	// ## Notes
	//
	// Some **bold** text, a [link](https://example.com) and 2\*3 = 6.
	//
	// - one
	// - two
}

func ExampleFromHTMLOptions() {
	// KeepUnknown keeps tags Markdown has no syntax for; CommonMark
	// output writes <del> text without strikethrough.
	opt := &markdown.FromHTMLOptions{Syntax: &markdown.CommonMark, KeepUnknown: true}
	md, _ := markdown.FromHTML([]byte(`<p>H<sub>2</sub>O is <del>not</del> water</p>`), opt)
	os.Stdout.Write(md)
	// Output:
	// H<sub>2</sub>O is <del>not</del> water
}

func ExampleRenderMarkdown() {
	// Build or change a tree, then write it back as Markdown.
	doc := markdown.Parse([]byte("Title\n=====\n\n* one\n* two\n\n[link][r]\n\n[r]: https://example.com\n"), nil)
	item := doc.FirstChild.Next.FirstChild
	item.FirstChild.FirstChild.Literal = "first"
	if err := markdown.RenderMarkdown(os.Stdout, doc, nil); err != nil {
		fmt.Println(err)
	}
	// Output:
	// # Title
	//
	// * first
	// * two
	//
	// [link](https://example.com)
}
