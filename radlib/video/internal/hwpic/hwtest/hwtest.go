// Package hwtest has what the tests of the graphics cards' decoders share: clips
// with the pictures that ffmpeg makes of them, for a fake driver to give out.
package hwtest

import (
	"bytes"
	"crypto/md5"
	"encoding/binary"
	"errors"
	"fmt"
	"io"
	"os"
	"os/exec"
	"path/filepath"
	"slices"
	"strings"
	"testing"

	"git.radon.win/radon/radgo/radlib/media"
	"git.radon.win/radon/radgo/radlib/media/matroska"
	"git.radon.win/radon/radgo/radlib/media/mp4"
	"git.radon.win/radon/radgo/radlib/video"
	"git.radon.win/radon/radgo/radlib/video/internal/hwpic"
	"git.radon.win/radon/radgo/radlib/video/internal/streamtest"
)

// Clip is a file with the pictures that ffmpeg makes of it.
type Clip struct {
	Name    string
	Track   media.Track
	Packets []media.Packet
	Shown   []media.Packet // in the order shown
	Sums    []string       // of the frames in that order
	Pics    []Picture
}

// Picture is a coded picture for a fake driver, as its C code reads it.
type Picture struct {
	Hash       uint64 // of its bitstream
	X, Y, W, H uint32 // where it is in the coded picture
	Bits       uint32
	Field      uint32 // 1 for the upper one, 2 for the lower, 0 for a frame
	Missing    uint32 // 1 if it isn't shown, so nobody knows it
	_          uint32
	Offset     uint64 // in the data
}

// Step is a decoder's hwpic.Step.
type Step struct {
	Pic    *Pic
	Events []hwpic.Event
}

// Pic is what a decoder knows about a picture.
type Pic struct {
	Frame uint64
	Look  *hwpic.Look
	Bits  int
	Field uint8
	Hash  uint64 // of the bitstream, as the fake driver makes it
}

// Follower is what follows a stream in a decoder.
type Follower struct {
	Next  func(media.Packet) ([]Step, error)
	Drain func() []Step
}

// Hash is where a hash begins.
const Hash = 14695981039346656037

// Add adds bytes to a hash.
func Add(h uint64, b []byte) uint64 {
	for _, x := range b {
		h = (h ^ uint64(x)) * 1099511628211
	}
	return h
}

// Missing skips a test that needs something that isn't installed, unless the
// environment says that all is.
func Missing(t testing.TB, what string) {
	t.Helper()
	if os.Getenv("RADLIB_VIDEO_TEST") == "need" {
		t.Fatal(what)
	}
	t.Skip(what)
}

// ReadFile returns the track and the packets of a clip.
func ReadFile(t testing.TB, path string) (media.Track, []media.Packet) {
	t.Helper()
	b, err := os.ReadFile(path)
	if err != nil {
		t.Fatal(err)
	}
	if strings.HasSuffix(path, ".ivf") {
		data, err := streamtest.IVF(b)
		if err != nil {
			t.Fatal(err)
		}
		k := media.Track{Kind: media.KindVideo, Codec: media.CodecVP9, Timescale: 30}
		if string(b[8:12]) == "AV01" {
			k.Codec = media.CodecAV1
		}
		var ps []media.Packet
		for i, d := range data {
			ps = append(ps, media.Packet{PTS: int64(i), DTS: int64(i), Duration: 1, Data: d})
		}
		return k, ps
	}
	var r media.Demuxer
	if strings.HasSuffix(path, ".mp4") {
		r, err = mp4.NewReader(bytes.NewReader(b))
	} else {
		r, err = matroska.NewReader(bytes.NewReader(b))
	}
	if err != nil {
		t.Fatal(err)
	}
	var ps []media.Packet
	for {
		p, err := r.ReadPacket()
		if err == io.EOF {
			return r.Tracks()[0], ps
		}
		if err != nil {
			t.Fatal(err)
		}
		p.Data = bytes.Clone(p.Data)
		ps = append(ps, p)
	}
}

// Load reads a clip and appends its pictures to data. If data is nil it only
// finds out what is shown, which takes no ffmpeg.
func Load(t testing.TB, path string, data *bytes.Buffer, follow func(media.Track) (Follower, error)) *Clip {
	t.Helper()
	c := &Clip{Name: filepath.Base(path)}
	c.Track, c.Packets = ReadFile(t, path)
	k, err := follow(c.Track)
	if err != nil {
		t.Fatal(err)
	}
	type shot struct {
		frame uint64
		look  *hwpic.Look
		size  int
	}
	at := map[uint64][]int{} // frame to its pictures
	looks := map[uint64]*hwpic.Look{}
	packet := map[uint64]media.Packet{}
	var order []shot
	do := func(steps []Step, p media.Packet) {
		for _, s := range steps {
			if v := s.Pic; v != nil {
				r := v.Look.Crop
				at[v.Frame] = append(at[v.Frame], len(c.Pics))
				looks[v.Frame], packet[v.Frame] = v.Look, p
				c.Pics = append(c.Pics, Picture{
					Hash: v.Hash, X: uint32(r.Min.X), Y: uint32(r.Min.Y), W: uint32(r.Dx()), H: uint32(r.Dy()), Bits: uint32(v.Bits),
					Field: uint32(v.Field), Missing: 1,
				})
			}
			for _, e := range s.Events {
				if e.Show {
					q := packet[e.Frame]
					if e.At != nil {
						q = *e.At
					}
					q.Data = nil
					c.Shown = append(c.Shown, q)
					order = append(order, shot{frame: e.Frame, look: looks[e.Frame]})
				}
			}
		}
	}
	for _, p := range c.Packets {
		steps, err := k.Next(p)
		if err != nil {
			t.Fatalf("%s: %v", c.Name, err)
		}
		do(steps, p)
	}
	do(k.Drain(), media.Packet{})
	if data == nil {
		return c
	}
	decoder := []string{"-v", "error"}
	if c.Track.Codec == media.CodecVP9 {
		decoder = append(decoder, "-c:v", "libvpx-vp9") // ffmpeg's own shows every layer of a picture
	}
	raw := FFmpeg(t, append(decoder, "-i", path, "-noautoscale", "-fps_mode", "passthrough", "-f", "rawvideo", "-")...)
	wide := 1
	if c.Pics[0].Bits > 8 {
		wide = 2
	}
	for _, s := range order {
		w, h := s.look.Crop.Dx(), s.look.Crop.Dy()
		size, cw, ch := w*h*wide, (w+1)/2, (h+1)/2
		half := cw * ch * wide
		if !s.look.Gray || c.Track.Codec == media.CodecH264 { // ffmpeg adds gray chroma there
			size += 2 * half
		}
		if len(raw) < size {
			t.Fatalf("%s: ffmpeg gives fewer than %d frames", c.Name, len(order))
		}
		for _, i := range at[s.frame] {
			c.Pics[i].Missing, c.Pics[i].Offset = 0, uint64(data.Len())
		}
		// NV12 or P010, as the card has it.
		pic := bytes.Clone(raw[:w*h*wide])
		for i := 0; i < half; i += wide {
			if s.look.Gray {
				pic = append(pic, make([]byte, 2*wide)...) // what drivers leave there is nobody's business
				continue
			}
			u := raw[w*h*wide:]
			pic = append(append(pic, u[i:i+wide]...), u[half+i:half+i+wide]...)
		}
		if wide == 2 {
			for i := 0; i < len(pic); i += 2 {
				binary.LittleEndian.PutUint16(pic[i:], binary.LittleEndian.Uint16(pic[i:])<<6)
			}
		}
		data.Write(pic)
		if s.look.Gray {
			pic = pic[:w*h*wide]
			if wide == 2 { // there is no gray format for it
				for range cw * ch * 2 {
					pic = append(pic, 0, 0x80)
				}
			}
		}
		c.Sums = append(c.Sums, fmt.Sprintf("%x", md5.Sum(pic)))
		raw = raw[size:]
	}
	if len(raw) > 0 {
		t.Fatalf("%s: ffmpeg gives more than %d frames", c.Name, len(order))
	}
	return c
}

// FFmpeg runs ffmpeg and returns what it prints.
func FFmpeg(t testing.TB, args ...string) []byte {
	t.Helper()
	path, err := exec.LookPath("ffmpeg")
	if err != nil {
		Missing(t, "no ffmpeg")
	}
	var out, errs bytes.Buffer
	c := exec.Command(path, args...)
	c.Stdout, c.Stderr = &out, &errs
	if err := c.Run(); err != nil {
		t.Fatalf("ffmpeg %q: %v\n%s", args, err, errs.Bytes())
	}
	return out.Bytes()
}

// Sum returns a sum of the samples of a frame.
func Sum(t testing.TB, f *video.Frame) string {
	t.Helper()
	if err := errors.Join(f.Load(), f.Check()); err != nil {
		t.Fatal(err)
	}
	h := md5.New()
	for i := range f.Format.Planes() {
		n, rows := f.Format.PlaneSize(i, f.Width, f.Height)
		for y := range rows {
			h.Write(f.Planes[i][y*f.Stride[i]:][:n])
		}
	}
	return fmt.Sprintf("%x", h.Sum(nil))
}

// Decoder is what the decoders have in common.
type Decoder interface {
	Decode(media.Packet) ([]*video.Frame, error)
	Drain() ([]*video.Frame, error)
}

// Play decodes packets and compares what comes with the frames of the clip
// that they have, in order.
func Play(t *testing.T, d Decoder, c *Clip, packets []media.Packet) {
	t.Helper()
	var want []int
	for i, s := range c.Shown {
		if slices.ContainsFunc(packets, func(p media.Packet) bool { return p.PTS == s.PTS && !p.Discard }) {
			want = append(want, i)
		}
	}
	take := func(frames []*video.Frame, err error) {
		t.Helper()
		if err != nil {
			t.Fatal(err)
		}
		for _, f := range frames {
			if len(want) == 0 {
				t.Fatal("too many frames")
			}
			i := want[0]
			want = want[1:]
			if at := media.ToDuration(c.Shown[i].PTS, c.Track.Timescale); f.Time != at {
				t.Errorf("frame %d has the time %v, not %v", i, f.Time, at)
			}
			// Both clips of package h264 have the lower field first.
			top := c.Name == "h264-tv.mp4"
			if tv := top || c.Name == "tff.mp4" || c.Name == "bff.mp4"; !strings.HasPrefix(c.Name, "fields") && (f.Interlaced != tv || f.TopFirst != top) {
				t.Errorf("frame %d: interlaced %v, top first %v", i, f.Interlaced, f.TopFirst)
			}
			if s := Sum(t, f); s != c.Sums[i] {
				t.Errorf("frame %d is wrong (it is frame %d)", i, slices.Index(c.Sums, s))
			}
			f.Release()
		}
	}
	for _, p := range packets {
		take(d.Decode(p))
	}
	take(d.Drain())
	if len(want) > 0 {
		t.Errorf("frames %v didn't come", want)
	}
}

const shared = "../../decode/testdata/"

// Paths, from the directory of a decoder, are the clips: those of package h264 that video.Frame has a
// format for, and those of package decode.
var Paths = []string{
	"../h264/testdata/pyramid.mp4", "../h264/testdata/refs.mp4", "../h264/testdata/opengop.mp4", "../h264/testdata/tff.mp4",
	"../h264/testdata/bff.mp4", "../h264/testdata/fakeinterlaced.mp4", "../h264/testdata/crop.mp4", "../h264/testdata/slices.mp4",
	"../h264/testdata/high10.mp4", "../h264/testdata/gray.mp4", "../h264/testdata/vui.mp4", "../h264/testdata/baseline.mp4",
	"../h264/testdata/fields-0.mp4", "../h264/testdata/fields-1.mp4", "../h264/testdata/fields-2.mp4",
	shared + "h264.mp4", shared + "h264-whole.mp4", shared + "h264-full.mp4", shared + "h264-sizes.mp4",
	shared + "h264-tv.mp4",
	"../h265/testdata/opengop.mp4", "../h265/testdata/idr.mp4", "../h265/testdata/slices.mp4", "../h265/testdata/weighted.mp4",
	"../h265/testdata/scaling.mp4", "../h265/testdata/lists.mp4", "../h265/testdata/main10.mp4", "../h265/testdata/hd.mp4",
	"../h265/testdata/field.mp4", "../h265/testdata/layers.mp4", "../h265/testdata/refresh.mp4",
	shared + "h265.mp4", shared + "h265-full.mp4", shared + "h265-10.mp4",
	shared + "h265-fields-tff.mp4", shared + "h265-fields-bff.mp4",
	"../vp9/testdata/altref.ivf", "../vp9/testdata/intraonly.ivf", "../vp9/testdata/lossless.ivf", "../vp9/testdata/resize.ivf",
	"../vp9/testdata/roi.ivf", "../vp9/testdata/svc.ivf", "../vp9/testdata/tiles.ivf", shared + "vp9.webm", shared + "vp9-10.mp4",
	"../av1hdr/testdata/10bit.ivf", "../av1hdr/testdata/altref.ivf", "../av1hdr/testdata/fwdkf.ivf", "../av1hdr/testdata/grain.ivf",
	"../av1hdr/testdata/qm.ivf", "../av1hdr/testdata/resize.ivf", "../av1hdr/testdata/screen.ivf", "../av1hdr/testdata/sframe.ivf",
	"../av1hdr/testdata/still.ivf", "../av1hdr/testdata/superres.ivf", "../av1hdr/testdata/svc.ivf", "../av1hdr/testdata/svt.ivf",
	"../av1hdr/testdata/tiles.ivf", "../av1hdr/testdata/timing.ivf", "../av1hdr/testdata/svtodd.ivf", "../av1hdr/testdata/grainref.ivf", shared + "av1.mp4",
}

// Write writes the pictures of clips and data to a file, for a fake driver.
func Write(path string, clips []*Clip, data []byte) error {
	var pics []Picture
	for _, c := range clips {
		pics = append(pics, c.Pics...)
	}
	var file bytes.Buffer
	binary.Write(&file, binary.NativeEndian, []uint64{uint64(len(pics)), uint64(len(data))})
	binary.Write(&file, binary.NativeEndian, pics)
	file.Write(data)
	return os.WriteFile(path, file.Bytes(), 0o666)
}
