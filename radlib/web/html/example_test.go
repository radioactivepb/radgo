package html_test

import (
	"fmt"
	"strings"

	"git.radon.win/radon/radlib-go/v2/web/html"
)

func ExampleParseString() {
	doc := html.ParseString(`<title>Demo</title><ul><li>one<li>two</ul>`)
	// Find every li element and print its text.
	doc.Descendants(func(n *html.Node) bool {
		if n.IsHTML("li") {
			fmt.Println(n.Text())
		}
		return true
	})
	// Output:
	// one
	// two
}

func ExampleParse() {
	// Bytes are decoded with the encoding sniffing algorithm: here the
	// <meta> declares windows-1252, so byte 0xE9 is "é".
	src := "<meta charset=windows-1252><p>caf\xe9"
	doc, err := html.Parse(strings.NewReader(src))
	if err != nil {
		panic(err)
	}
	fmt.Println(html.InnerHTML(doc.FirstChild.LastChild))
	// Output: <p>café</p>
}

func ExampleParseFragment() {
	ctx := &html.Node{Type: html.ElementNode, Data: "tbody", Namespace: html.HTMLNS}
	for _, n := range html.ParseFragment("<tr><td>a<td>b", ctx) {
		fmt.Println(html.OuterHTML(n))
	}
	// Output: <tr><td>a</td><td>b</td></tr>
}

func ExampleTokenizer() {
	z := html.NewTokenizerString(`<a href="/x">link</a><!-- note -->`)
	for {
		tok := z.Next()
		if tok.Type == html.EOFToken {
			break
		}
		fmt.Printf("%s %q\n", tok.Type, tok.Data)
	}
	// Output:
	// StartTag "a"
	// Text "link"
	// EndTag "a"
	// Comment " note "
}

func ExampleNode_Find() {
	doc := html.ParseString("<p>one</p><p class=x>two</p><p class=x>three</p>")
	p := doc.Find(func(n *html.Node) bool {
		v, _ := n.Attrib("class")
		return n.IsHTML("p") && v == "x"
	})
	fmt.Println(p.Text())
	// Output: two
}

func ExampleNode_All() {
	doc := html.ParseString("<ul><li>a<li>b<li>c</ul>")
	for n := range doc.All() {
		if n.IsHTML("li") {
			fmt.Println(n.Text())
			if n.Text() == "b" {
				break
			}
		}
	}
	// Output:
	// a
	// b
}
