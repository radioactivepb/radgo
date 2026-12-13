//go:build !windows

// The examples show Unix paths; on Windows the same calls give drive-letter
// paths (see TestWindowsMapping).

package urilist_test

import (
	"fmt"

	"git.radon.win/radon/radlib-go/v2/encoding/urilist"
)

func Example() {
	drop := []byte("# dropped from a file manager\r\nfile:///home/me/My%20Doc.pdf\r\nhttps://example.com/\r\n")
	uris, err := urilist.Parse(drop, nil)
	if err != nil {
		fmt.Println(err)
		return
	}
	for _, u := range uris {
		if p, err := urilist.FilePath(u); err == nil {
			fmt.Println("file:", p)
		} else {
			fmt.Println("link:", u)
		}
	}
	// Output:
	// file: /home/me/My Doc.pdf
	// link: https://example.com/
}

func ExampleFiles() {
	f := urilist.Files{Paths: []string{"/home/me/report.pdf"}, Cut: true}
	gnome, _ := f.GNOME()
	fmt.Printf("%s: %q\n", urilist.MIMEGNOME, gnome)
	fmt.Printf("%s: %q\n", urilist.MIMEKDECut, f.KDECut())

	back, _ := urilist.ParseClipboard(nil, gnome, nil, nil)
	fmt.Println(back.Paths, back.Cut)
	// Output:
	// x-special/gnome-copied-files: "cut\nfile:///home/me/report.pdf"
	// application/x-kde-cutselection: "1"
	// [/home/me/report.pdf] true
}
