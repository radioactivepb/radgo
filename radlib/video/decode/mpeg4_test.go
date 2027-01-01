package decode_test

import (
	"bytes"
	"testing"
	"time"

	"git.radon.win/radon/radgo/radlib/media"
	"git.radon.win/radon/radgo/radlib/video"
	"git.radon.win/radon/radgo/radlib/video/decode"
)

// Xvid and DivX put a B frame into the packet of the frame before it, because
// Video for Windows wants a picture back for each packet, and a packet
// without a picture where the B frame was.
func TestPackedXvid(t *testing.T) {
	f := load(t, clip{name: "xvid.avi", size: fixed(160, 96)})
	packed, empty := 0, 0
	for _, p := range f.packets {
		switch n := bytes.Count(p.Data, []byte{0, 0, 1, 0xb6}); {
		case n == 2:
			packed++
		case len(p.Data) < 10:
			empty++
		}
	}
	if packed < 3 || empty != packed {
		t.Fatalf("%d packed packets and %d empty ones", packed, empty)
	}
	checkByOrder(t, f.track, f.packets, f.sums)
}

// Others leave them in the order in which they are decoded. AVI has no times for
// B frames, only that order: the frames must still come out in the order
// shown, one at each time, with the key frames where they are shown.
func TestMPEG4WithoutTimes(t *testing.T) {
	f := load(t, clip{name: "mpeg4.mkv", size: fixed(160, 96), lower: true})
	for i := range f.packets {
		f.packets[i].PTS = int64(i) * f.packets[0].Duration
	}
	checkByOrder(t, f.track, f.packets, f.sums)
}

// Files without times are decoded from each of their key frames on. B frames
// that need the frame before are left out, and those after them still come at
// the time they have when the file is played from its start.
func TestMPEG4FromKeyFrames(t *testing.T) {
	for _, name := range []string{"xvid.avi", "mpeg4.mkv"} {
		t.Run(name, func(t *testing.T) {
			f := load(t, clip{name: name, size: fixed(160, 96)})
			for i := range f.packets {
				f.packets[i].PTS = int64(i) * max(1, f.packets[0].Duration)
			}
			for _, from := range f.keys() {
				n := from
				got := func(v *video.Frame) {
					defer v.Release()
					for n < len(f.sums) && media.ToDuration(f.packets[n].PTS, f.track.Timescale) < v.Time {
						n++
					}
					if s := sum(t, v); n == len(f.sums) || s != f.sums[n] {
						t.Errorf("from packet %d: at %v picture of frame %s, want %d", from, v.Time, find(f.sums, s), n)
					}
					n++
				}
				d, err := decode.Open(f.track, nil)
				if err != nil {
					t.Fatal(err)
				}
				feed(t, d, f.packets[from:], got)
				drain(t, d, got)
				d.Close()
				if n != len(f.sums) {
					t.Errorf("from packet %d: it ends at frame %d of %d", from, n, len(f.sums))
				}
			}
		})
	}
}

// checkByOrder decodes packets whose times say only their order.
func checkByOrder(t *testing.T, track media.Track, packets []media.Packet, sums []string) {
	t.Helper()
	d, err := decode.Open(track, nil)
	if err != nil {
		t.Fatal(err)
	}
	defer d.Close()
	n, keys := 0, 0
	got := func(v *video.Frame) {
		defer v.Release()
		if n >= len(sums) {
			t.Fatalf("more than %d frames", len(sums))
		}
		if want := media.ToDuration(packets[n].PTS, track.Timescale); max(v.Time-want, want-v.Time) > time.Microsecond {
			t.Errorf("frame %d: time %v, want %v", n, v.Time, want)
		}
		if s := sum(t, v); s != sums[n] {
			t.Errorf("frame %d: picture of frame %s", n, find(sums, s))
		}
		if v.Key {
			keys++
		}
		n++
	}
	feed(t, d, packets, got)
	drain(t, d, got)
	want := 0
	for _, p := range packets {
		if p.Key {
			want++
		}
	}
	if n != len(sums) || keys != want || keys < 2 {
		t.Errorf("%d frames, %d of them key frames, want %d and %d", n, keys, len(sums), want)
	}
}
