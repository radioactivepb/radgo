package wavpack

import (
	"bytes"
	"encoding/binary"
	"errors"
	"io"
	"testing"

	"git.radon.win/radon/radgo/radlib/media"
	"git.radon.win/radon/radgo/radlib/media/audio"
)

// silentBlock is a stereo block of silence with 16 terms, followed by the
// parts in more. It takes 74 bytes and may hold any number of frames.
func silentBlock(index, total, frames int) []byte {
	le := binary.LittleEndian
	p := []byte{idTerms, 8}
	for range maxTerms {
		p = append(p, 18+5)
	}
	p = append(p, idEntropy, 6)
	p = append(p, make([]byte, 12)...)
	// A run of zeros in Elias' code: n ones, a zero, n-1 bits.
	run, n := uint32(2*frames+1), 0
	for run>>n != 0 {
		n++
	}
	p = append(p, idWV, 4)
	p = le.AppendUint64(p, 1<<n-1|uint64(run&^(1<<(n-1)))<<(n+1))
	crc := ^uint32(0)
	for range frames {
		crc *= 9
	}
	return append(emptyBlock(index, total, frames, crc, len(p)), p...)
}

// emptyBlock is the header of a stereo block with size bytes of parts.
func emptyBlock(index, total, frames int, crc uint32, size int) []byte {
	le := binary.LittleEndian
	b := append([]byte("wvpk"), make([]byte, headerSize-4)...)
	le.PutUint32(b[4:], uint32(headerSize-8+size))
	le.PutUint16(b[8:], 0x410)
	le.PutUint32(b[12:], uint32(total))
	le.PutUint32(b[16:], uint32(index))
	le.PutUint32(b[20:], uint32(frames))
	le.PutUint32(b[24:], 1|initialBlock|finalBlock|10<<rateShift) // 48000 Hz
	le.PutUint32(b[28:], crc)
	return b
}

// drain reads r to its end and returns the frames and the reports of damage.
func drain(t *testing.T, r *Reader) (frames, damaged int) {
	t.Helper()
	buf := make([]float32, 8192)
	for {
		n, err := r.ReadFloat32(buf)
		frames += n / r.Format().Channels
		switch {
		case errors.Is(err, audio.ErrDamaged):
			damaged++
		case err == io.EOF:
			return frames, damaged
		case err != nil:
			t.Fatal(err)
		}
		if damaged > 1000 || frames > 1<<24 {
			t.Fatal("no end in sight:", frames, "frames,", damaged, "reports")
		}
	}
}

// A block may hold any number of checksums. Summing the block from its start
// for each of them took time with the square of its size: minutes for the
// 1.2 MB here.
func TestManyChecksums(t *testing.T) {
	const n = 300000
	sum, summed := ^uint32(0), 0
	b := emptyBlock(0, 1, 1, 0, 4*n)
	add := func() {
		for ; summed < len(b); summed += 2 {
			sum = sum*3 + uint32(b[summed]) + uint32(b[summed+1])<<8
		}
	}
	for range n {
		add()
		s := sum ^ sum>>16
		b = append(b, idChecksum, 1, byte(s), byte(s>>8))
	}
	if err := parts(b, true, func(byte, []byte) error { return nil }); err != nil {
		t.Fatal(err)
	}
	b[len(b)-1]++
	if err := parts(b, true, func(byte, []byte) error { return nil }); err == nil {
		t.Error("a wrong checksum behind right ones passed")
	}
}

// Blocks that each begin one frame behind the last cost a whole block to
// decode and give one frame. They are damage.
func TestOverlappingBlocks(t *testing.T) {
	const size, count = 1 << 14, 2000
	var file []byte
	for i := range count {
		file = append(file, silentBlock(i, count+size, size)...)
	}
	r, err := NewReader(bytes.NewReader(file), nil)
	if err != nil {
		t.Fatal(err)
	}
	// The first block, and nothing of those that reach behind it.
	if n, damaged := drain(t, r); n != size || damaged != 1 {
		t.Error("gave", n, "frames with", damaged, "reports, want", size, "and 1")
	}
	// A seek may go to a block that reaches behind others, and then gives
	// that one only.
	if err := r.SeekFrame(100); err != nil {
		t.Fatal(err)
	}
	if n, damaged := drain(t, r); n < size-100 || n > size || damaged > 1 {
		t.Error("after a seek it gave", n, "frames with", damaged, "reports")
	}
}

// Places for seeking are thinned out also when the blocks hold one frame.
func TestManyPlaces(t *testing.T) {
	var file []byte
	const count = 3 * maxIndex
	for i := range count {
		file = append(file, silentBlock(i, count, 1)...)
	}
	r, err := NewReader(bytes.NewReader(file), nil)
	if err != nil {
		t.Fatal(err)
	}
	if n, damaged := drain(t, r); n != count || damaged != 0 {
		t.Fatal("gave", n, "frames with", damaged, "reports")
	}
	if n := len(r.main.places); n > maxIndex {
		t.Error("kept", n, "places, more than", maxIndex)
	}
	if err := r.SeekFrame(count - 10); err != nil {
		t.Fatal(err)
	}
	if n, damaged := drain(t, r); n != 10 || damaged != 0 {
		t.Error("after a seek it gave", n, "frames with", damaged, "reports")
	}
}

// shortPackets is a track whose packets each hold a block of the most frames.
// They say that they are duration frames long. Those that bad names have a
// wrong checksum.
type shortPackets struct {
	n, of, duration int
	bad             func(n int) bool
}

func (p *shortPackets) Tracks() []media.Track {
	return []media.Track{{ID: 1, Kind: media.KindAudio, Codec: codecID, SampleRate: 48000, Channels: 2, Timescale: 48000, CodecPrivate: []byte{0x10, 4}}}
}

func (p *shortPackets) ReadPacket() (media.Packet, error) {
	if p.n == p.of {
		return media.Packet{}, io.EOF
	}
	p.n++
	// A packet holds the frames, the flags, the checksum and the parts.
	b := silentBlock(0, 0, maxFrames)
	data := append(append(bytes.Clone(b[20:24]), b[24:headerSize]...), b[headerSize:]...)
	if p.bad != nil && p.bad(p.n) {
		data[8]++
	}
	return media.Packet{Track: 1, PTS: int64(p.n-1) * int64(p.duration), Duration: int64(p.duration), Pos: -1, Data: data}, nil
}

func TestShortPackets(t *testing.T) {
	d := &shortPackets{of: 1000, duration: 1}
	r, err := NewTrackReader(d, 0, nil)
	if err != nil {
		t.Fatal(err)
	}
	n, damaged := drain(t, r)
	if damaged != 1 || n != 1000 {
		t.Error("gave", n, "frames with", damaged, "reports, want 1000 and 1")
	}
	if r.owed > maxOwed+maxFrames {
		t.Error("decoded", r.owed, "frames more than given")
	}
}

// A long stretch of damaged sound does not use up what may be decoded beyond
// what is given: its silence counts.
func TestDamagedStretch(t *testing.T) {
	const of = 24
	// Two stretches. The second is reported only if a packet between them
	// was decoded.
	bad := func(n int) bool { return n > 1 && n <= 20 || n == 23 }
	r, err := NewTrackReader(&shortPackets{of: of, duration: maxFrames, bad: bad}, 0, nil)
	if err != nil {
		t.Fatal(err)
	}
	if n, damaged := drain(t, r); n != of*maxFrames || damaged != 2 {
		t.Error("gave", n, "frames with", damaged, "reports, want", of*maxFrames, "and 2")
	}
}
