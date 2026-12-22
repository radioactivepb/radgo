package sound

import (
	"context"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"time"

	"git.radon.win/radon/radgo/radlib/media/audio"
)

// Errors that callers branch on. Match them with errors.Is.
var (
	// ErrNoDevice says that there is nothing to play on: no output
	// device, no sound server, or no device with the ID asked for.
	ErrNoDevice = errors.New("sound: no output device")

	// ErrDeviceLost says that the device a Stream played on is gone and
	// that it could not go on with another one.
	ErrDeviceLost = errors.New("sound: output device lost")

	// ErrClosed is returned by the methods of a closed Stream or Player.
	ErrClosed = errors.New("sound: closed")
)

// Limits and defaults.
const (
	// DefaultLatency is the latency used when Options.Latency is 0.
	DefaultLatency = 100 * time.Millisecond
	// MinLatency and MaxLatency bound Options.Latency: values outside
	// are moved to the nearer one. On macOS the least is 40 ms.
	MinLatency = 10 * time.Millisecond
	MaxLatency = 2 * time.Second
	// MaxSampleRate is the highest sample rate Open and Play take.
	MaxSampleRate = 384000
	// MaxChannels is the highest channel count Open and Play take. A
	// system may refuse fewer.
	MaxChannels = 32
)

// Options configures Open and Play. The zero value is the defaults.
type Options struct {
	// Name is the name of the program as the user reads it, for the
	// system's volume mixer. Empty means the name of the executable on
	// Linux and what the system shows by itself on Windows. macOS has no
	// such list.
	Name string

	// Device is the Device.ID to play on. Empty means the system's
	// default device, also when the default changes later. SetDevice
	// changes it.
	Device string

	// Latency is how much sound is queued ahead: the time a change made
	// to the samples (or SetVolume) takes to be heard, and the time the
	// program may be busy with something else before the sound has a
	// gap. Zero means DefaultLatency. The system may add some of its
	// own, and wireless headphones do.
	Latency time.Duration
}

// Device is an output device.
type Device struct {
	// ID names the device in Options.Device. It stays the same over
	// restarts of the program and, as a rule, of the computer.
	ID string
	// Name is the name to show to the user.
	Name string
	// Default says that sound with no device of its own plays here now.
	Default bool
	// SampleRate and Channels are what the device runs at, or 0 when
	// the system does not say. Any other format is converted.
	SampleRate int
	Channels   int
}

// Devices returns the output devices, the default one first. A system
// that works but has no devices gives an empty list; a missing sound
// server gives an error that matches ErrNoDevice.
func Devices(ctx context.Context) ([]Device, error) {
	if err := ctx.Err(); err != nil {
		return nil, fmt.Errorf("sound: listing devices: %w", err)
	}
	d, err := listDevices(ctx)
	if err != nil {
		return nil, err
	}
	return sortDevices(d), nil
}

// sortDevices moves the default device to the front.
func sortDevices(d []Device) []Device {
	for i := range d {
		if d[i].Default && i > 0 {
			def := d[i]
			copy(d[1:i+1], d[:i])
			d[0] = def
			break
		}
	}
	return d
}

// WatchDevices calls onChange with the list of devices at once and again
// after every change of the list or of the default device. It returns
// when ctx ends, with an error that wraps ctx.Err(), or at once when the
// devices cannot be listed, with the error of Devices. If the sound system
// goes away later, the list is empty until it is back. onChange runs on
// the calling goroutine and may keep the slice.
func WatchDevices(ctx context.Context, onChange func([]Device)) error {
	return watchWith(ctx, onChange, watchDevices)
}

// rewatchWait is the wait before looking for a sound system again.
var rewatchWait = 2 * time.Second

func watchWith(ctx context.Context, onChange func([]Device), watch func(context.Context, func([]Device)) error) error {
	var last []Device
	first := true
	report := func(d []Device) {
		d = sortDevices(d)
		if !first && equalDevices(last, d) {
			return
		}
		first = false
		last = append([]Device(nil), d...)
		onChange(d)
	}
	for {
		err := watch(ctx, report)
		if first || ctx.Err() != nil {
			return err
		}
		report([]Device{})
		select {
		case <-time.After(rewatchWait):
		case <-ctx.Done():
			return fmt.Errorf("sound: watching devices: %w", ctx.Err())
		}
	}
}

func equalDevices(a, b []Device) bool {
	if len(a) != len(b) {
		return false
	}
	for i := range a {
		if a[i] != b[i] {
			return false
		}
	}
	return true
}

// config is what a backend opens.
type config struct {
	name    string // may be empty
	device  string // may be empty
	rate    int
	chans   int
	layout  audio.Layout // 0 or chans bits
	latency int          // frames, at least 1
}

func newConfig(f audio.Format, opt *Options) (config, error) {
	if opt == nil {
		opt = &Options{}
	}
	switch {
	case f.SampleRate < 1 || f.Channels < 1:
		return config{}, fmt.Errorf("sound: invalid format: %d Hz, %d channels", f.SampleRate, f.Channels)
	case f.SampleRate > MaxSampleRate:
		return config{}, fmt.Errorf("sound: sample rate %d is over %d: %w", f.SampleRate, MaxSampleRate, errors.ErrUnsupported)
	case f.Channels > MaxChannels:
		return config{}, fmt.Errorf("sound: %d channels are over %d: %w", f.Channels, MaxChannels, errors.ErrUnsupported)
	case f.Layout != 0 && f.Layout.Channels() != f.Channels:
		return config{}, fmt.Errorf("sound: invalid format: layout %#x for %d channels", uint32(f.Layout), f.Channels)
	case strings.ContainsRune(opt.Name, 0) || strings.ContainsRune(opt.Device, 0):
		return config{}, errors.New("sound: NUL in Options.Name or Options.Device")
	}
	lat := opt.Latency
	if lat == 0 {
		lat = DefaultLatency
	}
	lat = min(max(lat, MinLatency), MaxLatency)
	c := config{name: opt.Name, device: opt.Device, rate: f.SampleRate, chans: f.Channels, layout: f.Layout,
		latency: max(1, int(int64(lat)*int64(f.SampleRate)/int64(time.Second)))}
	if c.layout == 0 {
		c.layout = audio.DefaultLayout(f.Channels)
	}
	return c, nil
}

// programName is the executable's name without folder and extension.
func programName() string {
	p, err := os.Executable()
	if err != nil {
		p = os.Args[0]
	}
	return strings.TrimSuffix(filepath.Base(p), ".exe")
}

// frames converts a time to frames at a rate.
func frames(d time.Duration, rate int) int {
	return int(d.Seconds() * float64(rate))
}

// duration converts frames to a time.
func duration(n, rate int) time.Duration {
	return time.Duration(float64(n) / float64(rate) * float64(time.Second))
}
