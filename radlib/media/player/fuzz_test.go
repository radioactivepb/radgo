package player

import (
	"bytes"
	"os"
	"path/filepath"
	"testing"

	"git.radon.win/radon/radgo/radlib/media"
	"git.radon.win/radon/radgo/radlib/media/audio"
	"git.radon.win/radon/radgo/radlib/video/decode"
)

// FuzzFile reads a stranger's file the way Open does, without the threads:
// the container, then every track through the decoder that the player would
// give it.
func FuzzFile(f *testing.F) {
	for _, pattern := range []string{"../*/testdata/*", "../../video/*/testdata/*"} {
		names, err := filepath.Glob(pattern)
		if err != nil {
			f.Fatal(err)
		}
		for _, name := range names {
			switch filepath.Ext(name) {
			case ".md", ".sh", ".txt", ".gz", "":
				continue
			}
			if st, err := os.Stat(name); err != nil || st.IsDir() {
				continue
			}
			data, err := os.ReadFile(name)
			if err != nil {
				f.Fatal(err)
			}
			f.Add(data[:min(len(data), 16<<10)])
		}
	}
	sound := func(d audio.Decoder) {
		d.Format()
		buf := make([]float32, 4096)
		read := func() {
			for range 50 {
				if _, err := d.ReadFloat32(buf); err != nil {
					break
				}
			}
		}
		read()
		d.Length()
		if d.SeekFrame(100) == nil {
			read()
		}
	}
	f.Fuzz(func(t *testing.T, data []byte) {
		head := data[:min(len(data), headSize)]
		c, err := openContainer(head, bytes.NewReader(data))
		if err != nil {
			return
		}
		if c == nil {
			if d, err := openSoundFile(head, bytes.NewReader(data)); err == nil && d.Format().Channels > 0 && d.Format().Channels <= 16 {
				sound(d)
			}
			return
		}
		video := map[int]*decode.Decoder{}
		for _, tr := range c.Tracks() {
			switch tr.Kind {
			case media.KindAudio:
				if d, err := openSoundTrack(c, tr); err == nil {
					sound(d)
				}
				// The track reader has moved c.
				if s, ok := c.(media.Seeker); ok {
					s.Seek(0, 0)
				}
			case media.KindVideo:
				if len(video) < 2 {
					if d, err := decode.Open(tr, &decode.Options{OnlySoftware: true, MaxPixels: 1 << 19}); err == nil {
						video[tr.ID] = d
						defer d.Close()
					}
				}
			}
		}
		release := func(id int, p media.Packet) {
			frames, _ := video[id].Decode(p)
			for _, fr := range frames {
				fr.Release()
			}
		}
		for range 60 {
			p, err := c.ReadPacket()
			if err != nil {
				break
			}
			if video[p.Track] != nil {
				release(p.Track, p)
			}
		}
		for _, d := range video {
			frames, _ := d.Drain()
			for _, fr := range frames {
				fr.Release()
			}
		}
	})
}
