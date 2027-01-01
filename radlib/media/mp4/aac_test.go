package mp4

import "testing"

// channelConfiguration is not a channel count (#291).
func TestAACInfoChannels(t *testing.T) {
	for config, want := range map[int]int{0: 0, 1: 1, 2: 2, 6: 6, 7: 8, 8: 0, 11: 7, 12: 8, 13: 24, 14: 8, 15: 0} {
		// AAC-LC (2), 48 kHz (index 3), channelConfiguration config.
		v := 2<<11 | 3<<7 | config<<3
		rate, ch, _, ok := aacInfo([]byte{byte(v >> 8), byte(v)})
		if !ok || rate != 48000 || ch != want {
			t.Errorf("config %d: rate %d ch %d ok %v, want 48000 %d true", config, rate, ch, ok, want)
		}
	}
}

// SBR stated behind the rest, as older decoders overlook it, counts too.
func TestAACInfoSBR(t *testing.T) {
	for _, c := range []struct {
		b    []byte
		rate int
		sbr  bool
	}{
		{[]byte{0x13, 0x90, 0x56, 0xe5, 0xa0}, 44100, true},
		{[]byte{0x13, 0x90, 0x56, 0xe5, 0x00}, 22050, false}, // stated, and off
		{[]byte{0x13, 0x90, 0x56}, 22050, false},
		{[]byte{0x13, 0x90}, 22050, false},
	} {
		if rate, ch, sbr, ok := aacInfo(c.b); rate != c.rate || ch != 2 || sbr != c.sbr || !ok {
			t.Errorf("% x: rate %d ch %d sbr %v ok %v", c.b, rate, ch, sbr, ok)
		}
	}
}
