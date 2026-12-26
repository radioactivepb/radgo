package thumbnail_test

import (
	"context"
	"errors"
	"fmt"
	"image"
	"log"
	"os"
	"time"

	"git.radon.win/radon/radgo/radlib/sys/thumbnail"
)

// A file manager shows a thumbnail for each picture, from the shared
// cache when another program already made it.
func ExampleCache_Thumbnail() {
	c, err := thumbnail.New(&thumbnail.Options{App: "myfiles-1.0"})
	if err != nil {
		log.Fatal(err)
	}
	img, err := c.Thumbnail(context.Background(), "/home/me/Pictures/cat.jpg", thumbnail.Normal)
	if err != nil && !errors.Is(err, thumbnail.ErrFailed) {
		log.Print(err)
	}
	if img != nil { // also when only saving it in the cache failed
		_ = img // draw it
	} else {
		// Not an image this program can read: show a generic icon.
	}
}

// A program with its own decoder (a video player taking a frame, a music
// player with cover art) saves the thumbnail and finds it again.
func ExampleCache_Save() {
	dir, err := os.MkdirTemp("", "thumbs")
	if err != nil {
		log.Fatal(err)
	}
	defer os.RemoveAll(dir)
	c, err := thumbnail.New(&thumbnail.Options{Dir: dir, App: "myplayer-2.1"})
	if err != nil {
		log.Fatal(err)
	}
	src := thumbnail.Source{
		URI:   "file:///home/me/Music/album/song.flac",
		MTime: time.Date(2026, 12, 1, 10, 0, 0, 0, time.UTC),
		Size:  31_457_280,
	}
	cover := image.NewRGBA(image.Rect(0, 0, 600, 600))
	if err := c.Save(src, thumbnail.Large, cover); err != nil {
		log.Fatal(err)
	}
	img, err := c.Load(src, thumbnail.Large)
	fmt.Println(img.Bounds().Size(), err)

	// After the file changes the thumbnail is out of date.
	src.MTime = src.MTime.Add(time.Minute)
	_, err = c.Load(src, thumbnail.Large)
	fmt.Println(errors.Is(err, thumbnail.ErrNotFound))
	// Output:
	// (256,256) <nil>
	// true
}

func ExampleName() {
	fmt.Println(thumbnail.Name("file:///home/jens/photos/me.png"))
	// Output: c6ee772d9e49320e97ec29a7eb5b1697.png
}
