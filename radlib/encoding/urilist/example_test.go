//go:build !windows

// The examples show Unix paths; on Windows the same calls give drive-letter
// paths (see TestWindowsMapping).

package urilist_test

import (
	"errors"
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

func ExampleFilePathWith() {
	// URIs from a drop are untrusted: LocalOnly refuses a host that
	// names a server (a UNC path on Windows).
	for _, u := range []string{"file:///home/me/a%20b.txt", "file://server/share/x"} {
		p, err := urilist.FilePathWith(u, &urilist.PathOptions{LocalOnly: true})
		fmt.Printf("%q refused=%v\n", p, errors.Is(err, urilist.ErrNotFile))
	}
	// Output:
	// "/home/me/a b.txt" refused=false
	// "" refused=true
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
