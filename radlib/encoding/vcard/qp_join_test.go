package vcard

import "testing"

// Line joining and decoding must agree on what is quoted-printable: a 2.1
// parameter that merely contains the words is not, so its trailing "=" stays.
func TestQPJoinMatchesDecoder(t *testing.T) {
	cases := []struct{ line, want string }{
		{"NOTE;X-A=NOT-QUOTED-PRINTABLE:abc=\r\n def", "abc=def"},
		{"NOTE;X-A=plain:abc=\r\n def", "abc=def"},
		{"NOTE;ENCODING=QUOTED-PRINTABLE:abc=\r\n def", "abc def"},
		{"NOTE;QUOTED-PRINTABLE:abc=\r\n def", "abc def"},
		{"NOTE;X-A=\"a:QUOTED-PRINTABLE\":abc=\r\n def", "abc=def"},
	}
	for _, c := range cases {
		in := "BEGIN:VCARD\r\nVERSION:2.1\r\nFN:x\r\n" + c.line + "\r\nEND:VCARD\r\n"
		cards, err := Parse([]byte(in), nil)
		if err != nil {
			t.Fatalf("%q: %v", c.line, err)
		}
		if got := cards[0].Get("NOTE").Text(); got != c.want {
			t.Errorf("%q: NOTE = %q, want %q", c.line, got, c.want)
		}
	}
}
