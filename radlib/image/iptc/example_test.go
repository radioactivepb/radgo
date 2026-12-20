package iptc_test

import (
	"fmt"

	"git.radon.win/radon/radgo/radlib/image/iptc"
)

func Example() {
	d := &iptc.Data{}
	d.Set(iptc.ObjectName, "Harbor at dusk")
	d.Set(iptc.Keywords, "harbor", "boats")
	d.Set(iptc.Byline, "Jane Doe")

	// The APP13 payload to write into a JPEG (old is nil: no existing one).
	app13, _ := iptc.ToPhotoshop(nil, d.Encode())

	// Reading it back.
	iim, _ := iptc.FromPhotoshop(app13)
	r, _ := iptc.Parse(iim)
	fmt.Println(r.Text(iptc.ObjectName), r.Texts(iptc.Keywords), r.Text(iptc.Byline))
	// Output:
	// Harbor at dusk [harbor boats] Jane Doe
}
