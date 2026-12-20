package mimesniff_test

import (
	"fmt"

	"git.radon.win/radon/radgo/radlib/net/mimesniff"
)

// Sniff follows the MIME Sniffing Standard, as browsers do.
func Example() {
	png := []byte("\x89PNG\r\n\x1a\n\x00\x00\x00\x0dIHDR")
	fmt.Println(mimesniff.Sniff(png, "", mimesniff.Options{}))
	fmt.Println(mimesniff.Sniff([]byte("<!DOCTYPE html><p>hi"), "", mimesniff.Options{}))
	fmt.Println(mimesniff.Sniff([]byte("plain words"), "text/plain", mimesniff.Options{}))

	m, _ := mimesniff.ParseMIMEType(`Text/HTML; Charset="utf-8"`)
	cs, _ := m.Param("charset")
	fmt.Println(m.Essence(), cs, m.IsHTML(), m)
	// Output:
	// image/png
	// text/html
	// text/plain
	// text/html utf-8 true text/html;charset=utf-8
}
