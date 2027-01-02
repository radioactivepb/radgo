//go:build linux && (amd64 || arm64)

package vaapi

import (
	"bytes"
	"encoding/binary"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"sync"
	"testing"
	"time"
	"unsafe"

	"git.radon.win/radon/radgo/internal/chelper"
	"git.radon.win/radon/radgo/radlib/media"
	"git.radon.win/radon/radgo/radlib/video/internal/hwpic/hwtest"
)

// These tests run the decoder over testdata/fakeva.c, a driver that seems to
// decode, which the system's libva loads. They show that all calls are right and
// in order, that each picture gets its own bitstream and that it comes out where
// and when it should, and that the driver is told the same as ffmpeg tells it;
// not that a real card decodes.

type clip = hwtest.Clip

// memory is what the app and the helper share, at an address that a parameter
// has.
func memory[T any](p ptr) *T { return *(**T)(unsafe.Pointer(&p)) }

// follow reads a stream with this package's codecs.
func follow(b *chelper.Batch) func(t media.Track) (hwtest.Follower, error) {
	return func(t media.Track) (hwtest.Follower, error) {
		k, err := newCodec(t)
		convert := func(steps []step) (out []hwtest.Step) {
			for _, s := range steps {
				o := hwtest.Step{Events: s.Events}
				if v := s.Pic; v != nil {
					b.Reset()
					w := &writer{b: b, current: 1, shown: 1, surface: func(int) uint32 { return 2 }, spare: func() uint32 { return 3 }}
					v.write(w)
					h := uint64(hwtest.Hash)
					for _, x := range w.slices {
						if x.kind == bufferSliceData && x.size > 0 {
							h = hwtest.Add(h, unsafe.Slice(memory[byte](x.data), x.size))
						}
					}
					if t.Codec == media.CodecAV1 {
						a := memory[decPictureParameterBufferAV1](w.params[0].data)
						h = hwtest.Add(h, binary.NativeEndian.AppendUint32(nil, uint32(a.OrderHint)|uint32(a.BaseQindex)<<8|a.PicInfoFields&3<<16))
						h = hwtest.Add(h, binary.NativeEndian.AppendUint32(nil, uint32(a.FilmGrainInfo.GrainSeed)))
					}
					o.Pic = &hwtest.Pic{Frame: v.frame, Look: v.look, Bits: v.stream.bits, Field: v.fields, Hash: h}
				}
				out = append(out, o)
			}
			return out
		}
		return hwtest.Follower{
			Next: func(p media.Packet) ([]hwtest.Step, error) {
				steps, err := k.next(p)
				return convert(steps), err
			},
			Drain: func() []hwtest.Step { return convert(k.drain()) },
		}, err
	}
}

// fake is the driver and the clips that it knows.
type fake struct {
	dir   string
	clips []*clip
}

var theFake struct {
	once sync.Once
	f    *fake
	skip string
}

func TestMain(m *testing.M) {
	code := m.Run()
	if f := theFake.f; f != nil {
		os.RemoveAll(f.dir)
	}
	os.Exit(code)
}

// newFake builds the driver.
func newFake(t *testing.T) *fake {
	t.Helper()
	theFake.once.Do(func() {
		cc, err := exec.LookPath("cc")
		if err != nil {
			theFake.skip = "no C compiler"
			return
		}
		if _, err := os.Stat("/usr/include/va/va_backend.h"); err != nil {
			theFake.skip = "no headers of libva"
			return
		}
		dir, err := os.MkdirTemp("", "fakeva")
		if err != nil {
			t.Fatal(err)
		}
		for name, args := range map[string][]string{
			"fake_drv_video.so": {"-Wall", "-Werror", "-Wno-unused-value", "-Wno-parentheses", "testdata/fakeva.c"},
			"libdrm.so.2":       {"-Wl,-soname,libdrm.so.2", "testdata/fakedrm.c"}, // for the helper
			"preload.so":        {"testdata/fakedrm.c"},                            // for ffmpeg, which needs the rest of libdrm too
		} {
			args = append([]string{"-shared", "-fPIC", "-O1", "-o", filepath.Join(dir, name)}, args...)
			if out, err := exec.Command(cc, args...).CombinedOutput(); err != nil {
				t.Fatalf("%v\n%s", err, out)
			}
		}
		p, err := chelper.Start(chelper.Options{})
		if err != nil {
			t.Fatal(err)
		}
		defer p.Close()
		b := p.NewBatch()
		f := &fake{dir: dir}
		var data bytes.Buffer
		for _, p := range hwtest.Paths {
			f.clips = append(f.clips, hwtest.Load(t, p, &data, follow(b)))
		}
		if err := hwtest.Write(filepath.Join(dir, "data"), f.clips, data.Bytes()); err != nil {
			t.Fatal(err)
		}
		theFake.f = f
	})
	f := theFake.f
	if f == nil {
		hwtest.Missing(t, theFake.skip)
	}
	return f
}

func (f *fake) clip(t *testing.T, name string) *clip {
	t.Helper()
	for _, c := range f.clips {
		if c.Name == name {
			return c
		}
	}
	t.Fatalf("no clip %s", name)
	return nil
}

// use makes the environment use the driver.
func (f *fake) use(t *testing.T, env ...string) {
	t.Helper()
	for _, e := range append([]string{
		"LIBVA_DRIVERS_PATH=" + f.dir, "LIBVA_DRIVER_NAME=fake", "LD_LIBRARY_PATH=" + f.dir, "LIBVA_FAKE_DATA=" + f.dir + "/data",
		"LIBVA_MESSAGING_LEVEL=0",
	}, env...) {
		k, v, _ := strings.Cut(e, "=")
		t.Setenv(k, v)
	}
}

// node is what stands for the card.
const node = "/dev/null"

// complaints collects what the driver prints.
type complaints struct {
	mu    sync.Mutex
	lines []string
}

func (c *complaints) log(s string) {
	c.mu.Lock()
	defer c.mu.Unlock()
	if s != "" && !strings.HasPrefix(s, "libva") && len(c.lines) < 40 {
		c.lines = append(c.lines, s)
	}
}

func (c *complaints) check(t *testing.T) {
	t.Helper()
	c.mu.Lock()
	defer c.mu.Unlock()
	if len(c.lines) > 0 {
		t.Errorf("the driver says:\n%s", strings.Join(c.lines, "\n"))
	}
}

func openFake(t *testing.T, c *clip, o Options) *Decoder {
	t.Helper()
	log := new(complaints)
	o.Log = log.log
	o.Nodes = []string{node}
	d, err := Open(c.Track, o)
	if err != nil {
		log.check(t)
		t.Fatalf("%s: %v", c.Name, err)
	}
	t.Cleanup(func() {
		d.Close()
		time.Sleep(10 * time.Millisecond) // the last lines
		log.check(t)
	})
	return d
}

// TestFake decodes all clips with the kinds of drivers that there are.
func TestFake(t *testing.T) {
	for _, w := range []struct{ name, env string }{
		{"images", "LIBVA_FAKE_DELAY=3"}, {"derived", "LIBVA_FAKE_NOIMAGE=1"}, {"only derived", "LIBVA_FAKE_NOIMAGE=2"}, {"fast", "LIBVA_FAKE_DELAY=0"},
	} {
		t.Run(w.name, func(t *testing.T) {
			f := newFake(t)
			for _, c := range f.clips {
				t.Run(fmt.Sprint(c.Track.Codec, "/", c.Name), func(t *testing.T) {
					f.use(t, w.env)
					hwtest.Play(t, openFake(t, c, Options{}), c, c.Packets)
				})
			}
		})
	}
}
