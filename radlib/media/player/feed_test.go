package player

import (
	"testing"
	"time"

	"git.radon.win/radon/radgo/radlib/media"
)

// crowd is a file whose packets all lie at the same moment.
type crowd struct {
	n          int
	additional []byte
}

func (c *crowd) Tracks() []media.Track {
	return []media.Track{{ID: 1, Kind: media.KindVideo, Timescale: 1000}, {ID: 2, Kind: media.KindAudio, Timescale: 1000}}
}

func (c *crowd) ReadPacket() (media.Packet, error) {
	c.n++
	return media.Packet{Track: 1, Additional: c.additional}, nil
}

// Reading ahead stops at a number of bytes even if the packets have no data, or
// have it beside what is decoded.
func TestFeedEmptyPackets(t *testing.T) {
	for _, c := range []struct {
		name string
		d    *crowd
		most int
	}{
		{"empty", &crowd{}, 200_000},
		{"additional", &crowd{additional: make([]byte, 1<<20)}, 48},
	} {
		f := newFeed(c.d)
		f.add(c.d.Tracks()[0])
		f.add(c.d.Tracks()[1])
		f.resume()
		stopped := false
		for end := time.Now().Add(20 * time.Second); !stopped && time.Now().Before(end); time.Sleep(time.Millisecond) {
			f.io.Lock()
			f.mu.Lock()
			stopped = !f.wants() || c.d.n > 2*c.most
			f.mu.Unlock()
			f.io.Unlock()
		}
		f.close()
		if !stopped || c.d.n > c.most {
			t.Errorf("%s: %d packets were read, at most %d should be", c.name, c.d.n, c.most)
		}
		for _, l := range f.lanes {
			l.clear()
		}
		if f.bytes != 0 {
			t.Errorf("%s: %d bytes are left of no packets", c.name, f.bytes)
		}
	}
}
