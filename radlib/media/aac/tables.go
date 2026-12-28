package aac

import (
	"math"
	"sync"
)

// rates are the sample rates by their index.
var rates = [13]int{96000, 88200, 64000, 48000, 44100, 32000, 24000, 22050, 16000, 12000, 11025, 8000, 7350}

// Where the scale factor bands begin, for long and for short blocks.
var (
	bands96      = []uint16{0, 4, 8, 12, 16, 20, 24, 28, 32, 36, 40, 44, 48, 52, 56, 64, 72, 80, 88, 96, 108, 120, 132, 144, 156, 172, 188, 212, 240, 276, 320, 384, 448, 512, 576, 640, 704, 768, 832, 896, 960, 1024}
	bands64      = []uint16{0, 4, 8, 12, 16, 20, 24, 28, 32, 36, 40, 44, 48, 52, 56, 64, 72, 80, 88, 100, 112, 124, 140, 156, 172, 192, 216, 240, 268, 304, 344, 384, 424, 464, 504, 544, 584, 624, 664, 704, 744, 784, 824, 864, 904, 944, 984, 1024}
	bands48      = []uint16{0, 4, 8, 12, 16, 20, 24, 28, 32, 36, 40, 48, 56, 64, 72, 80, 88, 96, 108, 120, 132, 144, 160, 176, 196, 216, 240, 264, 292, 320, 352, 384, 416, 448, 480, 512, 544, 576, 608, 640, 672, 704, 736, 768, 800, 832, 864, 896, 928, 1024}
	bands32      = []uint16{0, 4, 8, 12, 16, 20, 24, 28, 32, 36, 40, 48, 56, 64, 72, 80, 88, 96, 108, 120, 132, 144, 160, 176, 196, 216, 240, 264, 292, 320, 352, 384, 416, 448, 480, 512, 544, 576, 608, 640, 672, 704, 736, 768, 800, 832, 864, 896, 928, 960, 992, 1024}
	bands24      = []uint16{0, 4, 8, 12, 16, 20, 24, 28, 32, 36, 40, 44, 52, 60, 68, 76, 84, 92, 100, 108, 116, 124, 136, 148, 160, 172, 188, 204, 220, 240, 260, 284, 308, 336, 364, 396, 432, 468, 508, 552, 600, 652, 704, 768, 832, 896, 960, 1024}
	bands16      = []uint16{0, 8, 16, 24, 32, 40, 48, 56, 64, 72, 80, 88, 100, 112, 124, 136, 148, 160, 172, 184, 196, 212, 228, 244, 260, 280, 300, 320, 344, 368, 396, 424, 456, 492, 532, 572, 616, 664, 716, 772, 832, 896, 960, 1024}
	bands8       = []uint16{0, 12, 24, 36, 48, 60, 72, 84, 96, 108, 120, 132, 144, 156, 172, 188, 204, 220, 236, 252, 268, 288, 308, 328, 348, 372, 396, 420, 448, 476, 508, 544, 580, 620, 664, 712, 764, 820, 880, 944, 1024}
	bandsShort64 = []uint16{0, 4, 8, 12, 16, 20, 24, 32, 40, 48, 64, 92, 128}
	bandsShort48 = []uint16{0, 4, 8, 12, 16, 20, 28, 36, 44, 56, 68, 80, 96, 112, 128}
	bandsShort24 = []uint16{0, 4, 8, 12, 16, 20, 24, 28, 36, 44, 52, 64, 76, 92, 108, 128}
	bandsShort16 = []uint16{0, 4, 8, 12, 16, 20, 24, 28, 32, 40, 48, 60, 72, 88, 108, 128}
	bandsShort8  = []uint16{0, 4, 8, 12, 16, 20, 24, 28, 36, 44, 52, 60, 72, 88, 108, 128}
)

// rateTables is what depends on the index of the sample rate. tns is how
// many bands the noise shaping can reach.
type rateTables struct {
	long, short       []uint16
	tnsLong, tnsShort int
}

var byRate = [13]rateTables{
	{bands96, bandsShort64, 31, 9},
	{bands96, bandsShort64, 31, 9},
	{bands64, bandsShort64, 34, 10},
	{bands48, bandsShort48, 40, 14},
	{bands48, bandsShort48, 42, 14},
	{bands32, bandsShort48, 51, 14},
	{bands24, bandsShort24, 46, 14},
	{bands24, bandsShort24, 46, 14},
	{bands16, bandsShort16, 42, 14},
	{bands16, bandsShort16, 42, 14},
	{bands16, bandsShort16, 42, 14},
	{bands8, bandsShort8, 39, 14},
	{bands8, bandsShort8, 39, 14},
}

// The codebooks of the spectrum by number, from 1 on. A value of 1 to 4 holds
// four numbers of 2 bits, the first one lowest, with 1 added in books 1 and
// 2, and how many are not 0; one of the others two numbers of 8 bits, in 5 and 6 with 4 added, and
// the same count.
var spectrumTables [12]table

func makeSpectrumTables() (t [12]table) {
	for i, c := range [12]codes{1: spectrumCodes1, spectrumCodes2, spectrumCodes3, spectrumCodes4,
		spectrumCodes5, spectrumCodes6, spectrumCodes7, spectrumCodes8, spectrumCodes9, spectrumCodes10, spectrumCodes11} {
		if i == 0 {
			continue
		}
		base := [12]int{0, 3, 3, 3, 3, 9, 9, 8, 8, 13, 13, 17}[i]
		t[i] = newTable(c, func(s int) uint32 {
			v, used := uint32(0), uint32(0)
			if i <= 4 {
				for range 4 {
					v = v<<2 | uint32(s%base)
					if s%base != 0 {
						used++
					}
					s /= base
				}
				return v | used<<16
			}
			a, b := uint32(s/base), uint32(s%base)
			if a != 0 {
				used++
			}
			if b != 0 {
				used++
			}
			return a | b<<8 | used<<16
		})
	}
	return t
}

var scaleTable table // values are the difference

// quarter is 2 to the power of (i-256)/4.
var quarter [600]float32

// maxValue is the largest number in a spectrum.
const maxValue = 8191

// power is i to the power of 4/3.
var power [maxValue + 1]float32

// Windows: the rising half of each, for blocks of 2048 and 256 values, first
// the sine and then the Kaiser-Bessel-derived one.
var windowLong, windowShort [2][]float32

// makeTables fills the tables above, for the first decoder.
var makeTables = sync.OnceFunc(func() {
	spectrumTables = makeSpectrumTables()
	scaleTable = symbolTable(scaleCodes, 60)
	for i := range quarter {
		quarter[i] = float32(math.Exp2(float64(i-256) / 4))
	}
	for i := range power {
		power[i] = float32(math.Pow(float64(i), 4./3))
	}
	windowLong = [2][]float32{sine(1024), kaiser(1024, 4)}
	windowShort = [2][]float32{sine(128), kaiser(128, 6)}
	if !highEfficiency {
		return
	}
	makeBanks()
	makeParametric()
	levelTables = [2][2][2]table{
		{{symbolTable(sbrLevelTime, 0), symbolTable(sbrLevelFreq, 0)}, {symbolTable(sbrLevel3Time, 0), symbolTable(sbrLevel3Freq, 0)}},
		{{symbolTable(sbrBalanceTime, 0), symbolTable(sbrBalanceFreq, 0)}, {symbolTable(sbrBalance3Time, 0), symbolTable(sbrBalance3Freq, 0)}},
	}
	noiseTables = [2]table{symbolTable(sbrNoiseTime, 0), symbolTable(sbrNoiseBalanceTime, 0)}
	for i, v := range sbrNoise {
		noiseTable[i] = cpx{Re: float32(int16(v>>16)) / 32768, Im: float32(int16(v)) / 32768}
	}
})

func sine(n int) []float32 {
	w := make([]float32, n)
	for i := range w {
		w[i] = float32(math.Sin((float64(i) + .5) * math.Pi / float64(2*n)))
	}
	return w
}

func kaiser(n int, alpha float64) []float32 {
	bessel := func(x float64) float64 {
		sum, term := 1.0, 1.0
		for k := 1.0; term > sum*1e-18; k++ {
			term *= x * x / 4 / k / k
			sum += term
		}
		return sum
	}
	sums, sum := make([]float64, n), 0.0
	for i := range n + 1 {
		x := float64(i)/float64(n)*2 - 1
		sum += bessel(math.Pi * alpha * math.Sqrt(max(1-x*x, 0)))
		if i < n {
			sums[i] = sum
		}
	}
	w := make([]float32, n)
	for i := range w {
		w[i] = float32(math.Sqrt(sums[i] / sum))
	}
	return w
}
