package widget_test

import (
	"context"
	"errors"
	"fmt"
	"image"
	"image/png"
	"io"
	"log"
	"net"
	"net/http"
	"net/http/httptest"
	"net/url"
	"os"
	"time"

	"git.radon.win/radon/radgo/radlib/net/retry"
	"git.radon.win/radon/radgo/radui/widget"
)

// Cover art from a server: Open sends the app's own User-Agent and says
// which failures may pass, and the downloads are kept on disk under the
// address without its signature, so that the next start fetches nothing.
func ExampleImageCache_disk() {
	var requests int
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		requests++
		fmt.Printf("server: %s from %s\n", r.URL.Path, r.UserAgent())
		png.Encode(w, image.NewGray(image.Rect(0, 0, 300, 300)))
	}))
	defer server.Close()

	// An app would use a folder under os.UserCacheDir.
	dir, err := os.MkdirTemp("", "covers")
	if err != nil {
		log.Fatal(err)
	}
	defer os.RemoveAll(dir)

	options := &widget.ImageCacheOptions{
		Open: func(ctx context.Context, src any) (io.ReadCloser, error) {
			address, ok := src.(string)
			if !ok {
				return nil, widget.ErrImageSource
			}
			req, err := http.NewRequestWithContext(ctx, http.MethodGet, address, nil)
			if err != nil {
				return nil, err
			}
			req.Header.Set("User-Agent", "ExamplePlayer/1.0")
			resp, err := http.DefaultClient.Do(req)
			if err != nil {
				return nil, err
			}
			if resp.StatusCode == http.StatusOK {
				return resp.Body, nil
			}
			resp.Body.Close()
			if err := retry.ResponseError(resp); err != nil {
				return nil, err // 429, 503 and the like
			}
			return nil, fmt.Errorf("cover: %s", resp.Status)
		},
		Temporary: func(err error) bool {
			var status *retry.StatusError
			var network *net.OpError
			return errors.As(err, &status) || errors.As(err, &network) ||
				errors.Is(err, io.ErrUnexpectedEOF)
		},
		MaxLoads:   6,
		MaxQueued:  120,
		FailedRest: time.Minute,
		DiskDir:    dir,
		DiskKey: func(src any) string {
			u, err := url.Parse(src.(string))
			if err != nil {
				return ""
			}
			u.RawQuery = "" // the signature changes each time
			return u.String()
		},
	}

	// Two caches stand for two runs of the app.
	for _, signature := range []string{"?sig=monday", "?sig=tuesday"} {
		cache := widget.NewImageCache(options)
		cover, err := cache.Load(context.Background(), server.URL+"/cover.png"+signature, 64, 64)
		if err != nil {
			log.Fatal(err)
		}
		fmt.Printf("%dx%d\n", cover.W, cover.H)
	}
	fmt.Println("requests:", requests)
	// Output:
	// server: /cover.png from ExamplePlayer/1.0
	// 64x64
	// 64x64
	// requests: 1
}
