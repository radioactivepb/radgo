package lzmaopt

import (
	"strconv"
	"testing"
)

func TestResolve(t *testing.T) {
	is32 := strconv.IntSize == 32
	for _, tc := range []struct {
		o    Options
		ok   bool
		dict uint32
	}{
		{Options{}, true, 8 << 20},
		{Options{Level: 1}, true, 1 << 20},
		{Options{Level: 9}, true, map[bool]uint32{false: 64 << 20, true: MaxDict32}[is32]},
		{Options{Level: 10}, false, 0},
		{Options{Level: -1}, false, 0},
		{Options{DictSize: 1}, true, 4096},
		{Options{DictSize: 64 << 20}, !is32, 64 << 20},
		{Options{DictSize: 1<<30 + 1}, false, 0},
		{Options{SetLCLPPB: true, LC: 4, LP: 0, PB: 2, LZMA2: true}, true, 8 << 20},
		{Options{SetLCLPPB: true, LC: 4, LP: 1, PB: 2, LZMA2: true}, false, 0},
		{Options{SetLCLPPB: true, LC: 4, LP: 1, PB: 2}, true, 8 << 20},
		{Options{SetLCLPPB: true, LC: 9}, false, 0},
		{Options{SetLCLPPB: true, PB: 5}, false, 0},
	} {
		r, err := Resolve(tc.o)
		if (err == nil) != tc.ok {
			t.Errorf("%+v: err %v, want ok %v", tc.o, err, tc.ok)
			continue
		}
		if tc.ok && r.DictSize != tc.dict {
			t.Errorf("%+v: dict %d, want %d", tc.o, r.DictSize, tc.dict)
		}
	}
}

func TestResolveNoAlloc(t *testing.T) {
	for _, o := range []Options{{Level: 9}, {DictSize: 1 << 31}, {Level: 11}} {
		if n := testing.AllocsPerRun(10, func() { Resolve(o) }); n != 0 {
			t.Errorf("%+v: %v allocations", o, n)
		}
	}
}
