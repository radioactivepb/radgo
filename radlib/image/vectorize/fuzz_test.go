package vectorize

import (
	"encoding/binary"
	"image"
	"math"
	"testing"
)

func FuzzTrace(f *testing.F) {
	f.Add([]byte{64, 64, 0, 255, 255, 0, 255})
	f.Add([]byte{80, 40, 0x1b, 0, 0, 0, 255, 255, 255, 255})
	f.Add([]byte{1, 1, 0, 0})
	f.Fuzz(func(t *testing.T, data []byte) {
		if len(data) < 3 {
			return
		}
		w, h, flags := 1+int(data[0])%128, 1+int(data[1])%128, data[2]
		data = data[3:]
		ox, oy := int(flags&7), int(flags>>3&7)
		parent := image.NewGray(image.Rect(0, 0, w+ox+3, h+oy+2))
		for i := range parent.Pix {
			if len(data) > 0 {
				parent.Pix[i] = data[i%len(data)]
			}
		}
		img := parent.SubImage(image.Rect(ox, oy, ox+w, oy+h)).(*image.Gray)
		o := &Options{MaxPixels: 1 << 14, NoSnap: flags&0x40 != 0}
		f64 := func() float64 {
			if len(data) < 8 || flags&0x80 == 0 {
				return 0
			}
			v := math.Float64frombits(binary.LittleEndian.Uint64(data))
			data = data[8:]
			return v
		}
		o.StrokeWidth, o.Tolerance, o.SnapAngle, o.MinLength = f64(), f64(), f64(), f64()
		res, err := Trace(img, o)
		if err != nil {
			return
		}
		for _, s := range res.Shapes {
			if math.IsNaN(s.P0.X) && s.Kind == Line {
				t.Fatalf("NaN line %+v", s)
			}
		}
	})
}
