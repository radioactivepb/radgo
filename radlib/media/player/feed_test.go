package player

import (
	"testing"
	"time"

	"git.radon.win/radon/radgo/radlib/media"
)

// crowd is a file whose packets all lie at the same moment.
type crowd struct{ n int }

func (c *crowd) Tracks() []media.Track {
	return []media.Track{{ID: 1, Kind: media.KindVideo, Timescale: 1000}, {ID: 2, Kind: media.KindAudio, Timescale: 1000}}
}

func (c *crowd) ReadPacket() (media.Packet, error) {
	c.n++
	return media.Packet{Track: 1}, nil
}

// Reading ahead stops at a number of packets even if they have no data.
func TestFeedEmptyPackets(t *testing.T) {
	const most = 200_000
	d := new(crowd)
	f := newFeed(d)
	f.add(d.Tracks()[0])
	f.add(d.Tracks()[1])
	f.resume()
	stopped := false
	for end := time.Now().Add(20 * time.Second); !stopped && time.Now().Before(end); time.Sleep(time.Millisecond) {
		f.io.Lock()
		f.mu.Lock()
		stopped = !f.wants() || d.n > 2*most
		f.mu.Unlock()
		f.io.Unlock()
	}
	f.close()
	if !stopped || d.n > most {
		t.Errorf("%d packets were read, at most %d should be", d.n, most)
	}
	for _, l := range f.lanes {
		l.clear()
	}
	if f.bytes != 0 {
		t.Errorf("%d bytes are left of no packets", f.bytes)
	}
}
