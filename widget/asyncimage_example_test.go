package widget_test

import (
	"context"
	"fmt"
	"image"
	"image/png"
	"io"
	"log"
	"net/http"
	"os"
	"path/filepath"

	"git.radon.win/radon/radui-go/v2/widget"
)

// A list of thumbnails: each row is an AsyncImage, recycled as the list
// scrolls. A row loads only once it is painted, and a row scrolled out
// of view cancels its load; the pictures, downsampled to 48×48, stay
// in the shared cache for when the rows come back.
func ExampleAsyncImage() {
	paths := []string{"/photos/1.jpg", "/photos/2.jpg", "/photos/3.jpg"}
	list := widget.NewList(len(paths), nil)
	list.RowHeight = 56
	list.Row = func(i int, reuse widget.Widget) widget.Widget {
		im, _ := reuse.(*widget.AsyncImage)
		if im == nil {
			im = widget.NewAsyncImage(nil)
			im.Fit = widget.FitCover
			im.MinW, im.MaxW, im.MinH, im.MaxH = 48, 48, 48, 48
		}
		im.SetSource(paths[i])
		return im
	}
	_ = list
}

// An ImageCache can be used without widgets: Load returns the picture
// downsampled to cover the size asked for, in device pixels, keeping
// its aspect.
func ExampleImageCache() {
	dir, err := os.MkdirTemp("", "imagecache")
	if err != nil {
		log.Fatal(err)
	}
	defer os.RemoveAll(dir)
	path := filepath.Join(dir, "wide.png")
	f, err := os.Create(path)
	if err != nil {
		log.Fatal(err)
	}
	png.Encode(f, image.NewGray(image.Rect(0, 0, 800, 400)))
	f.Close()

	cache := widget.NewImageCache(nil)
	thumb, err := cache.Load(context.Background(), path, 64, 64)
	if err != nil {
		log.Fatal(err)
	}
	fmt.Printf("%dx%d, %d bytes cached\n", thumb.W, thumb.H, cache.Bytes())
	// Output: 128x64, 32768 bytes cached
}

// An ImageCache that fetches http and https URLs, for chat avatars,
// shared by the app's AsyncImages and a DocView's pictures.
func ExampleImageCache_http() {
	cache := widget.NewImageCache(&widget.ImageCacheOptions{
		Open: func(ctx context.Context, src any) (io.ReadCloser, error) {
			u, ok := src.(string)
			if !ok {
				return nil, widget.ErrImageSource
			}
			req, err := http.NewRequestWithContext(ctx, http.MethodGet, u, nil)
			if err != nil {
				return nil, err
			}
			resp, err := http.DefaultClient.Do(req)
			if err != nil {
				return nil, err
			}
			if resp.StatusCode != http.StatusOK {
				resp.Body.Close()
				return nil, fmt.Errorf("%s: %s", u, resp.Status)
			}
			return resp.Body, nil
		},
	})
	avatar := widget.NewAsyncImage("https://example.com/avatar.png")
	avatar.Cache = cache
	avatar.Label = "Avatar"
	view := widget.NewDocView()
	view.LoadImageAsync = cache.LoadAsync
	_, _ = avatar, view
}
