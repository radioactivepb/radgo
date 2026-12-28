// Package corechan reads the channel layout of Apple's audio files: the
// "chan" chunk of CAF and the "CHAN" chunk of AIFF, which hold an
// AudioChannelLayout of Core Audio.
package corechan

import (
	"encoding/binary"

	"git.radon.win/radon/radgo/radlib/media/audio"
)

// MaxSize is how much of a chunk is of use: the header and as many channel
// descriptions as a layout has positions.
const MaxSize = 12 + 20*18

// Layout tags, AudioChannelLayoutTag: a number in the upper half, the
// count of channels in the lower.
const (
	useDescriptions = 0
	useBitmap       = 1 << 16
	mono            = 100<<16 | 1
	stereo          = 101<<16 | 2
	quadraphonic    = 108<<16 | 4 // L R Ls Rs
	mpeg30A         = 113<<16 | 3 // L R C
	mpeg50A         = 117<<16 | 5 // L R C Ls Rs
	mpeg51A         = 121<<16 | 6 // L R C LFE Ls Rs
)

// Layout returns the layout that the body of a chunk gives a stream of so
// many channels, and false if it says nothing that audio.Layout can: an
// order of the channels other than that of the speaker bits, or a tag that
// is not one of the common ones.
func Layout(b []byte, channels int) (audio.Layout, bool) {
	be := binary.BigEndian
	if len(b) < 12 || channels < 1 || channels > 18 {
		return 0, false
	}
	var l audio.Layout
	switch be.Uint32(b) {
	case useDescriptions:
		if int64(be.Uint32(b[8:])) != int64(channels) || len(b) < 12+20*channels {
			return 0, false
		}
		// The labels 1 to 18 are the positions in the order of the bits.
		last := uint32(0)
		for i := range channels {
			label := be.Uint32(b[12+20*i:])
			if label <= last || label > 18 {
				return 0, false
			}
			last = label
			l |= 1 << (label - 1)
		}
	case useBitmap:
		l = audio.Layout(be.Uint32(b[4:]) & (1<<18 - 1))
	case mono:
		l = audio.Mono
	case stereo:
		l = audio.Stereo
	case quadraphonic:
		l = audio.Quad
	case mpeg30A:
		l = audio.Stereo | audio.FrontCenter
	case mpeg50A:
		l = audio.Surround50
	case mpeg51A:
		l = audio.Surround51
	}
	if l.Channels() != channels {
		return 0, false
	}
	return l, true
}
