package opus

import (
	"encoding/binary"
	"fmt"
	"math"

	"git.radon.win/radon/radgo/radlib/media/audio"
)

// silentChannel in a mapping stands for a channel without sound.
const silentChannel = 255

// head is an OpusHead packet (RFC 7845, section 5.1).
type head struct {
	channels int
	preSkip  int64
	gain     float32 // a factor
	streams  int
	coupled  int     // the first streams, which have two channels
	mapping  []uint8 // of each channel of the output, in the order of layout
	layout   audio.Layout
}

// orders has, for 1 to 8 channels in the order of audio.Layout, the place in
// the order of the format (RFC 7845, section 5.1.1.2).
var orders = [9][]uint8{
	1: {0},
	2: {0, 1},
	3: {0, 2, 1},
	4: {0, 1, 2, 3},
	5: {0, 2, 1, 3, 4},
	6: {0, 2, 1, 5, 3, 4},
	7: {0, 2, 1, 6, 5, 3, 4},
	8: {0, 2, 1, 7, 5, 6, 3, 4},
}

var layouts = [9]audio.Layout{
	1: audio.Mono,
	2: audio.Stereo,
	3: audio.Stereo | audio.FrontCenter,
	4: audio.Quad,
	5: audio.Surround50,
	6: audio.Surround51,
	7: audio.Stereo | audio.FrontCenter | audio.LowFrequency | audio.BackCenter | audio.SideLeft | audio.SideRight,
	8: audio.Surround71,
}

func parseHead(b []byte) (*head, error) {
	if len(b) < 19 || string(b[:8]) != "OpusHead" {
		return nil, fmt.Errorf("%w: no OpusHead", ErrFormat)
	}
	if b[8]>>4 != 0 {
		return nil, fmt.Errorf("%w: version %d of the header", ErrUnsupported, b[8])
	}
	h := &head{
		channels: int(b[9]),
		preSkip:  int64(binary.LittleEndian.Uint16(b[10:])),
		gain:     1,
	}
	if q := int16(binary.LittleEndian.Uint16(b[16:])); q != 0 {
		h.gain = float32(math.Pow(10, float64(q)/(20*256)))
	}
	if h.channels == 0 {
		return nil, fmt.Errorf("%w: no channels", ErrFormat)
	}
	family := b[18]
	if family == 0 {
		if h.channels > 2 {
			return nil, fmt.Errorf("%w: %d channels without a mapping", ErrFormat, h.channels)
		}
		h.streams, h.coupled = 1, h.channels-1
		h.mapping = orders[h.channels]
		h.layout = layouts[h.channels]
		return h, nil
	}
	if family == 3 {
		return nil, fmt.Errorf("%w: ambisonics with a matrix (mapping family 3)", ErrUnsupported)
	}
	if len(b) < 21+h.channels {
		return nil, fmt.Errorf("%w: the header is cut off", ErrFormat)
	}
	h.streams, h.coupled = int(b[19]), int(b[20])
	mapping := b[21 : 21+h.channels]
	if h.streams == 0 || h.coupled > h.streams || h.streams+h.coupled > 255 {
		return nil, fmt.Errorf("%w: %d streams, %d of them stereo", ErrFormat, h.streams, h.coupled)
	}
	for _, v := range mapping {
		if v != silentChannel && int(v) >= h.streams+h.coupled {
			return nil, fmt.Errorf("%w: a channel of a stream that is not there", ErrFormat)
		}
	}
	h.mapping = append([]uint8(nil), mapping...)
	if family == 1 {
		if h.channels > 8 {
			return nil, fmt.Errorf("%w: %d channels in mapping family 1", ErrFormat, h.channels)
		}
		h.layout = layouts[h.channels]
		for i, k := range orders[h.channels] {
			h.mapping[i] = mapping[k]
		}
	}
	// Other families have the same form and channels without known places.
	return h, nil
}
