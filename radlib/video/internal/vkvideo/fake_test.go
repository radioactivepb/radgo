//go:build linux && (amd64 || arm64)

package vkvideo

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
	"runtime"
	"slices"
	"strings"
	"sync"
	"testing"
	"time"

	"git.radon.win/radon/radgo/radlib/media"
	"git.radon.win/radon/radgo/radlib/media/matroska"
	"git.radon.win/radon/radgo/radlib/media/mp4"
	"git.radon.win/radon/radgo/radlib/video"
	"git.radon.win/radon/radgo/radlib/video/internal/hwpic"
	"git.radon.win/radon/radgo/radlib/video/internal/streamtest"
)

// These tests run the decoder over testdata/fakevideo.c, a Vulkan layer that
// gives a driver without a video unit one that seems to decode. They show that
// all calls are right and in order, that each picture gets its own bitstream
// and that it comes out where and when it should; not that a real card decodes.

// clip is a file with the pictures that ffmpeg makes of it.
type clip struct {
	name    string
	track   media.Track
	packets []media.Packet
	shown   []media.Packet // in the order shown
	sums    []string       // of the frames in that order
	pics    []fakePicture
}

type fakePicture struct {
	hash       uint64
	x, y, w, h uint32
	bits       uint32
	field      uint32
	missing    uint32
	_          uint32
	offset     uint64
}

func missing(t testing.TB, what string) {
	t.Helper()
	if os.Getenv("RADLIB_VIDEO_TEST") == "need" {
		t.Fatal(what)
	}
	t.Skip(what)
}

func readFile(t testing.TB, path string) (media.Track, []media.Packet) {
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

// loadClip reads a clip and appends its pictures to data. If data is nil it
// only finds out what is shown, which takes no ffmpeg.
func loadClip(t testing.TB, path string, data *bytes.Buffer) *clip {
	t.Helper()
	c := &clip{name: filepath.Base(path)}
	c.track, c.packets = readFile(t, path)
	k, _, err := newCodec(c.track)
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
	bits := map[uint64]uint32{}
	packet := map[uint64]media.Packet{}
	var order []shot
	do := func(steps []step, p media.Packet) {
		for _, s := range steps {
			if v := s.pic; v != nil {
				var b []byte
				for _, d := range v.data {
					if v.startCodes {
						b = append(b, startCode...)
					}
					b = append(b, d...)
				}
				h := uint64(14695981039346656037)
				for _, x := range bytes.TrimRight(b, "\x00") {
					h = (h ^ uint64(x)) * 1099511628211
				}
				r := v.look.Crop
				at[v.frame] = append(at[v.frame], len(c.pics))
				looks[v.frame], bits[v.frame], packet[v.frame] = v.look, v.stream.bits, p
				c.pics = append(c.pics, fakePicture{
					hash: h, x: uint32(r.Min.X), y: uint32(r.Min.Y), w: uint32(r.Dx()), h: uint32(r.Dy()), bits: v.stream.bits,
					field: uint32(v.fields), missing: 1,
				})
			}
			for _, e := range s.events {
				if e.Show {
					q := packet[e.Frame]
					if e.At != nil {
						q = *e.At
					}
					q.Data = nil
					c.shown = append(c.shown, q)
					order = append(order, shot{frame: e.Frame, look: looks[e.Frame]})
				}
			}
		}
	}
	for _, p := range c.packets {
		steps, err := k.next(p)
		if err != nil {
			t.Fatalf("%s: %v", c.name, err)
		}
		do(steps, p)
	}
	do(k.drain(), media.Packet{})
	if data == nil {
		return c
	}
	decoder := []string{"-v", "error"}
	if c.track.Codec == media.CodecVP9 {
		decoder = append(decoder, "-c:v", "libvpx-vp9") // ffmpeg's own shows every layer of a picture
	}
	raw := ffmpeg(t, append(decoder, "-i", path, "-noautoscale", "-fps_mode", "passthrough", "-f", "rawvideo", "-")...)
	wide := 1
	if c.pics[0].bits > 8 {
		wide = 2
	}
	for _, s := range order {
		w, h := s.look.Crop.Dx(), s.look.Crop.Dy()
		size, cw, ch := w*h*wide, (w+1)/2, (h+1)/2
		half := cw * ch * wide
		if !s.look.Gray || c.track.Codec == media.CodecH264 { // ffmpeg adds gray chroma there
			size += 2 * half
		}
		if len(raw) < size {
			t.Fatalf("%s: ffmpeg gives fewer than %d frames", c.name, len(order))
		}
		for _, i := range at[s.frame] {
			c.pics[i].missing, c.pics[i].offset = 0, uint64(data.Len())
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
		c.sums = append(c.sums, fmt.Sprintf("%x", md5.Sum(pic)))
		raw = raw[size:]
	}
	if len(raw) > 0 {
		t.Fatalf("%s: ffmpeg gives more than %d frames", c.name, len(order))
	}
	return c
}

func ffmpeg(t testing.TB, args ...string) []byte {
	t.Helper()
	path, err := exec.LookPath("ffmpeg")
	if err != nil {
		missing(t, "no ffmpeg")
	}
	var out, errs bytes.Buffer
	c := exec.Command(path, args...)
	c.Stdout, c.Stderr = &out, &errs
	if err := c.Run(); err != nil {
		t.Fatalf("ffmpeg %q: %v\n%s", args, err, errs.Bytes())
	}
	return out.Bytes()
}

// fake is the layer and the clips that it knows.
type fake struct {
	dir   string
	clips []*clip
	all   []*clip // with those that only package decode's tests use
}

var theFake struct {
	once sync.Once
	f    *fake
	skip string
}

const sharedClips = "../../decode/testdata/"

// fakePaths are the clips: those of package h264 that video.Frame has a
// format for, and those of package decode.
var fakePaths = []string{
	"../h264/testdata/pyramid.mp4", "../h264/testdata/refs.mp4", "../h264/testdata/opengop.mp4", "../h264/testdata/tff.mp4",
	"../h264/testdata/bff.mp4", "../h264/testdata/fakeinterlaced.mp4", "../h264/testdata/crop.mp4", "../h264/testdata/slices.mp4",
	"../h264/testdata/high10.mp4", "../h264/testdata/gray.mp4", "../h264/testdata/vui.mp4", "../h264/testdata/baseline.mp4",
	"../h264/testdata/fields-0.mp4", "../h264/testdata/fields-1.mp4", "../h264/testdata/fields-2.mp4",
	sharedClips + "h264.mp4", sharedClips + "h264-whole.mp4", sharedClips + "h264-full.mp4", sharedClips + "h264-sizes.mp4",
	sharedClips + "h264-tv.mp4",
	"../h265/testdata/opengop.mp4", "../h265/testdata/idr.mp4", "../h265/testdata/slices.mp4", "../h265/testdata/weighted.mp4",
	"../h265/testdata/scaling.mp4", "../h265/testdata/lists.mp4", "../h265/testdata/main10.mp4", "../h265/testdata/hd.mp4",
	"../h265/testdata/field.mp4", "../h265/testdata/layers.mp4", "../h265/testdata/refresh.mp4",
	sharedClips + "h265.mp4", sharedClips + "h265-full.mp4", sharedClips + "h265-10.mp4",
	sharedClips + "h265-fields-tff.mp4", sharedClips + "h265-fields-bff.mp4",
	"../vp9/testdata/altref.ivf", "../vp9/testdata/intraonly.ivf", "../vp9/testdata/lossless.ivf", "../vp9/testdata/resize.ivf",
	"../vp9/testdata/roi.ivf", "../vp9/testdata/svc.ivf", "../vp9/testdata/tiles.ivf", sharedClips + "vp9.webm", sharedClips + "vp9-10.mp4",
	"../av1hdr/testdata/10bit.ivf", "../av1hdr/testdata/altref.ivf", "../av1hdr/testdata/fwdkf.ivf", "../av1hdr/testdata/grain.ivf",
	"../av1hdr/testdata/qm.ivf", "../av1hdr/testdata/resize.ivf", "../av1hdr/testdata/screen.ivf", "../av1hdr/testdata/sframe.ivf",
	"../av1hdr/testdata/still.ivf", "../av1hdr/testdata/superres.ivf", "../av1hdr/testdata/svc.ivf", "../av1hdr/testdata/svt.ivf",
	"../av1hdr/testdata/tiles.ivf", "../av1hdr/testdata/timing.ivf", sharedClips + "av1.mp4",
}

func TestMain(m *testing.M) {
	code := m.Run()
	if f := theFake.f; f != nil {
		os.RemoveAll(f.dir)
	}
	os.Exit(code)
}

// newFake builds the layer.
func newFake(t *testing.T) *fake {
	t.Helper()
	theFake.once.Do(func() {
		cc, err := exec.LookPath("cc")
		if err != nil {
			theFake.skip = "no C compiler"
			return
		}
		if _, err := os.Stat("/usr/include/vulkan/vk_layer.h"); err != nil {
			theFake.skip = "no Vulkan headers"
			return
		}
		dir, err := os.MkdirTemp("", "fakevideo")
		if err != nil {
			t.Fatal(err)
		}
		if out, err := exec.Command(cc, "-shared", "-fPIC", "-O1", "-Wall", "-Wno-parentheses", "-Werror", "-o", dir+"/libfakevideo.so", "testdata/fakevideo.c").CombinedOutput(); err != nil {
			t.Fatalf("%v\n%s", err, out)
		}
		layer := `{"file_format_version":"1.2.0","layer":{"name":"VK_LAYER_RADGO_fake_video","type":"GLOBAL","library_path":"` + dir +
			`/libfakevideo.so","api_version":"1.3.0","implementation_version":"1","description":"seems to decode video"}}`
		if err := os.WriteFile(dir+"/fake.json", []byte(layer), 0o666); err != nil {
			t.Fatal(err)
		}
		f := &fake{dir: dir}
		var data bytes.Buffer
		var pics []fakePicture
		for _, p := range fakePaths {
			c := loadClip(t, p, &data)
			f.clips = append(f.clips, c)
			pics = append(pics, c.pics...)
		}
		var file bytes.Buffer
		binary.Write(&file, binary.NativeEndian, []uint64{uint64(len(pics)), uint64(data.Len())})
		binary.Write(&file, binary.NativeEndian, pics)
		file.Write(data.Bytes())
		if err := os.WriteFile(dir+"/data", file.Bytes(), 0o666); err != nil {
			t.Fatal(err)
		}
		theFake.f = f
	})
	f := theFake.f
	if f == nil {
		missing(t, theFake.skip)
	}
	return f
}

// use makes the environment use the layer. The validation layer goes on top if
// validate is set and it is installed.
func (f *fake) use(t *testing.T, validate bool, env ...string) {
	t.Helper()
	// The fake assumes lavapipe's queue and memory layout. Do not let
	// the loader select a discrete card on a workstation (see TestShared).
	arch := map[string]string{"amd64": "x86_64", "arm64": "aarch64"}[runtime.GOARCH]
	for _, name := range []string{"lvp_icd." + arch + ".json", "lvp_icd.json"} {
		path := filepath.Join("/usr/share/vulkan/icd.d", name)
		if _, err := os.Stat(path); err == nil {
			t.Setenv("VK_DRIVER_FILES", path)
			t.Setenv("VK_ICD_FILENAMES", path)
			break
		}
	}
	layers := "VK_LAYER_RADGO_fake_video"
	if _, err := os.Stat("/usr/share/vulkan/explicit_layer.d/VkLayer_khronos_validation.json"); err == nil && validate {
		layers = "VK_LAYER_KHRONOS_validation:" + layers
	}
	sync := "VK_VALIDATION_FEATURE_ENABLE_SYNCHRONIZATION_VALIDATION_EXT"
	if !slices.Contains(env, "VK_FAKE_TRANSFER=1") || slices.Contains(env, "VK_FAKE_NOSTATUS=1") {
		sync = "" // it knows no timeline semaphores and so no second queue; the fake looks at that
	}
	setting := "VK_LAYER_ENABLES=" + sync
	if manifest, err := os.ReadFile("/usr/share/vulkan/explicit_layer.d/VkLayer_khronos_validation.json"); err == nil && bytes.Contains(manifest, []byte(`"validate_sync"`)) {
		setting = "VK_LAYER_VALIDATE_SYNC=0"
		if sync != "" {
			setting = "VK_LAYER_VALIDATE_SYNC=1"
		}
	}
	for _, e := range append([]string{
		"VK_INSTANCE_LAYERS=" + layers, "VK_LAYER_PATH=" + f.dir + ":/usr/share/vulkan/explicit_layer.d", "VK_FAKE_DATA=" + f.dir + "/data",
		setting,
	}, env...) {
		k, v, _ := strings.Cut(e, "=")
		t.Setenv(k, v)
	}
}

// complaints collects what the layers print.
type complaints struct {
	mu    sync.Mutex
	lines []string
}

func (c *complaints) log(s string) {
	c.mu.Lock()
	defer c.mu.Unlock()
	if s != "" && len(c.lines) < 40 {
		c.lines = append(c.lines, s)
	}
}

func (c *complaints) check(t *testing.T) {
	t.Helper()
	c.mu.Lock()
	defer c.mu.Unlock()
	if len(c.lines) > 0 {
		t.Errorf("the layers say:\n%s", strings.Join(c.lines, "\n"))
	}
}

func openFake(t *testing.T, c *clip, o Options) *Decoder {
	t.Helper()
	log := new(complaints)
	o.Log = log.log
	d, err := Open(c.track, o)
	if err != nil {
		log.check(t)
		t.Fatalf("%s: %v", c.name, err)
	}
	t.Cleanup(func() {
		d.Close()
		time.Sleep(10 * time.Millisecond) // the last lines
		log.check(t)
	})
	return d
}

func frameSum(t testing.TB, f *video.Frame) string {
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

// play decodes packets and compares what comes with the frames of the clip
// that they have, in order.
func play(t *testing.T, d *Decoder, c *clip, packets []media.Packet) {
	t.Helper()
	var want []int
	for i, s := range c.shown {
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
			if at := media.ToDuration(c.shown[i].PTS, c.track.Timescale); f.Time != at {
				t.Errorf("frame %d has the time %v, not %v", i, f.Time, at)
			}
			// Both clips of package h264 have the lower field first.
			top := c.name == "h264-tv.mp4"
			if tv := top || c.name == "tff.mp4" || c.name == "bff.mp4"; !strings.HasPrefix(c.name, "fields") && (f.Interlaced != tv || f.TopFirst != top) {
				t.Errorf("frame %d: interlaced %v, top first %v", i, f.Interlaced, f.TopFirst)
			}
			if s := frameSum(t, f); s != c.sums[i] {
				t.Errorf("frame %d is wrong (it is frame %d)", i, slices.Index(c.sums, s))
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

// ways are the kinds of drivers there are.
var ways = []struct {
	name string
	o    Options
	env  []string
}{
	{name: "one queue", env: []string{"VK_FAKE_TRANSFER=1"}},
	{name: "one queue, distinct", env: []string{"VK_FAKE_TRANSFER=1", "VK_FAKE_CAPS=2"}},
	{name: "two queues", env: []string{"VK_FAKE_ARRAY=1"}},
	{name: "two queues, distinct", env: []string{"VK_FAKE_CAPS=3", "VK_FAKE_ARRAY=1"}},
	{name: "forced", env: []string{"VK_FAKE_CAPS=3", "VK_FAKE_TRANSFER=1", "VK_FAKE_NOSTATUS=1"}, o: Options{Distinct: true, CopyQueue: true, NoImport: true}},
}

func TestFake(t *testing.T) {
	for _, w := range ways {
		t.Run(w.name, func(t *testing.T) {
			f := newFake(t)
			for _, c := range f.clips {
				t.Run(string(c.track.Codec)+"/"+c.name, func(t *testing.T) {
					// The validation layer of 2024 knows nothing of the other two.
					f.use(t, c.track.Codec == media.CodecH264 || c.track.Codec == media.CodecH265, w.env...)
					play(t, openFake(t, c, w.o), c, c.packets)
				})
			}
		})
	}
}
