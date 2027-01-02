//go:build linux && (amd64 || arm64)

package vkvideo

import (
	"bytes"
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
	"git.radon.win/radon/radgo/radlib/video/internal/hwpic/hwtest"
)

// These tests run the decoder over testdata/fakevideo.c, a Vulkan layer that
// gives a driver without a video unit one that seems to decode. They show that
// all calls are right and in order, that each picture gets its own bitstream
// and that it comes out where and when it should; not that a real card decodes.

type clip = hwtest.Clip

// follow reads a stream with this package's codecs.
func follow(t media.Track) (hwtest.Follower, error) {
	k, _, err := newCodec(t)
	convert := func(steps []step) (out []hwtest.Step) {
		for _, s := range steps {
			o := hwtest.Step{Events: s.Events}
			if v := s.Pic; v != nil {
				var b []byte
				for _, d := range v.data {
					if v.startCodes {
						b = append(b, startCode...)
					}
					b = append(b, d...)
				}
				o.Pic = &hwtest.Pic{
					Frame: v.frame, Look: v.look, Bits: int(v.stream.bits), Field: v.fields, Hash: hwtest.Add(hwtest.Hash, bytes.TrimRight(b, "\x00")),
				}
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

const sharedClips = "../../decode/testdata/"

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
		for _, p := range hwtest.Paths {
			f.clips = append(f.clips, hwtest.Load(t, p, &data, follow))
		}
		if err := hwtest.Write(dir+"/data", f.clips, data.Bytes()); err != nil {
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
				t.Run(string(c.Track.Codec)+"/"+c.Name, func(t *testing.T) {
					// The validation layer of 2024 knows nothing of the other two.
					f.use(t, c.Track.Codec == media.CodecH264 || c.Track.Codec == media.CodecH265, w.env...)
					hwtest.Play(t, openFake(t, c, w.o), c, c.Packets)
				})
			}
		})
	}
}
