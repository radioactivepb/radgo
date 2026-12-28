package outlinetext

import (
	"slices"
	"strings"
	"testing"

	"git.radon.win/radon/radgo/radlib/cad/drawing"
)

// apart makes a shape of its own of every part of a letter, as some programs
// store an accent: each ring with the counters in it.
func apart(polys []Poly) (out []Poly) {
	for _, p := range polys {
		outer := map[int]int{} // shape by ring
		for i, rg := range p.Rings {
			in := false
			for j, q := range p.Rings {
				in = in || i != j && inRing(rg[0], q)
			}
			if !in {
				outer[i] = len(out)
				out = append(out, Poly{Rings: [][]drawing.Point{rg}, Key: p.Key, Tag: len(out)})
			}
		}
		for i, rg := range p.Rings {
			if _, ok := outer[i]; ok {
				continue
			}
			for j, k := range outer {
				if inRing(rg[0], p.Rings[j]) {
					out[k].Rings = append(out[k].Rings, rg)
					break
				}
			}
		}
	}
	return out
}

// Accented letters are read, whether the accent is part of the letter's shape
// or one of its own.
func TestAccentedLetters(t *testing.T) {
	rz, err := New(&Options{MaxCapH: 40, MinCapH: 1, TouchEps: 0.03, NoSystemFonts: true})
	if err != nil {
		t.Fatal(err)
	}
	for _, s := range []string{"nível da água", "Não há ação", "PRÁTICA LÓGICA", "MÍNIMO 25 kN"} {
		polys := outline(t, s, 5, 0, drawing.Point{X: 100, Y: 50})
		readsAs(t, rz, "one shape", s, polys)
		readsAs(t, rz, "accent apart", s, apart(polys))
	}
	// An accented letter that touches its neighbor makes one shape with it.
	for _, s := range []string{"GRÁFICA", "TOLERÂNCIA"} {
		polys := outline(t, s, 5, 0, drawing.Point{X: 100, Y: 50})
		at := slices.IndexFunc([]rune(s), func(r rune) bool { return r > 127 })
		gap := bbox(slices.Concat(polys[at].Rings...))[0] - bbox(slices.Concat(polys[at-1].Rings...))[2]
		for _, p := range polys[at:] {
			for _, rg := range p.Rings {
				for i := range rg {
					rg[i].X -= gap + 0.01
				}
			}
		}
		readsAs(t, rz, "touching", s, polys)
	}
}

func readsAs(t *testing.T, rz *Recognizer, name, want string, polys []Poly) {
	t.Helper()
	runs, err := rz.Recognize(polys)
	if err != nil {
		t.Fatal(err)
	}
	var got []string
	for _, r := range runs {
		got = append(got, r.Text())
	}
	if strings.Join(got, " | ") != want {
		t.Errorf("%s: %q read as %q", name, want, got)
	}
}

// A Greek ό looks like ó, and the letters beside it do not read: a word with
// an accent against such a shape is left as drawn.
func TestAccentBesideUnreadLetter(t *testing.T) {
	rz, err := New(&Options{MaxCapH: 40, MinCapH: 1, TouchEps: 0.03, NoSystemFonts: true})
	if err != nil {
		t.Fatal(err)
	}
	const em = 5.0
	polys := outline(t, "SALpó", em, 0, drawing.Point{X: 100, Y: 50})
	readsAs(t, rz, "alone", "SALpó", polys)
	x := 0.0
	for _, rg := range polys[len(polys)-1].Rings {
		x = max(x, bbox(rg)[2])
	}
	var lambda []drawing.Point
	for _, p := range [][2]float64{{0, 0}, {0.12, 0}, {0.27, 0.4}, {0.42, 0}, {0.54, 0}, {0.33, 0.53}, {0.21, 0.53}} {
		lambda = append(lambda, drawing.Point{X: x + em*(0.08+p[0]), Y: 50 + em*p[1]})
	}
	polys = append(polys, Poly{Rings: [][]drawing.Point{lambda}, Key: polys[0].Key, Tag: len(polys)})
	runs, err := rz.Recognize(polys)
	if err != nil {
		t.Fatal(err)
	}
	for _, r := range runs {
		t.Errorf("beside a shape that does not read: %q", r.Text())
	}
}
