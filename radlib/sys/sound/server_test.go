//go:build unix && !darwin

package sound

import (
	"bytes"
	"context"
	"encoding/binary"
	"io"
	"math"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"syscall"
	"testing"
	"time"

	"git.radon.win/radon/radgo/radlib/media/audio"
)

// These tests play on a real sound server with a null sink and record
// what arrives there. They start their own server, away from the user's:
//
//	RADLIB_SOUND_SERVER=pulseaudio go test ./radlib/sys/sound -run Server
//	RADLIB_SOUND_SERVER=pipewire   go test ./radlib/sys/sound -run Server
//
// They need pulseaudio or pipewire, pipewire-pulse, wireplumber and
// dbus-run-session, and pactl and parec for both.
//
// kill ends the server at once and launch starts it again.
func startServer(t *testing.T) (kill, launch func()) {
	kind := os.Getenv("RADLIB_SOUND_SERVER")
	if kind == "" {
		t.Skip("RADLIB_SOUND_SERVER is not set")
	}
	// Short: a socket path has room for 108 bytes.
	dir, err := os.MkdirTemp("", "snd")
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { os.RemoveAll(dir) })
	for k, v := range map[string]string{"HOME": dir, "XDG_RUNTIME_DIR": dir, "XDG_CONFIG_HOME": dir + "/config",
		"XDG_STATE_HOME": dir + "/state", "PULSE_SERVER": "unix:" + dir + "/pulse/native", "TMPDIR": dir} {
		t.Setenv(k, v)
	}
	for _, k := range []string{"PULSE_COOKIE", "PULSE_RUNTIME_PATH"} {
		t.Setenv(k, "") // to have it restored
		os.Unsetenv(k)
	}
	os.MkdirAll(dir+"/pulse", 0o700)
	if kind == "pipewire" {
		// Only the files that come with PipeWire, and none of what the
		// machine adds in pipewire.conf.d. That can be the network's AirPlay
		// speakers, on which a test must never play.
		conf := filepath.Join(dir, "pipewire")
		if err := os.Mkdir(conf, 0o700); err != nil {
			t.Fatal(err)
		}
		files, _ := filepath.Glob("/usr/share/pipewire/*.conf")
		if len(files) == 0 {
			t.Skip("PipeWire's own configuration is not in /usr/share/pipewire")
		}
		for _, f := range files {
			b, err := os.ReadFile(f)
			if err == nil {
				err = os.WriteFile(filepath.Join(conf, filepath.Base(f)), b, 0o600)
			}
			if err != nil {
				t.Fatal(err)
			}
		}
		t.Setenv("PIPEWIRE_CONFIG_DIR", conf)
	}
	log, _ := os.Create(filepath.Join(dir, "log"))
	t.Cleanup(func() { log.Close() })
	t.Cleanup(func() {
		if t.Failed() {
			b, _ := os.ReadFile(log.Name())
			t.Logf("server log:\n%s", b)
		}
	})
	var cmd *exec.Cmd
	kill = func() {
		if cmd != nil {
			syscall.Kill(-cmd.Process.Pid, syscall.SIGKILL)
			cmd.Wait()
			cmd = nil
		}
	}
	t.Cleanup(func() { kill() })
	launch = func() {
		if kind == "pipewire" {
			// WirePlumber 0.4 has a configuration file for each part, 0.5 a
			// profile. The one for policy leaves real sound cards alone.
			cmd = exec.Command("dbus-run-session", "sh", "-c", `pipewire & sleep 0.5
if wireplumber --version | grep -q 'libwireplumber 0\.4'; then
	wireplumber -c main.conf & wireplumber -c policy.conf &
else
	wireplumber -p policy &
fi
exec pipewire-pulse`)
		} else {
			cmd = exec.Command("pulseaudio", "-n", "--daemonize=no", "--exit-idle-time=-1", "--use-pid-file=no", "--disable-shm=yes",
				"-L", "module-null-sink sink_name=t1 rate=48000 format=float32le sink_properties=device.description=First",
				"-L", "module-null-sink sink_name=t2 rate=48000 format=float32le sink_properties=device.description=Second",
				"-L", "module-native-protocol-unix socket="+dir+"/pulse/native")
		}
		cmd.Stdout, cmd.Stderr = log, log
		cmd.SysProcAttr = &syscall.SysProcAttr{Setpgid: true}
		if err := cmd.Start(); err != nil {
			cmd = nil
			t.Fatal(err)
		}
		for i := 0; ; i++ {
			out, err := exec.Command("pactl", "info").CombinedOutput()
			if err == nil {
				break
			}
			if i == 50 {
				t.Fatalf("server did not start: %v\n%s", err, out)
			}
			time.Sleep(100 * time.Millisecond)
		}
		if kind == "pipewire" {
			pactl(t, "load-module", "module-null-sink", "sink_name=t1", "rate=48000", "sink_properties=device.description=First")
			pactl(t, "load-module", "module-null-sink", "sink_name=t2", "rate=48000", "sink_properties=device.description=Second")
		}
		pactl(t, "set-default-sink", "t1")
		// PipeWire answers before its session manager has done it.
		for i := 0; ; i++ {
			out, _ := exec.Command("pactl", "get-default-sink").Output()
			if strings.TrimSpace(string(out)) == "t1" {
				break
			}
			if i == 50 {
				t.Fatalf("t1 did not become the default output: it is %q", out)
			}
			time.Sleep(100 * time.Millisecond)
		}
	}
	launch()
	return kill, launch
}

func pactl(t *testing.T, args ...string) string {
	t.Helper()
	var out []byte
	var err error
	for range 20 { // PipeWire takes a moment to show a new sink
		out, err = exec.Command("pactl", args...).CombinedOutput()
		if err == nil {
			return string(out)
		}
		time.Sleep(100 * time.Millisecond)
	}
	t.Fatalf("pactl %v: %v\n%s", args, err, out)
	return ""
}

// record records a sink's monitor until the returned function is called.
func record(t *testing.T, sink string) func() []float32 {
	t.Helper()
	cmd := exec.Command("parec", "-d", sink+".monitor", "--raw", "--format=float32le", "--rate=48000", "--channels=2", "--latency-msec=20")
	cmd.Stderr = os.Stderr
	out, err := cmd.StdoutPipe()
	if err != nil {
		t.Fatal(err)
	}
	if err := cmd.Start(); err != nil {
		t.Fatal(err)
	}
	data := make(chan []byte, 1)
	started := make(chan struct{})
	go func() {
		var all []byte
		buf := make([]byte, 65536)
		for {
			n, err := out.Read(buf)
			if n > 0 && all == nil {
				close(started)
			}
			all = append(all, buf[:n]...)
			if err != nil {
				data <- all
				return
			}
		}
	}()
	select {
	case <-started:
	case <-time.After(10 * time.Second):
		t.Fatal("nothing recorded")
	}
	return func() []float32 {
		time.Sleep(300 * time.Millisecond)
		cmd.Process.Signal(os.Interrupt)
		b := <-data
		cmd.Wait()
		f := make([]float32, len(b)/4)
		for i := range f {
			f[i] = math.Float32frombits(binary.LittleEndian.Uint32(b[4*i:]))
		}
		return f
	}
}

// noise is a source whose every stretch is different, so that a gap, a
// repeat or a swap shows.
type noise struct {
	f      audio.Format
	at, n  int64
	seeked int
}

func noiseAt(frame int64, ch int) float32 {
	x := uint64(frame*64+int64(ch)+1) * 0x9E3779B97F4A7C15
	x ^= x >> 29
	x *= 0xBF58476D1CE4E5B9
	x ^= x >> 32
	return float32(int32(uint32(x))) / (1 << 32) // -0.5 to 0.5
}

func (s *noise) Format() audio.Format { return s.f }
func (s *noise) Length() int64        { return s.n }
func (s *noise) SeekFrame(f int64) error {
	s.at = f
	s.seeked++
	return nil
}
func (s *noise) ReadFloat32(p []float32) (int, error) {
	if s.at >= s.n {
		return 0, io.EOF
	}
	n := 0
	for ; n+s.f.Channels <= len(p) && s.at < s.n; s.at++ {
		for c := range s.f.Channels {
			p[n] = noiseAt(s.at, c)
			n++
		}
	}
	return n, nil
}

// monitorSkip is how much of the start of a sound may be missing in a
// recording. PulseAudio's null sink has sent its monitor some silence
// ahead of time, which it takes back for the device but not for the
// monitor; paplay's sound begins as late.
func monitorSkip() int64 {
	if os.Getenv("RADLIB_SOUND_SERVER") == "pulseaudio" {
		return 2400
	}
	return 0
}

// arrived returns how many frames of noise, from first on, got (stereo)
// has in one piece, at most n. Up to monitorSkip missing at the start are
// counted as there.
func arrived(got []float32, first, n int64) int64 {
	const eps = 1e-5
	eq := func(i int, f int64) bool {
		return i < len(got)/2 && math.Abs(float64(got[2*i]-noiseAt(f, 0))) < eps && math.Abs(float64(got[2*i+1]-noiseAt(f, 1))) < eps
	}
	for skip := int64(0); skip <= monitorSkip() && skip+2 <= n; skip++ {
		for i := range len(got) / 2 {
			if got[2*i] == 0 || !eq(i, first+skip) || !eq(i+1, first+skip+1) {
				continue
			}
			k := skip
			for ; k < n && eq(i, first+k); k++ {
				i++
			}
			return k
		}
	}
	return 0
}

func ctxT(t *testing.T) context.Context {
	ctx, cancel := context.WithTimeout(context.Background(), 20*time.Second)
	t.Cleanup(cancel)
	return ctx
}

// describe logs which stretches of the noise are where in got.
func describe(t *testing.T, got []float32, n int64) {
	at := map[float32]int64{}
	for f := range n {
		at[noiseAt(f, 0)] = f
	}
	last := int64(-2)
	start := 0
	for i := 0; i <= len(got)/2; i++ {
		f := int64(-1)
		if i < len(got)/2 && got[2*i] != 0 {
			var ok bool
			if last >= 0 && got[2*i] == noiseAt(last+1, 0) {
				f = last + 1
			} else if f, ok = at[got[2*i]]; !ok {
				f = -3
			}
		}
		if i == 0 || i == len(got)/2 || f != last && (f < 0 || f != last+1) {
			if i > 0 {
				t.Logf("recorded %d..%d: up to %d", start, i, last)
			}
			start = i
		}
		last = f
	}
}

var stereo48 = audio.Format{SampleRate: 48000, Channels: 2, Layout: audio.Stereo}

func TestServerPlay(t *testing.T) {
	startServer(t)
	rec := record(t, "t1")
	const n = 48000 * 3 / 2
	start := time.Now()
	p, err := Play(ctxT(t), &noise{f: stereo48, n: n}, nil)
	if err != nil {
		t.Fatal(err)
	}
	defer p.Close()
	time.Sleep(time.Second)
	pos := p.Position()
	el := time.Since(start)
	if err := p.Wait(ctxT(t)); err != nil {
		t.Fatal(err)
	}
	total := time.Since(start)
	got := rec()
	run := arrived(got, 0, n)
	t.Logf("position %d after %v, whole %v, underruns %d, recorded %d frames", pos, el, total, p.Underruns(), len(got)/2)
	if run != n {
		t.Errorf("%d of %d frames arrived in one piece", run, n)
	}
	if p.Position() != n || p.Underruns() != 0 {
		t.Errorf("position %d, underruns %d at the end", p.Position(), p.Underruns())
	}
	if d := duration(int(pos), 48000); d < el-400*time.Millisecond || d > el+25*time.Millisecond { // PipeWire is up to a period ahead
		t.Errorf("position %v after %v", d, el)
	}
}

func TestServerSeekPauseEnd(t *testing.T) {
	startServer(t)
	rec := record(t, "t1")
	src := &noise{f: stereo48, n: 48000 * 60}
	ended := make(chan error, 9)
	p, err := Play(ctxT(t), src, &PlayOptions{OnEnd: func(err error) { ended <- err }})
	if err != nil {
		t.Fatal(err)
	}
	defer p.Close()
	time.Sleep(300 * time.Millisecond)
	if err := p.SeekFrame(1000000); err != nil {
		t.Fatal(err)
	}
	time.Sleep(400 * time.Millisecond)
	p.Pause()
	time.Sleep(50 * time.Millisecond)
	a := p.Position()
	time.Sleep(300 * time.Millisecond)
	b := p.Position()
	if a < 1000000+4800 || a > 1000000+48000 || b-a > 480 {
		t.Errorf("position %d when paused, %d later", a, b)
	}
	p.Resume()
	time.Sleep(300 * time.Millisecond)
	p.SeekFrame(src.n - 24000)
	if err := p.Wait(ctxT(t)); err != nil {
		t.Fatal(err)
	}
	if err := <-ended; err != nil {
		t.Fatal(err)
	}
	// The end is not the end.
	if err := p.SeekFrame(500); err != nil {
		t.Fatal(err)
	}
	time.Sleep(300 * time.Millisecond)
	p.Close()
	got := rec()
	if run := arrived(got, 1000000, 1<<40); run < 15000 {
		t.Errorf("%d frames after the first seek (over a pause)", run)
	} else {
		t.Logf("%d frames over the pause", run)
	}
	if run := arrived(got, src.n-24000, 24000); run != 24000 {
		t.Errorf("%d frames after the second seek", run)
	}
	if run := arrived(got, 500, 1<<40); run < 4800 {
		t.Errorf("%d frames after the third seek", run)
	}
	if p.Underruns() != 0 {
		t.Errorf("%d underruns", p.Underruns())
	}
}

func TestServerStream(t *testing.T) {
	startServer(t)
	rec := record(t, "t2")
	s, err := Open(ctxT(t), stereo48, &Options{Device: "t2", Latency: 50 * time.Millisecond, Name: "stream test"})
	if err != nil {
		t.Fatal(err)
	}
	defer s.Close()
	buf := make([]float32, 2*24000)
	src := &noise{f: stereo48, n: 1 << 40}
	// A short sound needs the Drain; pieces of any size work.
	audio.ReadFull(src, buf[:200])
	if n, err := s.Write(buf[:200]); n != 200 || err != nil {
		t.Fatal(n, err)
	}
	if err := s.Drain(ctxT(t)); err != nil {
		t.Fatal(err)
	}
	if s.Position() != 100 {
		t.Errorf("position %d", s.Position())
	}
	for _, n := range []int{2, 6, 1000, 20000, 48000, 2} {
		audio.ReadFull(src, buf[:n])
		if _, err := s.Write(buf[:n]); err != nil {
			t.Fatal(err)
		}
	}
	time.Sleep(200 * time.Millisecond) // a gap
	audio.ReadFull(src, buf)
	s.Write(buf)
	if out := pactl(t, "list", "sink-inputs"); !strings.Contains(out, "stream test") {
		t.Errorf("name not shown:\n%s", out)
	}
	if err := s.Drain(ctxT(t)); err != nil {
		t.Fatal(err)
	}
	got := rec()
	if run := arrived(got, 0, 100); run != 100 && monitorSkip() == 0 {
		t.Errorf("short sound: %d of 100 frames", run)
	}
	// At a gap PipeWire keeps the last samples, less than one of its
	// periods, until there are more.
	if run := arrived(got, 100, 34505); run < 34505-2048 || arrived(got, 100+run, 34505-run) != 34505-run {
		t.Errorf("pieces: %d of 34505 frames", run)
		describe(t, got, 60000)
	}
	if run := arrived(got, 34605, 24000); run != 24000 {
		t.Errorf("after the gap: %d of 24000 frames", run)
	}
	if s.Underruns() != 1 {
		t.Errorf("%d underruns, want 1", s.Underruns())
	}
}

func TestServerDevices(t *testing.T) {
	startServer(t)
	d, err := Devices(ctxT(t))
	if err != nil {
		t.Fatal(err)
	}
	t.Logf("%+v", d)
	if len(d) < 2 || d[0] != (Device{ID: "t1", Name: "First", Default: true, SampleRate: 48000, Channels: 2}) {
		t.Errorf("devices: %+v", d)
	}
	if _, err := Open(ctxT(t), stereo48, &Options{Device: "nope"}); err == nil {
		t.Error("opened a device that is not there")
	} else {
		t.Log(err)
	}
	ctx, cancel := context.WithCancel(ctxT(t))
	seen := make(chan []Device, 9)
	res := make(chan error, 1)
	go func() { res <- WatchDevices(ctx, func(d []Device) { seen <- d }) }()
	<-seen
	pactl(t, "set-default-sink", "t2")
	select {
	case d = <-seen:
		if d[0].ID != "t2" || !d[0].Default {
			t.Errorf("after the change: %+v", d)
		}
	case <-time.After(5 * time.Second):
		t.Error("the change was not seen")
	}
	cancel()
	t.Log(<-res)
}

// The sound goes on elsewhere when its device is taken away, and on the
// server that comes back after a crash.
func TestServerLoss(t *testing.T) {
	kill, launch := startServer(t)
	p, err := Play(ctxT(t), &noise{f: stereo48, n: 1 << 40}, nil)
	if err != nil {
		t.Fatal(err)
	}
	defer p.Close()
	named, err := Open(ctxT(t), stereo48, &Options{Device: "t1"})
	if err != nil {
		t.Fatal(err)
	}
	defer named.Close()
	named.Write(make([]float32, 2*4800))
	time.Sleep(300 * time.Millisecond)

	// One device goes.
	for _, l := range strings.Split(pactl(t, "list", "short", "modules"), "\n") {
		if f := strings.Fields(l); len(f) > 2 && strings.Contains(l, "sink_name=t1") {
			pactl(t, "unload-module", f[0])
		}
	}
	rec := record(t, "t2")
	time.Sleep(700 * time.Millisecond)
	at := p.Position()
	got := rec()
	if n := len(got); n < 48000 || arrived(got[n-48000:], noiseIndex(got[n-48000:], at), 9600) != 9600 {
		t.Errorf("no sound on the other device at %d", at)
	}

	// The whole server goes.
	kill()
	launch()
	rec = record(t, "t1")
	time.Sleep(3 * time.Second) // the longest wait between two tries is 2 s
	at = p.Position()
	got = rec()
	if n := len(got); n < 48000 || arrived(got[n-48000:], noiseIndex(got[n-48000:], at), 9600) != 9600 {
		// After a restart PipeWire sometimes refuses the default device to
		// every program.
		cmd := exec.Command("pacat", "--raw")
		cmd.Stdin = bytes.NewReader(make([]byte, 4096))
		if out, err := cmd.CombinedOutput(); err != nil {
			t.Skipf("the server does not play for pacat either: %v, %s", err, out)
		}
		t.Errorf("no sound on the new server at %d", at)
	}
	// The device of the other stream is back too.
	if _, err := named.Write(make([]float32, 2*48000)); err != nil {
		t.Errorf("a stream on a named device: %v", err)
	}
}

// noiseIndex returns which frame of the noise got starts with, looking
// for it within two seconds before and after near, or -1.
func noiseIndex(got []float32, near int64) int64 {
	for f := max(0, near-96000); f < near+96000; f++ {
		if noiseAt(f, 0) == got[0] && noiseAt(f+1, 0) == got[2] {
			return f
		}
	}
	return -1
}

func TestServerFormats(t *testing.T) {
	startServer(t)
	defer record(t, "t1")() // keeps the null sink's own latency low
	for _, f := range []audio.Format{
		{SampleRate: 8000, Channels: 1},
		{SampleRate: 44100, Channels: 2},
		{SampleRate: 96000, Channels: 6},
		{SampleRate: 192000, Channels: 8, Layout: audio.Surround71},
		{SampleRate: 48000, Channels: 11},
		{SampleRate: MaxSampleRate, Channels: 2},
	} {
		p, err := Play(ctxT(t), &noise{f: f, n: int64(f.SampleRate) / 4}, nil)
		if err != nil {
			t.Errorf("%+v: %v", f, err)
			continue
		}
		start := time.Now()
		err = p.Wait(ctxT(t))
		if d := time.Since(start); err != nil || d < 200*time.Millisecond || d > 1500*time.Millisecond || p.Underruns() != 0 {
			t.Errorf("%+v: %v in %v, %d underruns", f, err, d, p.Underruns())
		}
		p.Close()
	}
}
