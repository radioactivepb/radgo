package vcard_test

import (
	"fmt"
	"io"
	"log"
	"strings"

	"git.radon.win/radon/radgo/radlib/encoding/vcard"
)

// Read a phonebook as a phone sends it over Bluetooth PBAP (vCard 2.1).
func ExampleDecoder() {
	const phonebook = "BEGIN:VCARD\r\nVERSION:2.1\r\n" +
		"N;CHARSET=UTF-8;ENCODING=QUOTED-PRINTABLE:M=C3=BCller;J=C3=BCrgen;;;\r\n" +
		"TEL;CELL:+49 30 1234567\r\nTEL;HOME;VOICE:030 7654321\r\nEND:VCARD\r\n"
	dec := vcard.NewDecoder(strings.NewReader(phonebook), nil)
	for {
		c, err := dec.Decode()
		if err == io.EOF {
			break
		}
		if err != nil {
			log.Print(err) // a malformed card; carry on with the next
			continue
		}
		fmt.Println(c.FormattedName())
		for _, tel := range c.All("TEL") {
			fmt.Println(" ", tel.Text(), tel.Types())
		}
	}
	// Output:
	// Jürgen Müller
	//   +49 30 1234567 [cell]
	//   030 7654321 [home voice]
}

// Write a vCard 4.0 contact.
func ExampleCard_WriteTo() {
	c := vcard.New("4.0")
	c.AddText("FN", "Ada Lovelace")
	c.Add(&vcard.Property{Name: "N", Value: vcard.JoinComponents("Lovelace", "Ada", "", "", "")})
	c.Add(&vcard.Property{Name: "TEL", Params: vcard.Params{"TYPE": {"cell"}}, Value: "+44 20 7946 0000"})
	c.AddText("NOTE", "Wrote the first program; see notes, 1843")
	var b strings.Builder
	if _, err := c.WriteTo(&b); err != nil {
		log.Fatal(err)
	}
	fmt.Print(strings.ReplaceAll(b.String(), "\r\n", "\n")) // CRLF line endings

	// Output:
	// BEGIN:VCARD
	// VERSION:4.0
	// FN:Ada Lovelace
	// N:Lovelace;Ada;;;
	// TEL;TYPE=cell:+44 20 7946 0000
	// NOTE:Wrote the first program\; see notes\, 1843
	// END:VCARD
}

// Structured and grouped properties from an iPhone Contacts export.
func ExampleParse() {
	cards, err := vcard.Parse([]byte("BEGIN:VCARD\nVERSION:3.0\nN:Lovelace;Ada;;;\n"+
		"ADR;TYPE=home:;;12 St James's Sq;London;;SW1Y 4JH;UK\n"+
		"item1.TEL:+44 20 7946 0000\nitem1.X-ABLabel:Office\nEND:VCARD\n"), nil)
	if err != nil {
		log.Fatal(err)
	}
	c := cards[0]
	adr := c.Get("ADR").Components()
	fmt.Println(c.FormattedName(), "|", adr[2], "|", adr[3])
	tel := c.Get("TEL")
	for _, p := range c.Properties {
		if p.Group == tel.Group && p.Name == "X-ABLABEL" {
			fmt.Println(p.Text()+":", tel.Text())
		}
	}
	// Output:
	// Ada Lovelace | 12 St James's Sq | London
	// Office: +44 20 7946 0000
}
