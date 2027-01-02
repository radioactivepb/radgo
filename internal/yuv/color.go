// Package yuv has the arithmetic that turns the planes of a video frame into
// the colours of a screen: which samples a pixel is made of, and the numbers
// of the conversion. The CPU (radlib/video) and the shaders (radui/gfx/gpu)
// both work with what it returns, so their pictures agree.
package yuv

import (
	"math"
	"runtime"
	"sync"

	"git.radon.win/radon/radgo/radlib/media"
)

// Code points of ITU-T H.273.
const (
	primaries2020 = 9

	transferPQ  = 16
	transferHLG = 18

	matrixFCC    = 4
	matrix601PAL = 5
	matrix601    = 6
	matrix240    = 7
	matrixYCgCo  = 8
	matrix2020   = 9
	matrix2020C  = 10
)

// Samples says how the planes hold their samples.
type Samples struct {
	Bits  int  // significant bits
	Shift uint // how far left they are in a 16-bit word
	Gray  bool // there is no chroma
	GBR   bool // the planes are green, blue and red
}

// Conversion makes red, green and blue of samples.
type Conversion struct {
	// M has a row each for red, green and blue: what luma, Cb and Cr are
	// multiplied by as the plane has them, and what is added. The results
	// are from 0 to 255, or without them from 0 to 1023 for the tables.
	M      [3][4]float64
	Tables *Tables // nil if the results are what the screen shows
}

// TableSize is the number of entries of each table.
const TableSize = 1024

// Tables are for colours that a screen for sRGB can't show as they are:
// those of HDR video and of BT.2020. All are read with linear interpolation.
type Tables struct {
	// Light is the light that a coded value stands for; 1 is white.
	Light [TableSize]float32
	// Gain is what the light is multiplied by, by the largest of the three
	// coded values, so that highlights fit in and keep their hue.
	Gain [TableSize]float32
	// Shown is the screen's value from 0 to 255 for the light x, at
	// sqrt(x)*1023.
	Shown [TableSize]float32
	// Gamut turns the light's BT.2020 primaries into those of sRGB.
	Gamut [3][3]float32

	// The three tables again, in the form that the processor reads.
	LightSteps, GainSteps, ShownSteps Steps
}

// Steps is a table with each entry followed by what the next one is more.
type Steps [TableSize][2]float32

func (t *Steps) set(from *[TableSize]float32) {
	for i, v := range from {
		t[i] = [2]float32{v, from[min(i+1, TableSize-1)] - v}
	}
}

// For returns the conversion for a frame of the size w x h.
func For(c media.ColorInfo, s Samples, w, h int) Conversion {
	matrix := c.Matrix
	if matrix == 0 || matrix == 2 {
		switch {
		case c.Primaries == primaries2020:
			matrix = matrix2020
		case w <= 1024 && h <= 576:
			matrix = matrix601
		default:
			matrix = 1
		}
	}
	// Luma from 0 to 1 and chroma from -0.5 to 0.5.
	top := float64(int(1)<<s.Bits - 1)
	step := float64(int(1) << (s.Bits - 8))
	low, lumaRange, chromaRange := 0.0, top, top
	middle := float64(int(1) << (s.Bits - 1))
	if !c.FullRange {
		low, lumaRange, chromaRange = 16*step, 219*step, 224*step
	}
	unit := float64(int(1) << s.Shift)
	low, middle, lumaRange, chromaRange = low*unit, middle*unit, lumaRange*unit, chromaRange*unit

	var rows [3][2]float64 // what Cb and Cr add to red, green and blue
	if matrix == matrixYCgCo {
		rows = [3][2]float64{{-1, 1}, {1, 0}, {-1, -1}}
	} else {
		kr, kb := 0.2126, 0.0722
		switch matrix {
		case matrixFCC:
			kr, kb = 0.30, 0.11
		case matrix601, matrix601PAL:
			kr, kb = 0.299, 0.114
		case matrix240:
			kr, kb = 0.212, 0.087
		case matrix2020, matrix2020C:
			kr, kb = 0.2627, 0.0593
		}
		kg := 1 - kr - kb
		rows = [3][2]float64{{0, 2 * (1 - kr)}, {-2 * kb * (1 - kb) / kg, -2 * kr * (1 - kr) / kg}, {2 * (1 - kb), 0}}
	}
	if s.Gray {
		rows = [3][2]float64{}
	}
	var v Conversion
	full := 255.0
	if v.Tables = tablesFor(c); v.Tables != nil {
		full = TableSize - 1
	}
	if s.GBR {
		for i, plane := range [3]int{2, 0, 1} {
			v.M[i][plane], v.M[i][3] = full/lumaRange, -full*low/lumaRange
		}
		return v
	}
	for i, r := range rows {
		v.M[i] = [4]float64{
			full / lumaRange, full * r[0] / chromaRange, full * r[1] / chromaRange,
			-full * (low/lumaRange + (r[0]+r[1])*middle/chromaRange),
		}
	}
	return v
}

const (
	noTables = iota
	tablesPQ
	tablesHLG
	tables2020 // BT.2020 without HDR
	numTables
)

var tables [numTables]func() *Tables

func init() {
	for k := tablesPQ; k < numTables; k++ {
		tables[k] = sync.OnceValue(func() *Tables { return newTables(k, white) })
	}
}

func kindOf(c media.ColorInfo) int {
	switch {
	case c.Transfer == transferPQ:
		return tablesPQ
	case c.Transfer == transferHLG:
		return tablesHLG
	case c.Primaries == primaries2020:
		return tables2020
	}
	return noTables
}

func tablesFor(c media.ColorInfo) *Tables {
	if k := kindOf(c); k != noTables {
		return tables[k]()
	}
	return nil
}

// IsHDR reports whether video with these colours has light that is brighter
// than white.
func IsHDR(c media.ColorInfo) bool {
	k := kindOf(c)
	return k == tablesPQ || k == tablesHLG
}

// bright are the tables for screens that show more than white. A screen's
// brightness can change in many small steps, and each needs its own.
var bright struct {
	sync.Mutex
	tables map[brightKey]*Tables
}

type brightKey struct {
	kind  int
	steps int // of the headroom, as Headroom rounds it
}

const headroomSteps = 32 // in each doubling

// Headroom rounds how much brighter than white a screen can be, down to steps
// that are too small to see. It is 1 for a screen that can't.
func Headroom(h float64) float64 {
	const most = 64 // 13,000 cd/m², more than PQ has
	if !(h > 1) {
		return 1
	}
	return math.Exp2(math.Floor(math.Log2(min(h, most))*headroomSteps+1e-6) / headroomSteps)
}

// Bright changes the conversion of HDR video to one for a screen that can be
// headroom times as bright as white. Its tables' Shown isn't to be used: the
// light after Gamut can be more than 1, or less than 0 for colours that sRGB
// doesn't have.
func (v Conversion) Bright(c media.ColorInfo, headroom float64) Conversion {
	headroom = Headroom(headroom)
	k := brightKey{kindOf(c), int(math.Round(math.Log2(headroom) * headroomSteps))}
	bright.Lock()
	defer bright.Unlock()
	t := bright.tables[k]
	if t == nil {
		if len(bright.tables) >= 2*headroomSteps || bright.tables == nil {
			bright.tables = map[brightKey]*Tables{}
		}
		t = newTables(k.kind, white*headroom)
		bright.tables[k] = t
	}
	v.Tables = t
	return v
}

const (
	white = 203  // cd/m² of white on paper in HDR video (ITU-R BT.2408)
	peak  = 1000 // of the brightest highlight that is told apart
)

// newTables makes the tables for a screen whose brightest light is most cd/m².
func newTables(kind int, most float64) *Tables {
	t := &Tables{Gamut: [3][3]float32{
		{1.6604910, -0.5876411, -0.0728499},
		{-0.1245505, 1.1328999, -0.0083494},
		{-0.0181508, -0.1005789, 1.1187297},
	}}
	for i := range TableSize {
		v := float64(i) / (TableSize - 1)
		light, gain := 0.0, 1.0
		switch kind {
		case tablesPQ:
			light = fromPQ(v)
			gain = toneGain(light, most)
		case tablesHLG:
			// The scene's light, and the 1.2 of a screen of 1000 cd/m².
			// For white and greys this is exact.
			const a, b, c = 0.17883277, 0.28466892, 0.55991073
			scene := v * v / 3
			if v > 0.5 {
				scene = (math.Exp((v-c)/a) + b) / 12
			}
			light = peak * math.Pow(scene, 1.2)
			gain = toneGain(light, most)
		default:
			light = white * math.Pow(v, 2.4)
		}
		t.Light[i], t.Gain[i] = float32(light/white), float32(gain)
		if shown := v * v; kind == tables2020 {
			t.Shown[i] = float32(255 * math.Pow(shown, 1/2.4))
		} else if shown <= 0.0031308 {
			t.Shown[i] = float32(255 * 12.92 * shown)
		} else {
			t.Shown[i] = float32(255 * (1.055*math.Pow(shown, 1/2.4) - 0.055))
		}
	}
	t.LightSteps.set(&t.Light)
	t.GainSteps.set(&t.Gain)
	t.ShownSteps.set(&t.Shown)
	return t
}

// The curve of SMPTE ST 2084, with light in cd/m².
const (
	pqM1 = 2610.0 / 16384
	pqM2 = 2523.0 / 4096 * 128
	pqC1 = 3424.0 / 4096
	pqC2 = 2413.0 / 4096 * 32
	pqC3 = 2392.0 / 4096 * 32
)

func fromPQ(v float64) float64 {
	p := math.Pow(v, 1/pqM2)
	return 10000 * math.Pow(max(p-pqC1, 0)/(pqC2-pqC3*p), 1/pqM1)
}

func toPQ(light float64) float64 {
	p := math.Pow(light/10000, pqM1)
	return math.Pow((pqC1+pqC2*p)/(1+pqC3*p), pqM2)
}

// toneGain fits light of up to peak into that of a screen as bright as
// screen, with the curve of ITU-R BT.2390: dark parts stay as they are. A
// screen that is brighter than peak shows all that it can.
func toneGain(light, screen float64) float64 {
	if light <= 0 {
		return 1
	}
	from, to := toPQ(max(peak, screen)), toPQ(screen)
	e, most := min(toPQ(light)/from, 1), to/from
	knee := 1.5*most - 0.5
	if e > knee {
		t := (e - knee) / (1 - knee)
		t2, t3 := t*t, t*t*t
		e = (2*t3-3*t2+1)*knee + (t3-2*t2+t)*(1-knee) + (-2*t3+3*t2)*most
	}
	return fromPQ(e*from) / light
}

// clamp keeps v from 0 to most. Nothing here is NaN, which min and max care for:
// that is one instruction each on arm64, but many on other processors.
func clamp(v, most float32) float32 {
	if runtime.GOARCH == "arm64" {
		return min(max(v, 0), most)
	}
	if !(v > 0) {
		return 0
	}
	if v > most {
		return most
	}
	return v
}

// Look reads a table at i, from 0 to TableSize-1.
func (t *Steps) Look(i float32) float32 {
	i = clamp(i, TableSize-1)
	k := int32(i)
	p := &t[k&(TableSize-1)]
	return p[0] + float32(p[1]*(i-float32(k)))
}

// Show returns what the screen gets for the coded values r, g and b, which
// are from 0 to TableSize-1. ToneRow in radlib/video/internal/codec does the
// same with vectors. Products are made float32 before they are added to
// something, which keeps the compiler from fusing the two into one operation
// that rounds differently: the results are the same on all processors.
func (t *Tables) Show(r, g, b float32) (uint8, uint8, uint8) {
	var most float32
	if runtime.GOARCH == "arm64" { // see clamp
		most = max(r, g, b)
	} else {
		most = r
		if g > most {
			most = g
		}
		if b > most {
			most = b
		}
	}
	gain := t.GainSteps.Look(most)
	r, g, b = t.LightSteps.Look(r)*gain, t.LightSteps.Look(g)*gain, t.LightSteps.Look(b)*gain
	return t.out(0, r, g, b), t.out(1, r, g, b), t.out(2, r, g, b)
}

func (t *Tables) out(i int, r, g, b float32) uint8 {
	m := &t.Gamut[i]
	v := clamp(float32(m[0]*r)+float32(m[1]*g)+float32(m[2]*b), 1)
	return uint8(int32(t.ShownSteps.Look(float32(math.Sqrt(float64(v)))*(TableSize-1)) + 0.5))
}
