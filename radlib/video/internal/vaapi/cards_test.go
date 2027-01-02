//go:build linux && (amd64 || arm64)

package vaapi

import (
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"
	"time"

	"git.radon.win/radon/radgo/internal/chelper"
	"git.radon.win/radon/radgo/radlib/media"
	"git.radon.win/radon/radgo/radlib/video"
	"git.radon.win/radon/radgo/radlib/video/internal/hwpic/hwtest"
)

// These tests are for computers whose cards decode video with VA-API. The kit
// that ../vkvideo/testdata/kit.sh packs has them too. They open no window.

// cardClips reads the clips of ../vkvideo with the sums of ffmpeg's frames.
func cardClips(t *testing.T) []*clip {
	t.Helper()
	b, err := os.ReadFile("../vkvideo/testdata/sums.txt")
	if err != nil {
		t.Fatal(err)
	}
	p, err := chelper.Start(chelper.Options{})
	if err != nil {
		t.Fatal(err)
	}
	defer p.Close()
	read := follow(p.NewBatch())
	var clips []*clip
	for l := range strings.Lines(string(b)) {
		f := strings.Fields(l)
		c := hwtest.Load(t, filepath.Join("../vkvideo", f[0]), nil, read)
		if c.Sums = f[1:]; len(c.Sums) != len(c.Shown) {
			t.Fatalf("%s: %d sums, %d frames", f[0], len(c.Sums), len(c.Shown))
		}
		clips = append(clips, c)
	}
	return clips
}

// TestCards decodes the clips on each card and compares every frame with
// ffmpeg's.
func TestCards(t *testing.T) {
	nodes := renderNodes()
	if len(nodes) == 0 {
		hwtest.Missing(t, "no graphics card")
	}
	tryCards(t, nodes, cardClips(t))
}

// The same over the fake with some of the clips, to try the test itself.
func TestCardsFake(t *testing.T) {
	f := newFake(t)
	f.use(t)
	tryCards(t, []string{node}, slices.DeleteFunc(cardClips(t), func(c *clip) bool {
		return !slices.ContainsFunc(f.clips, func(o *clip) bool {
			return o.Name == c.Name && o.Track.Codec == c.Track.Codec && o.Track.Codec != media.CodecH265 && o.Name != "gray.mp4"
		})
	}))
}

func tryCards(t *testing.T, nodes []string, clips []*clip) {
	old := plainFrames
	defer func() { plainFrames = old }()
	plainFrames = 0
	for _, n := range nodes {
		for _, keep := range []bool{false, true} {
			name := map[bool]string{false: "copied", true: "kept"}[keep]
			t.Run(filepath.Base(n)+"/"+name, func(t *testing.T) {
				draws(t, nodeNumber(n))
				good, kept, tried := 0, 0, 0
				for _, c := range clips {
					t.Run(string(c.Track.Codec)+"/"+c.Name, func(t *testing.T) {
						start := time.Now()
						d, err := Open(c.Track, Options{Nodes: []string{n}, KeepOnCard: keep, Log: func(s string) { fmt.Println("driver:", s) }})
						if errors.Is(err, ErrUnsupported) {
							t.Skip(err)
						}
						if err != nil {
							t.Fatal(err)
						}
						defer d.Close()
						opened := time.Since(start)
						tried++
						k, err := compareCard(t, d, c)
						if errors.Is(err, ErrUnsupported) {
							t.Skip(err)
						}
						if err != nil {
							t.Fatal(err)
						}
						if kept += k; !t.Failed() {
							good++
						}
						t.Logf("%s: opened in %v, %d frames in %v, %d on the card", d.Name(), opened.Round(time.Millisecond), len(c.Shown), (time.Since(start) - opened).Round(time.Millisecond), k)
					})
				}
				t.Logf("%s, %s: %d of %d clips were decoded right, %d frames stayed on the card", n, name, good, len(clips), kept)
				if tried == 0 {
					hwtest.Missing(t, "the card decodes none of the clips")
				}
			})
		}
	}
}

// compareCard decodes a clip and names the frames that aren't ffmpeg's. It
// returns how many were on the card.
func compareCard(t *testing.T, d *Decoder, c *clip) (kept int, err error) {
	n, grain := 0, false
	var wrong []int
	take := func(frames []*video.Frame, err error) error {
		for _, f := range frames {
			if _, ok := SharedOf(f); ok {
				kept++
			}
			if n < len(c.Sums) && hwtest.Sum(t, f)[:8] != c.Sums[n] {
				wrong = append(wrong, n)
			}
			n++
			f.Release()
		}
		for _, j := range d.flying {
			grain = grain || j.surfaces[1] != nil
		}
		return err
	}
	for i, p := range c.Packets {
		if err := take(d.Decode(p)); err != nil {
			return kept, fmt.Errorf("packet %d: %w", i, err)
		}
	}
	if err := take(d.Drain()); err != nil {
		return kept, err
	}
	if n != len(c.Sums) {
		t.Errorf("%d frames, not %d", n, len(c.Sums))
	}
	switch {
	case len(wrong) == 0:
	case grain:
		// Decoders may make the grain in a way of their own.
		t.Logf("NOTE: the card's film grain isn't ffmpeg's in %d of %d frames", len(wrong), n)
	default:
		t.Errorf("wrong frames: %v of %d", wrong, n)
	}
	return kept, nil
}
