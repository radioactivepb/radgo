package pdf

import (
	"bytes"
	"errors"
	"testing"
)

func TestASCII85Limit(t *testing.T) {
	r := openBytes(t, minimalPDF("BT ET"))
	s := &Stream{Dict: Dict{"Filter": Name("ASCII85Decode")}, data: bytes.Repeat([]byte("z"), 1000)}
	data, info, err := r.ReadStreamInfo(s, &ReadOptions{MaxStreamSize: 1000})
	if !errors.Is(err, ErrTooLarge) || data != nil {
		t.Errorf("1000 z, limit 1000: %d bytes, %v; want ErrTooLarge", len(data), err)
	}
	if n := info.Stages[0].Out; n != 1001 {
		t.Errorf("Out = %d, want 1001", n)
	}
	if data, _, err = r.ReadStreamInfo(s, &ReadOptions{MaxStreamSize: 4000}); err != nil || len(data) != 4000 {
		t.Errorf("1000 z, limit 4000: %d bytes, %v", len(data), err)
	}
}

// The last PNG row, filled up with zeros, counts too.
func TestPredictorLimit(t *testing.T) {
	parms := Dict{"Predictor": int64(12), "Columns": int64(998)}
	r := openBytes(t, minimalPDF("BT ET"))
	s := &Stream{Dict: Dict{"Filter": Name("FlateDecode"), "DecodeParms": parms}, data: deflate(make([]byte, 1000))}
	for _, c := range []struct {
		max  int64
		want error
	}{{1000, ErrTooLarge}, {1995, ErrTooLarge}, {1996, nil}} {
		data, _, err := r.ReadStreamInfo(s, &ReadOptions{MaxStreamSize: c.max})
		if !errors.Is(err, c.want) || err == nil && len(data) != 1996 {
			t.Errorf("limit %d: %d bytes, %v; want %v", c.max, len(data), err, c.want)
		}
	}
}
