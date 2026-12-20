package qr_test

import (
	"bytes"
	"fmt"
	"image/png"
	"log"

	"git.radon.win/radon/radgo/radlib/image/qr"
)

func Example() {
	c, err := qr.Encode("https://example.com", qr.M)
	if err != nil {
		log.Fatal(err)
	}
	var buf bytes.Buffer
	if err := png.Encode(&buf, c.Image(4)); err != nil { // 4 px per module
		log.Fatal(err)
	}

	img, _ := png.Decode(&buf)
	r, err := qr.Decode(img)
	if err != nil {
		log.Fatal(err)
	}
	fmt.Println(r.Text, r.Version, r.Level)
	// Output: https://example.com 2 Q
}

func ExampleEncoder() {
	e := qr.Encoder{Level: qr.H, MinVersion: 5, KeepLevel: true}
	c, err := e.Encode([]byte("WIFI:T:WPA;S:home;P:secret;;"))
	if err != nil {
		log.Fatal(err)
	}
	fmt.Println(c.Version, c.Level, c.Size)
	// Output: 5 H 37
}

func ExampleCode_String() {
	c, _ := qr.Encode("hi", qr.L)
	s := c.String() // print to a terminal
	fmt.Println(len(s) > 0, c.Size)
	// Output: true 21
}

func ExampleCode_SVG() {
	c, _ := qr.Encode("12345", qr.L)
	svg := c.SVG()
	fmt.Println(svg[:60])
	// Output: <svg xmlns="http://www.w3.org/2000/svg" viewBox="0 0 29 29"
}

func ExampleDecodeGrid() {
	// Modules located by some other means, here a known symbol.
	c, _ := qr.Encode("grid", qr.Q)
	r, err := qr.DecodeGrid(c.Size, c.Black)
	if err != nil {
		log.Fatal(err)
	}
	fmt.Println(r.Text)
	// Output: grid
}
