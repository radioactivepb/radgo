package meta_test

import (
	"bytes"
	"fmt"
	"os"

	"git.radon.win/radon/radlib-go/v2/image/meta"
	"git.radon.win/radon/radlib-go/v2/image/xmp"
)

func ExampleRead() {
	f, err := os.Open("testdata/full.jpg")
	if err != nil {
		panic(err)
	}
	defer f.Close()
	m, err := meta.Read(f)
	if err != nil {
		panic(err)
	}
	s := m.Summary()
	fmt.Println(s.Title, s.Keywords, s.Rating)
	fmt.Println(s.Make, s.Model, s.Taken.Format("2006-01-02 15:04 -07:00"))
	fmt.Printf("%.4f %.4f\n", s.Latitude, s.Longitude)
	// Output:
	// Lift bridge [bridge Duluth] 4
	// Canon EOS R6 2026-07-04 20:15 -05:00
	// 46.7867 -92.1005
}

func ExampleStrip() {
	in, _ := os.ReadFile("testdata/full.jpg")
	var out bytes.Buffer
	if err := meta.Strip(&out, bytes.NewReader(in)); err != nil {
		panic(err)
	}
	m, _ := meta.ReadBytes(out.Bytes())
	s := m.Summary()
	fmt.Println(s.HasGPS, s.Make == "", s.Orientation)
	// Output:
	// false true 6
}

func ExampleRewrite() {
	in, _ := os.ReadFile("testdata/full.png")
	m, _ := meta.ReadBytes(in)
	p, _ := m.ParseXMP()
	p.Set(xmp.NsDC, "title", xmp.LangAltValue("Aerial lift bridge"))

	var out bytes.Buffer
	if err := meta.Rewrite(&out, bytes.NewReader(in), meta.Edit{XMP: p.Marshal()}); err != nil {
		panic(err)
	}
	m, _ = meta.ReadBytes(out.Bytes())
	fmt.Println(m.Summary().Title)
	// Output:
	// Aerial lift bridge
}
