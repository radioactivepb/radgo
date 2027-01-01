package vfw

import "testing"

func TestCodec(t *testing.T) {
	for name, want := range map[string]string{"XVID": "mpeg4", "divx": "mpeg4", "DX50": "mpeg4", "H264": "h264", "ABCD": ""} {
		if got := Codec(name); got != want {
			t.Errorf("%s: %q, want %q", name, got, want)
		}
	}
}

func TestKeyMPEG4(t *testing.T) {
	for _, c := range []struct {
		data []byte
		want bool
	}{
		{[]byte{0, 0, 1, 0xb6, 0x10}, true},
		{[]byte{0, 0, 1, 0xb3, 0, 0, 0, 1, 0xb6, 0x10, 0, 0, 1, 0xb6, 0x90}, true},
		{[]byte{0, 0, 1, 0xb6, 0x50}, false},
		{[]byte{0, 0, 1, 0xb6}, false},
		{nil, false},
	} {
		if got := KeyMPEG4(c.data); got != c.want {
			t.Errorf("%x: %v", c.data, got)
		}
	}
}
