package cascade_test

import (
	"fmt"

	"git.radon.win/radon/radlib-go/v2/web/css"
	"git.radon.win/radon/radlib-go/v2/web/css/cascade"
	"git.radon.win/radon/radlib-go/v2/web/css/selector"
	"git.radon.win/radon/radlib-go/v2/web/html"
)

func Example() {
	doc := html.ParseString(`<!DOCTYPE html>
<style>
@layer base, theme;
@layer theme { p { color: navy } }
@layer base { p { color: gray; margin-inline-start: var(--indent, 0) } }
article { --indent: 2em; direction: rtl }
</style>
<article><p style="font-style: italic">Hello</p></article>`)

	c := cascade.New(nil)
	c.Add(cascade.DocumentSheets(doc, "", nil)...)
	styles := c.StyleDocument(doc)

	doc.Descendants(func(n *html.Node) bool {
		if n.Data == "p" {
			s := styles[n]
			fmt.Println("color:", css.Serialize(s.Value("color")))
			fmt.Println("margin-right:", css.Serialize(s.Value("margin-right")))
			fmt.Println("font-style:", css.Serialize(s.Value("font-style")))
			fmt.Println("direction:", css.Serialize(s.Value("direction")))
		}
		return true
	})
	// Output:
	// color: navy
	// margin-right: 2em
	// font-style: italic
	// direction: rtl
}

// Styles can be computed for any tree that implements
// selector.Element; here, a document is styled element by element,
// parents first.
func ExampleCascade_Style() {
	doc := html.ParseString(`<ul><li class=done>Write</li><li>Test</li></ul>`)
	c := cascade.New(nil)
	c.Add(cascade.NewSheet(`ul { color: black } li.done { color: gray; text-decoration: line-through }`, cascade.Author))

	ul := doc.FirstChild.LastChild.FirstChild // html > body > ul
	ulStyle := c.Style(selector.HTML(ul), cascade.Options{})
	for li := ul.FirstChild; li != nil; li = li.NextSibling {
		s := c.Style(selector.HTML(li), cascade.Options{Parent: ulStyle})
		fmt.Println(css.Serialize(s.Value("color")), css.Serialize(s.Value("text-decoration-line")))
	}
	// Output:
	// gray line-through
	// black none
}

// A ComputeFunc turns specified values into computed ones; here it
// resolves em font sizes against the parent's.
func ExampleComputeFunc() {
	c := cascade.New(nil)
	c.Compute = func(s *cascade.Style, name string, v []css.Value) []css.Value {
		if name != "font-size" {
			return v
		}
		parent := 16.0
		if p := s.Parent(); p != nil {
			parent = p.Value("font-size")[0].Num
		}
		switch {
		case len(v) == 1 && v[0].Type == css.Dimension && v[0].Unit == "em":
			return css.ParseComponentValues(css.FormatNumber(v[0].Num*parent) + "px")
		case len(v) == 1 && v[0].Type == css.Dimension && v[0].Unit == "px":
			return v
		}
		return css.ParseComponentValues("16px") // medium and the rest
	}
	c.Add(cascade.NewSheet(`h1 { font-size: 2em } small { font-size: .5em }`, cascade.Author))
	doc := html.ParseString(`<h1>Title <small>note</small></h1>`)
	styles := c.StyleDocument(doc)
	doc.Descendants(func(n *html.Node) bool {
		if n.Type == html.ElementNode {
			fmt.Println(n.Data, css.Serialize(styles[n].Value("font-size")))
		}
		return true
	})
	// Output:
	// html 16px
	// head 16px
	// body 16px
	// h1 32px
	// small 16px
}

// Declarations shows which rules set a property, winner first.
func ExampleStyle_Declarations() {
	c := cascade.New(nil)
	c.Add(cascade.NewSheet(`p { color: black }`, cascade.UserAgent))
	c.Add(cascade.NewSheet(`@layer reset { p { color: gray } } .note { color: teal } #n { color: red }`, cascade.Author))
	doc := html.ParseString(`<p id=n class=note style="color: blue !important">`)
	for _, s := range c.StyleDocument(doc) {
		if s.Element().LocalName() != "p" {
			continue
		}
		for _, d := range s.Declarations("color") {
			where := d.Source.String()
			if d.Selector != nil {
				where = d.Selector.String()
			}
			if d.Layer != "" {
				where += " in layer " + d.Layer
			}
			fmt.Printf("%-8s %-6s %s\n", d.Origin, css.Serialize(d.Value), where)
		}
	}
	// Output:
	// author   blue   inline
	// author   red    #n
	// author   teal   .note
	// author   gray   p in layer reset
	// user-agent black  p
}

// Custom properties can be registered with a syntax, as with
// CSS.registerProperty(); invalid values then fall back to the initial
// value instead of making properties that use them invalid.
func ExampleCascade_RegisterProperty() {
	c := cascade.New(nil)
	err := c.RegisterProperty(cascade.Registration{
		Name: "--accent", Syntax: "<color>", Inherits: true,
		Initial: css.ParseComponentValues("rebeccapurple"),
	})
	if err != nil {
		panic(err)
	}
	c.Add(cascade.NewSheet(`.a { --accent: 12px } .b { --accent: orange } p { color: var(--accent) }`, cascade.Author))
	doc := html.ParseString(`<p class=a></p><p class=b></p>`)
	styles := c.StyleDocument(doc)
	doc.Descendants(func(n *html.Node) bool {
		if n.Data == "p" {
			fmt.Println(css.Serialize(styles[n].Value("color")))
		}
		return true
	})
	// Output:
	// rebeccapurple
	// orange
}

// UserAgentSheets supplies the HTML Standard's default styles, so that
// HTML elements get their usual display, margins and fonts.
func ExampleUserAgentSheets() {
	doc := html.ParseString(`<!DOCTYPE html><h1>Title</h1><p align=right>Text <b>bold</b></p>`)
	c := cascade.New(nil)
	c.Add(cascade.UserAgentSheets(doc.Mode == html.Quirks)...)
	c.Add(cascade.DocumentSheets(doc, "", nil)...)
	styles := c.StyleDocument(doc)
	doc.Descendants(func(n *html.Node) bool {
		switch n.Data {
		case "h1", "p", "b":
			s := styles[n]
			fmt.Println(n.Data, css.Serialize(s.Value("display")), css.Serialize(s.Value("font-weight")),
				css.Serialize(s.Value("margin-top")), css.Serialize(s.Value("text-align")))
		}
		return true
	})
	// Output:
	// h1 block bold 0.67em start
	// p block normal 1em right
	// b inline bolder 0 right
}
