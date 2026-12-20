package iptc_test

import (
	"fmt"

	"git.radon.win/radon/radgo/radlib/image/iptc"
)

func ExampleData_Set() {
	d := &iptc.Data{}
	d.Set(iptc.CopyrightNotice, "Copyright 2026 Jane Doe")
	d.Set(iptc.Byline, "Jane Doe", "Staff")

	// Encode produces the IIM bytes; Parse reads them back.
	r, err := iptc.Parse(d.Encode())
	if err != nil {
		panic(err)
	}
	fmt.Println(r.Text(iptc.CopyrightNotice))
	fmt.Println(r.Texts(iptc.Byline))
	// Output:
	// Copyright 2026 Jane Doe
	// [Jane Doe Staff]
}
