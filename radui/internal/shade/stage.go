package shade

import (
	"encoding/binary"
	"math"
	"time"

	"git.radon.win/radon/radgo/radlib/image/gfx"
)

// Budget is how long a frame of an effect may take. Only tests change it: with
// more time the size doesn't depend on how busy the machine is.
var Budget = 8 * time.Millisecond

// Stage is a canvas that a graphics card draws, for effects that the card
// draws too. What it is asked to do goes in the canvas's frame, in order.
type Stage interface {
	// Shop returns where the programs and pictures come from that this
	// canvas can use. It is nil if the card has no programs. Another one
	// says that what the last one gave is lost.
	Shop() Shop
	// Good reports whether a picture holds what was last drawn on it. It
	// doesn't at first, or if the frame in which that happened never
	// came to the card.
	Good(Picture) bool
	// ClearPicture makes a picture black, with an alpha of 0.
	ClearPicture(Picture)
	// FillPicture gives a picture of the same size the pixels of t.
	FillPicture(p Picture, t *Texture)
	// Measure has the frame find out what Shop.Speed returns, as far as that is
	// still to be done. It reports false until the speed is known, or can't be.
	// A program with a ration waits for that, or it might get too little.
	// Afterwards it has the speed found out again, at most every few seconds: it
	// was too low if something else kept the card busy.
	Measure() bool
	// RunProgram draws all of a picture with a program that is ready. The textures
	// and numbers are those of [Program.Samplers] and [Program.Block]; bit i
	// of repeat is textures[i]'s Repeat. A pixel whose ration is used up
	// stays as it was, or black if the picture isn't Good.
	RunProgram(p Making, to Picture, textures []Picture, repeat uint32, block []uint32)
	// ScalePicture draws all of a picture with another one.
	ScalePicture(to, from Picture)
	// ShowPicture draws a picture into a rectangle of the canvas, as DrawImage does.
	// It is one of the kind [Shown].
	ShowPicture(p Picture, dst gfx.Rect)
}

// Shop makes what a graphics card draws effects with. Two are the same if
// they are equal.
type Shop interface {
	// Ready reports whether pictures can be made and scaled. It is false for
	// a moment at first.
	Ready() bool
	// NewPrograms has the card's driver make the programs of an effect, each
	// for pictures of its kind. It returns at once.
	NewPrograms([]*Program, []PictureKind) []Making
	// Speed returns how many seconds the card takes for a unit of work (see
	// Work), more or less, or 0 as long as nobody knows.
	Speed() float64
	// NewPicture makes a picture. It fails if the card has no room for it.
	NewPicture(w, h int, k PictureKind) (Picture, error)
}

// PictureKind is what the pixels of a [Picture] are.
type PictureKind uint8

const (
	Bytes  PictureKind = iota // from 0 to 1 in 8 bits
	Floats                    // floats of 16 bits
	Shown                     // as Bytes, and opaque: ScalePicture leaves out the alpha
)

// Making is a program that the driver of a graphics card makes. The garbage
// collector takes it back if Free isn't called.
type Making interface {
	// Ready reports whether it can be used. That can change: after the card
	// was lost, effects that may have caused it have to wait for each other.
	Ready() bool
	// Err returns why it never can.
	Err() error
	// Took returns what is known of the last time that the program drew a
	// picture and was timed, or zeros.
	Took() Took
	// Behind reports whether the card has been at work for a while on a frame
	// with the program, and another one waits. The next had better wait until
	// it is known how long they took.
	Behind() bool
	Free()
}

// Took is how long a graphics card took to draw a picture with a program.
type Took struct {
	Time   time.Duration
	Pixels int
	Ration int // that each pixel had
	Short  int // pixels that it wasn't enough for
	Count  int // goes up each time
}

// Picture is a picture in the memory of a graphics card. The garbage
// collector takes it back if Free isn't called.
type Picture interface {
	Size() (w, h int)
	Free()
}

// Halves writes the pixels as red, green, blue and alpha of 16 bits each, as
// a graphics card has them. To has 8 bytes for each.
func (t *Texture) Halves(to []byte) {
	put := func(i int, v float32) { binary.LittleEndian.PutUint16(to[2*i:], half(toHalf(v))) }
	if t.One {
		for i, v := range t.Floats {
			put(4*i, v)
			put(4*i+1, 0)
			put(4*i+2, 0)
			put(4*i+3, 1)
		}
		return
	}
	for i, v := range t.Floats {
		put(i, v)
	}
}

// half returns v, which is within the range of 16 bits, as such a float. What
// is halfway between two goes to the even one.
func half(v float32) uint16 {
	b := math.Float32bits(v)
	sign := uint16(b >> 16 & 0x8000)
	b &= 0x7fffffff
	if b < 0x38800000 { // below 2^-14 the steps are all the same
		return sign | uint16(math.RoundToEven(float64(math.Float32frombits(b))*(1<<24)))
	}
	b -= (127 - 15) << 23
	n, rest := b>>13, b&0x1fff
	if rest > 0x1000 || rest == 0x1000 && n&1 != 0 {
		n++
	}
	return sign | uint16(n)
}
