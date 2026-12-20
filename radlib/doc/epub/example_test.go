package epub_test

import (
	"bytes"
	"fmt"
	"log"

	"git.radon.win/radon/radgo/radlib/doc/epub"
)

func Example() {
	var buf bytes.Buffer
	w := epub.NewWriter(&buf, &epub.Metadata{Title: "Field Notes", Authors: []string{"R. Dog"}})
	w.AddChapter("Morning", "<h1>Morning</h1><p>Fog over the bay.</p>")
	w.AddMarkdown([]byte("# Evening\n\nClear *skies*."))
	if err := w.Close(); err != nil {
		log.Fatal(err)
	}

	b, err := epub.Open(bytes.NewReader(buf.Bytes()), int64(buf.Len()), nil)
	if err != nil {
		log.Fatal(err)
	}
	fmt.Println(b.Title, "by", b.Authors[0])
	for _, e := range b.TOC {
		fmt.Println("-", e.Title, e.Path)
	}
	text, _ := b.Text()
	fmt.Print(text)
	// Output:
	// Field Notes by R. Dog
	// - Morning EPUB/ch001.xhtml
	// - Evening EPUB/ch002.xhtml
	// Morning
	// Fog over the bay.
	//
	// Evening
	// Clear skies.
}

func ExampleOpenFile() {
	b, err := epub.OpenFile("testdata/pandoc-epub2.epub", nil)
	if err != nil {
		log.Fatal(err)
	}
	defer b.Close()
	fmt.Println(b.Version, b.Title, len(b.Spine))
	// Output: 2.0 Test Book 3
}
