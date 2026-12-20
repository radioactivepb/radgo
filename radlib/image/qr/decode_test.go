package qr

import (
	"math/rand/v2"
	"strings"
	"testing"
)

func TestEncodeDecodeGrid(t *testing.T) {
	texts := []string{"", "1", "HELLO WORLD", "hello, world", "Ünïcödé ✓ 日本語", strings.Repeat("0123456789", 50),
		"MIXED 12345678901234567890 with lower case and ALPHA NUMERIC 9999", strings.Repeat("x", 2900)}
	for _, text := range texts {
		for l := L; l <= H; l++ {
			for _, eci := range []bool{false, true} {
				e := Encoder{Level: l, ECI: eci}
				c, err := e.Encode([]byte(text))
				if err != nil {
					if err == ErrTooLong && len(text) > 1000 {
						continue
					}
					t.Fatalf("%.20q %v: %v", text, l, err)
				}
				r, err := DecodeGrid(c.Size, c.Black)
				if err != nil {
					t.Fatalf("%.20q %v: %v", text, l, err)
				}
				if r.Text != text || r.Version != c.Version || r.Level != c.Level || r.Mask != c.Mask {
					t.Errorf("%.20q %v: got %.20q v%d %v mask %d", text, l, r.Text, r.Version, r.Level, r.Mask)
				}
			}
		}
	}
}

func TestDecodeGridDamage(t *testing.T) {
	rng := rand.New(rand.NewPCG(3, 4))
	c, _ := (&Encoder{Level: H, MinVersion: 10}).Encode([]byte("damaged but readable"))
	flip := map[[2]int]bool{}
	// Flip whole 8x8 squares in the data area: about 6% of the modules.
	for len(flip) < c.Size*c.Size*6/100 {
		x0, y0 := 9+rng.IntN(c.Size-18), 9+rng.IntN(c.Size-18)
		for dy := 0; dy < 4; dy++ {
			for dx := 0; dx < 4; dx++ {
				flip[[2]int{x0 + dx, y0 + dy}] = true
			}
		}
	}
	r, err := DecodeGrid(c.Size, func(x, y int) bool { return c.Black(x, y) != flip[[2]int{x, y}] })
	if err != nil {
		t.Fatal(err)
	}
	if r.Text != "damaged but readable" || r.Corrected == 0 {
		t.Errorf("got %q corrected %d", r.Text, r.Corrected)
	}
	m, err := DecodeGrid(c.Size, func(x, y int) bool { return c.Black(y, x) })
	if err != nil || !m.Mirrored || m.Text != "damaged but readable" {
		t.Errorf("mirrored: %v %+v", err, m)
	}
}
