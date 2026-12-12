package vcard

import (
	"errors"
	"os"
	"testing"
)

func FuzzParse(f *testing.F) {
	for _, name := range []string{"pbap21.vcf", "apple30.vcf", "rfc6350.vcf"} {
		b, err := os.ReadFile("testdata/" + name)
		if err != nil {
			f.Fatal(err)
		}
		f.Add(b)
	}
	f.Add([]byte("BEGIN:VCARD\nVERSION:2.1\nNOTE;QUOTED-PRINTABLE:a=\n=\n"))
	f.Add([]byte("BEGIN:VCARD\nVERSION:4.0\nX;P=\"a:b\";Q=^^^n:v\nEND:VCARD"))
	opt := &Options{MaxLineLength: 4096, MaxCardSize: 1 << 16, MaxProperties: 200, MaxParams: 400, MaxCards: 50}
	f.Fuzz(func(t *testing.T, b []byte) {
		cards, err := Parse(b, opt)
		if err != nil {
			var se *SyntaxError
			if !errors.Is(err, ErrTooLarge) && !errors.As(err, &se) {
				t.Fatalf("unexpected error type %T: %v", err, err)
			}
			return
		}
		for _, c := range cards {
			for _, p := range c.Properties {
				p.Text()
				p.Components()
				p.Types()
				p.Data()
			}
			c.FormattedName()
			out, err := c.Bytes()
			if err != nil {
				continue // values this version cannot express
			}
			again, err := Parse(out, nil)
			if err != nil || len(again) != 1 {
				t.Fatalf("reparse of written card: %v\n%q\nfrom %q", err, out, b)
			}
			out2, err := again[0].Bytes()
			if err != nil || string(out2) != string(out) {
				t.Fatalf("write not stable:\n%q\n%q", out, out2)
			}
		}
	})
}
