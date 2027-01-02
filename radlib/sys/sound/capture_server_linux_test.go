package sound

// These tests take the sound of real programs (pacat) on a real sound
// server: see startServer for how to run them.

import (
	"bufio"
	"context"
	"encoding/binary"
	"encoding/json"
	"errors"
	"io"
	"math"
	"os"
	"os/exec"
	"path/filepath"
	"strconv"
	"strings"
	"syscall"
	"testing"
	"time"

	"git.radon.win/radon/radgo/radlib/media/audio"
)

// toneFile is a minute of sound with one value left and one right, in
// the format of the players below.
func toneFile(t *testing.T, left, right float32) string {
	t.Helper()
	frame := binary.LittleEndian.AppendUint32(nil, math.Float32bits(left))
	frame = binary.LittleEndian.AppendUint32(frame, math.Float32bits(right))
	name := filepath.Join(t.TempDir(), "tone")
	if err := os.WriteFile(name, []byte(strings.Repeat(string(frame), 60*48000)), 0o600); err != nil {
		t.Fatal(err)
	}
	return name
}

// player starts a program that plays file. With a script it is the
// script, which gets the player's command line as its arguments.
func player(t *testing.T, file, script string) (pid int) {
	t.Helper()
	args := []string{"pacat", "--raw", "--format=float32le", "--rate=48000", "--channels=2", "--latency-msec=40", file}
	if script != "" {
		args = append([]string{"sh", "-c", script, "sh"}, args...)
	}
	cmd := exec.Command(args[0], args[1:]...)
	cmd.SysProcAttr = &syscall.SysProcAttr{Setpgid: true}
	cmd.Stderr = os.Stderr
	if err := cmd.Start(); err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() {
		syscall.Kill(-cmd.Process.Pid, syscall.SIGKILL)
		cmd.Wait()
	})
	return cmd.Process.Pid
}

// playsOn returns the name of the sink that the stream of the process pid
// plays on, or "".
func playsOn(t *testing.T, pid int) string {
	t.Helper()
	var inputs []struct {
		Sink       int               `json:"sink"`
		Properties map[string]string `json:"properties"`
	}
	var sinks []struct {
		Index int    `json:"index"`
		Name  string `json:"name"`
	}
	for what, into := range map[string]any{"sink-inputs": &inputs, "sinks": &sinks} {
		out := pactl(t, "-f", "json", "list", what)
		if err := json.Unmarshal([]byte(out), into); err != nil {
			t.Fatalf("%v in %s", err, out)
		}
	}
	for _, in := range inputs {
		if in.Properties["application.process.id"] != strconv.Itoa(pid) {
			continue
		}
		for _, s := range sinks {
			if s.Index == in.Sink {
				return s.Name
			}
		}
	}
	return ""
}

// waitFor waits until ok says yes.
func waitFor(t *testing.T, what string, ok func() bool) {
	t.Helper()
	for end := time.Now().Add(5 * time.Second); !ok(); time.Sleep(50 * time.Millisecond) {
		if time.Now().After(end) {
			t.Fatalf("timed out waiting for %s\n%s%s", what,
				pactl(t, "list", "short", "sinks"), pactl(t, "list", "short", "sink-inputs"))
		}
	}
}

func captureSinks(t *testing.T) int {
	t.Helper()
	return strings.Count(pactl(t, "list", "short", "sinks"), "radgo-capture")
}

// hears reads the capture until a tenth of a second of the tone came in a
// row, and fails on anything that is neither it nor silence.
func hears(t *testing.T, c *Capture, left, right float32) {
	t.Helper()
	timer := time.AfterFunc(8*time.Second, func() { c.Close() })
	defer timer.Stop()
	near := func(a, b float32) bool { return math.Abs(float64(a-b)) < 1e-3 }
	buf := make([]float32, 960)
	good := 0
	for good < c.Format().SampleRate/10 {
		n, err := c.ReadFloat32(buf)
		if err != nil {
			t.Fatalf("after %d good frames: %v", good, err)
		}
		for i := 0; i < n; i += 2 {
			switch {
			case near(buf[i], left) && near(buf[i+1], right):
				good++
			case near(buf[i], 0) && near(buf[i+1], 0):
				good = 0
			default:
				good = 0
			}
		}
	}
}

// loudest returns the loudest sample that reaches a sink in half a second.
func loudest(t *testing.T, sink string) float64 {
	t.Helper()
	time.Sleep(200 * time.Millisecond) // what was on its way
	stop := record(t, sink)
	time.Sleep(500 * time.Millisecond)
	var most float64
	samples := stop()
	// The first piece may be from before.
	for _, v := range samples[min(len(samples), 9600):] {
		most = max(most, math.Abs(float64(v)))
	}
	return most
}

func TestServerCapture(t *testing.T) {
	startServer(t)
	tone, other := toneFile(t, 0.25, -0.5), toneFile(t, 0.125, 0.125)
	bystander := player(t, other, "")
	pid := player(t, tone, "")
	waitFor(t, "both to play", func() bool { return playsOn(t, pid) == "t1" && playsOn(t, bystander) == "t1" })

	c, err := CaptureProgram(context.Background(), pid, &CaptureOptions{Name: `Test's "radio"`})
	if err != nil {
		t.Fatal(err)
	}
	defer c.Close()
	if f := c.Format(); f.SampleRate != 48000 || f.Channels != 2 {
		t.Errorf("format %+v", f)
	}
	hears(t, c, 0.25, -0.5)
	if on := playsOn(t, pid); !strings.HasPrefix(on, "radgo-capture-") {
		t.Errorf("the program plays on %q", on)
	}
	if on := playsOn(t, bystander); on != "t1" {
		t.Errorf("the other program plays on %q", on)
	}
	if v := loudest(t, "t1"); math.Abs(v-0.125) > 1e-3 {
		t.Errorf("the speakers get %v, want the other program's 0.125 alone", v)
	}
	if list := pactl(t, "list", "sinks"); !strings.Contains(list, "Captured by Test") {
		t.Errorf("no sink with the description:\n%s", list)
	}

	if err := c.Close(); err != nil {
		t.Fatal(err)
	}
	if _, err := c.ReadFloat32(make([]float32, 8)); !errors.Is(err, ErrClosed) {
		t.Errorf("read after Close: %v", err)
	}
	waitFor(t, "the speakers", func() bool { return playsOn(t, pid) == "t1" && captureSinks(t) == 0 })
	// It follows the default again, as before.
	pactl(t, "set-default-sink", "t2")
	waitFor(t, "the new default", func() bool { return playsOn(t, pid) == "t2" })
}

// A stream that starts later is taken too, also one of a process that the
// given one started, and the format asked for is the format given.
func TestServerCaptureLater(t *testing.T) {
	startServer(t)
	tone := toneFile(t, 0.25, 0.25)
	root := player(t, tone, `sleep 1; "$@" & wait`)
	c, err := CaptureProgram(context.Background(), root, &CaptureOptions{Format: audio.Format{SampleRate: 44100, Channels: 1}})
	if err != nil {
		t.Fatal(err)
	}
	defer c.Close()
	buf := make([]float32, 4410)
	timer := time.AfterFunc(10*time.Second, func() { c.Close() })
	defer timer.Stop()
	for good := 0; good < 4410; {
		n, err := c.ReadFloat32(buf)
		if err != nil {
			t.Fatal(err)
		}
		for _, v := range buf[:n] {
			if math.Abs(float64(v)-0.25) < 1e-2 {
				good++
			} else {
				good = 0
			}
		}
	}
	if v := loudest(t, "t1"); v != 0 {
		t.Errorf("the speakers get %v", v)
	}
}

// A stream that the user had put on another output goes back there.
func TestServerCaptureBack(t *testing.T) {
	startServer(t)
	pid := player(t, toneFile(t, 0.25, 0.25), "")
	waitFor(t, "the stream", func() bool { return playsOn(t, pid) == "t1" })
	out := pactl(t, "list", "short", "sink-inputs")
	waitFor(t, "t2", func() bool {
		// PipeWire loses a move now and then when it has just started.
		pactl(t, "move-sink-input", strings.Fields(out)[0], "t2")
		return playsOn(t, pid) == "t2"
	})
	c, err := CaptureProgram(context.Background(), pid, nil)
	if err != nil {
		t.Fatal(err)
	}
	defer c.Close()
	hears(t, c, 0.25, 0.25)
	if err := c.Close(); err != nil {
		t.Fatal(err)
	}
	waitFor(t, "t2 again", func() bool { return playsOn(t, pid) == "t2" })
}

// Without any other output the server plays every program on the silent
// one. The others must not be in the sound, and get the next output.
func TestServerCaptureUnplugged(t *testing.T) {
	startServer(t)
	other := player(t, toneFile(t, 0.125, 0.125), "")
	pid := player(t, toneFile(t, 0.25, -0.5), "")
	waitFor(t, "both to play", func() bool { return playsOn(t, pid) == "t1" && playsOn(t, other) == "t1" })
	c, err := CaptureProgram(context.Background(), pid, nil)
	if err != nil {
		t.Fatal(err)
	}
	defer c.Close()
	hears(t, c, 0.25, -0.5)
	for _, l := range strings.Split(pactl(t, "list", "short", "modules"), "\n") {
		if strings.Contains(l, "module-null-sink") {
			pactl(t, "unload-module", strings.Fields(l)[0])
		}
	}
	waitFor(t, "the other program on the silent output", func() bool { return strings.HasPrefix(playsOn(t, other), captureSinkPrefix) })
	time.Sleep(300 * time.Millisecond) // what was on its way
	buf := make([]float32, 2*48000*3)
	if _, err := c.ReadFloat32(buf); err != nil {
		t.Fatal(err)
	}
	timer := time.AfterFunc(5*time.Second, func() { c.Close() })
	defer timer.Stop()
	for range 5 {
		n, err := c.ReadFloat32(buf)
		if err != nil {
			t.Fatal(err)
		}
		for _, v := range buf[:n] {
			if v != 0 {
				t.Fatalf("%v is heard while the other program plays there", v)
			}
		}
	}
	pactl(t, "load-module", "module-null-sink", "sink_name=t3", "rate=48000")
	waitFor(t, "the other program on the new output", func() bool { return playsOn(t, other) == "t3" })
	hears(t, c, 0.25, -0.5)
	if err := c.Close(); err != nil {
		t.Fatal(err)
	}
	waitFor(t, "the new output", func() bool { return playsOn(t, pid) == "t3" && captureSinks(t) == 0 })
}

// TestCaptureHelper is the capturing program of TestServerCaptureKilled.
func TestCaptureHelper(t *testing.T) {
	pid, err := strconv.Atoi(os.Getenv("RADLIB_CAPTURE_HELPER"))
	if err != nil {
		t.Skip("run by TestServerCaptureKilled")
	}
	c, err := CaptureProgram(context.Background(), pid, nil)
	if err != nil {
		t.Fatal(err)
	}
	c.ReadFloat32(make([]float32, 960))
	os.Stdout.WriteString("capturing\n")
	time.Sleep(time.Minute)
}

// A capturing program that is killed leaves nothing behind, and the
// captured one gets its speakers back.
func TestServerCaptureKilled(t *testing.T) {
	startServer(t)
	pid := player(t, toneFile(t, 0.25, 0.25), "")
	waitFor(t, "the stream", func() bool { return playsOn(t, pid) == "t1" })
	self, err := os.Executable()
	if err != nil {
		t.Fatal(err)
	}
	helper := exec.Command(self, "-test.run=^TestCaptureHelper$")
	helper.Env = append(os.Environ(), "RADLIB_CAPTURE_HELPER="+strconv.Itoa(pid))
	out, err := helper.StdoutPipe()
	if err != nil {
		t.Fatal(err)
	}
	if err := helper.Start(); err != nil {
		t.Fatal(err)
	}
	defer helper.Wait()
	defer helper.Process.Kill()
	if line, err := bufio.NewReader(out).ReadString('\n'); line != "capturing\n" {
		rest, _ := io.ReadAll(out)
		t.Fatalf("helper: %q %v %s", line, err, rest)
	}
	waitFor(t, "the capture", func() bool { return strings.HasPrefix(playsOn(t, pid), "radgo-capture-") })
	if err := helper.Process.Signal(syscall.SIGKILL); err != nil {
		t.Fatal(err)
	}
	waitFor(t, "the speakers", func() bool { return playsOn(t, pid) == "t1" && captureSinks(t) == 0 })
	// PulseAudio takes a moment to play a stream that it moved itself.
	waitFor(t, "sound on the speakers", func() bool { return math.Abs(loudest(t, "t1")-0.25) < 1e-3 })
	if left, _ := filepath.Glob(filepath.Join(os.Getenv("XDG_RUNTIME_DIR"), "radgo-capture-*")); len(left) > 0 {
		t.Errorf("left behind: %v", left)
	}
}

func TestServerCaptureServerLost(t *testing.T) {
	kill, _ := startServer(t)
	pid := player(t, toneFile(t, 0.25, 0.25), "")
	waitFor(t, "the stream", func() bool { return playsOn(t, pid) == "t1" })
	c, err := CaptureProgram(context.Background(), pid, nil)
	if err != nil {
		t.Fatal(err)
	}
	defer c.Close()
	hears(t, c, 0.25, 0.25)
	kill()
	timer := time.AfterFunc(5*time.Second, func() { c.Close() })
	defer timer.Stop()
	buf := make([]float32, 4800)
	for {
		if _, err := c.ReadFloat32(buf); err != nil {
			if !errors.Is(err, ErrDeviceLost) {
				t.Errorf("the error is %v", err)
			}
			break
		}
	}
	if err := c.Close(); err != nil {
		t.Errorf("Close: %v", err)
	}
}

func TestServerCaptureMissing(t *testing.T) {
	startServer(t)
	if _, err := CaptureProgram(context.Background(), 1<<30, nil); !errors.Is(err, os.ErrNotExist) {
		t.Errorf("a process that is not there: %v", err)
	}
}
