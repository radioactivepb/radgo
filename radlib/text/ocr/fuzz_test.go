package ocr

import (
	"context"
	"image"
	"reflect"
	"testing"
)

func FuzzLoadNet(f *testing.F) {
	f.Add(standInModel("ab"))
	f.Add([]byte("ROCR\x01\x00\x00\x00\x02\x00\x00\x00\x01\x00\x00\x00a"))
	f.Add([]byte("ROCR\x01\x00\x00\x00\x02\x00\x00\x00\xf8\xff\xff\xffab"))
	f.Fuzz(func(t *testing.T, b []byte) {
		n, err := loadNet(b)
		if err != nil {
			return
		}
		if len(n.chars)+1 != n.classes || len(n.f2b) != n.classes {
			t.Fatalf("inconsistent net: %d chars, %d classes", len(n.chars), n.classes)
		}
	})
}

// FuzzRecognize runs the whole Builtin pipeline (line finding,
// splitting, normalising, the network) with a stand-in network on
// small images.
func FuzzRecognize(f *testing.F) {
	e := standInEngine(f, Options{MaxPixels: 1 << 15, MinConfidence: 0.01})
	// The real network is slow under coverage instrumentation; a cheap
	// stand-in that depends on the input keeps the fuzzer on the image
	// code (TestRecognizeSubImage runs the real network).
	e.forward = func(in []float32) []float32 {
		if len(in) != netIn*netIn {
			panic("forward: wrong input size")
		}
		var s float32
		for _, v := range in {
			s += v
		}
		p := make([]float32, e.net.classes)
		p[uint(s)%uint(len(p))] = 1
		return p
	}
	f.Add([]byte{90, 30, 0, 235, 235, 20, 235, 20, 20})
	f.Add([]byte{60, 30, 0x2d, 20, 235})
	f.Fuzz(func(t *testing.T, data []byte) { recognizeOne(t, e, data) })
}

func recognizeOne(t *testing.T, e *Builtin, data []byte) {
	if len(data) < 3 {
		return
	}
	w, h, flags := 1+int(data[0])%200, 1+int(data[1])%80, data[2]
	data = data[3:]
	ox, oy := int(flags&7), int(flags>>3&7)
	parent := image.NewGray(image.Rect(0, 0, w+ox+5, h+oy+3))
	for i := range parent.Pix {
		if len(data) > 0 {
			parent.Pix[i] = data[i%len(data)]
		}
	}
	img := parent.SubImage(image.Rect(ox, oy, ox+w, oy+h)).(*image.Gray)
	lines, err := e.Recognize(context.Background(), img)
	if err != nil {
		t.Fatal(err)
	}
	for _, l := range lines {
		if !l.Bounds.In(img.Rect) && !l.Bounds.Empty() {
			t.Fatalf("line %v outside the image %v", l.Bounds, img.Rect)
		}
	}
}

// FuzzFindText runs layout finding on small images and checks that
// every box lies in the image, every line in its block, and that the
// result does not depend on the run.
func FuzzFindText(f *testing.F) {
	f.Add([]byte{90, 30, 0, 235, 235, 20, 235, 20, 20})
	f.Add([]byte{30, 90, 0x1b, 20, 20, 235, 235, 235})
	f.Add([]byte{60, 30, 0x2d, 20, 235})
	opt := &Options{MaxPixels: 1 << 15, MinHeight: 2}
	f.Fuzz(func(t *testing.T, data []byte) {
		if len(data) < 3 {
			return
		}
		w, h, flags := 1+int(data[0])%200, 1+int(data[1])%120, data[2]
		data = data[3:]
		ox, oy := int(flags&7), int(flags>>3&7)
		parent := image.NewGray(image.Rect(0, 0, w+ox+5, h+oy+3))
		for i := range parent.Pix {
			if len(data) > 0 {
				parent.Pix[i] = data[i%len(data)]
			}
		}
		img := parent.SubImage(image.Rect(ox, oy, ox+w, oy+h)).(*image.Gray)
		blocks, err := FindText(context.Background(), img, opt)
		if err != nil {
			t.Fatal(err)
		}
		for _, b := range blocks {
			if b.Dir != Horizontal && b.Dir != Vertical {
				t.Fatalf("bad direction %v", b.Dir)
			}
			if b.Bounds.Empty() || !b.Bounds.In(img.Rect) || len(b.Lines) == 0 {
				t.Fatalf("block %+v outside the image %v", b, img.Rect)
			}
			for _, l := range b.Lines {
				if l.Bounds.Empty() || !l.Bounds.In(b.Bounds) || !(l.Height > 0) {
					t.Fatalf("line %+v not in its block %v", l, b.Bounds)
				}
			}
		}
		again, err := FindText(context.Background(), img, opt)
		if err != nil || !reflect.DeepEqual(again, blocks) {
			t.Fatalf("second run differs: %+v, %v", again, err)
		}
	})
}
