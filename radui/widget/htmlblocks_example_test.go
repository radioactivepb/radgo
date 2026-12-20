package widget_test

import (
	"context"
	"errors"
	"fmt"
	"image"
	"net/url"

	"git.radon.win/radon/radgo/radlib/web/html"
	"git.radon.win/radon/radgo/radui/widget"
)

// HTMLBlocks shows a feed item's HTML; pictures load in the background
// and appear when they arrive.
func ExampleHTMLBlocks() {
	base, _ := url.Parse("https://example.com/posts/1")
	doc := html.ParseString(`<h2>News</h2><p>Read <a href="/more">more</a>.</p><img src="pic.jpg" alt="A picture">`)
	view := widget.NewDocView()
	view.OnLink = func(target any) { fmt.Println("open", target) }
	view.LoadImageAsync = func(ctx context.Context, src any, done func(image.Image)) {
		go func() {
			// Fetch src (a string) here with ctx, which is cancelled if
			// the block goes away first (http.NewRequestWithContext),
			// then hand over the picture, or nil to keep the
			// alternative text.
			done(nil)
		}()
	}
	blocks, err := widget.HTMLBlocks(doc, &widget.HTMLOptions{Base: base})
	if errors.Is(err, widget.ErrTooLarge) {
		// The blocks so far are still shown; say the article was cut short.
		blocks = append(blocks, widget.Block{Kind: widget.BlockParagraph,
			Spans: []widget.Span{{Text: "(Article cut short.)", Muted: true}}})
	}
	view.SetBlocks(blocks)
	for _, b := range view.Blocks() {
		if b.Kind == widget.BlockImage {
			fmt.Println("image", b.Image)
		}
	}
	// Output: image https://example.com/posts/pic.jpg
}
