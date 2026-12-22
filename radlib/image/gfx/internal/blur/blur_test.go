package blur

import "testing"

func TestPlaneXY(t *testing.T) {
	const w, h = 21, 21
	pix := make([]byte, w*h*4)
	i := (10*w + 10) * 4
	pix[i], pix[i+1], pix[i+2], pix[i+3] = 255, 255, 255, 255
	px, _ := New(3)
	PlaneXY(&px, nil, pix, w, h, w*4)
	if pix[(9*w+10)*4+3] != 0 || pix[(10*w+7)*4+3] == 0 {
		t.Fatal("x-only blur spread vertically or not horizontally")
	}
	py, _ := New(1)
	PlaneXY(nil, &py, pix, w, h, w*4)
	if pix[(9*w+10)*4+3] == 0 {
		t.Fatal("y blur did not spread")
	}
	if pix[(9*w+10)*4+3] != pix[(11*w+10)*4+3] {
		t.Fatal("y blur not symmetric")
	}
	for k := 0; k < len(pix); k += 4 {
		if pix[k] > pix[k+3] {
			t.Fatal("colour above alpha")
		}
	}
}

func TestNew(t *testing.T) {
	if _, ok := New(0); ok {
		t.Fatal("zero sigma planned")
	}
	if p, _ := New(1e9); p.Pad > 3*MaxSigma {
		t.Fatalf("sigma not capped: pad %d", p.Pad)
	}
}
