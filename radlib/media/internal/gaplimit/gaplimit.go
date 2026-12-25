// Package gaplimit limits what the audio decoders make up where the times of
// a file have a gap. A packet of a few bytes can ask for 2^20 samples per
// channel, some 22 s, so without a limit 1 MB of them is days of sound.
//
// The samples that may be filled in, counted over all channels, are 2^28
// (47 minutes of stereo at 48 kHz) and 1,024 more for each byte of the input
// read so far. Ordinary packets can give as much: 120 ms of Opus take a few
// bytes. Real recordings with pauses stay far below. At 6 kbit/s, about the
// least there is for speech, a byte is 64 samples, so 15 of every 16 seconds
// could be gaps.
package gaplimit

const (
	free    = 1 << 28
	perByte = 1 << 10
)

// Limit counts for one decoder. The zero value is ready for use.
type Limit struct {
	end    int64 // how far into the input a packet reached
	data   int64 // the data of all packets, for when their place is not known
	filled int64
}

// Read counts a packet of n bytes at the offset pos of the input, which is
// below 0 when it is not known.
func (l *Limit) Read(pos int64, n int) {
	l.data += int64(n)
	if pos >= 0 {
		l.end = max(l.end, pos+int64(n))
	}
}

// Fill reports whether n more samples of each channel may be filled in, and
// counts them if so.
func (l *Limit) Fill(n int64, channels int) bool {
	read := min(max(l.end, l.data), 1<<50)
	total := l.filled + n*int64(channels)
	if total > free+perByte*read {
		return false
	}
	l.filled = total
	return true
}

// Reset forgets what was filled in, for a seek: it is filled in again.
func (l *Limit) Reset() { l.filled = 0 }
