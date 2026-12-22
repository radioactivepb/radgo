// Package sound plays sound on the computer's output device, with no C
// code. It takes the samples of any audio.Source: a decoder such as
// media/flac or media/wav, a filter of media/audio/dsp, or samples the
// program makes itself.
//
// Play runs a source from its own goroutine and has what a music player
// or a notification sound needs:
//
//	dec, err := flac.NewReader(file, nil)
//	if err != nil { ... }
//	p, err := sound.Play(ctx, dec, nil)
//	if err != nil { ... }
//	defer p.Close()
//	p.SetVolume(0.5)
//	p.SeekFrame(30 * int64(dec.Format().SampleRate)) // to 0:30
//	err = p.Wait(ctx) // until the last sample was heard
//
// Open gives a Stream instead, for a program that makes its samples as
// it goes, such as a game or a synthesizer: Write queues samples and
// waits while the queue is full, Drain waits until all was heard.
//
// # Formats
//
// A source keeps its own sample rate and channels; the system converts
// them to what the device runs at. To choose how that is done, put a
// dsp.Resampler or dsp.Remix in front. Samples past full scale are cut
// off; a dsp.Gain in front limits them without that distortion.
//
// # Latency
//
// Options.Latency (100 ms by default) is how much sound is queued ahead.
// A shorter one makes a new sound, a volume change and a changed filter
// heard sooner; a longer one rides over a longer pause of the program.
// Underruns counts the gaps. Pause, Flush and SeekFrame act at once
// whatever the latency is.
//
// # Devices
//
// With no Options.Device a Stream plays on the system's default device
// and follows it. When the user picks another default, or unplugs the
// headphones, the sound goes on there; up to a latency of it can be
// lost. When no device can be opened for about 5 seconds, or the device
// named in Options.Device goes away, the error matches ErrDeviceLost; on
// Linux the sound server moves the sound to another device by itself.
// Devices lists the devices and WatchDevices reports changes, for a menu
// to choose from.
//
// # Platforms
//
//   - Linux and the BSDs: the PulseAudio protocol, spoken directly over
//     the server's Unix socket. PipeWire serves it too, through
//     pipewire-pulse, which desktops install. $PULSE_SERVER names another
//     server, also over TCP. A system with neither gives ErrNoDevice: this
//     package does not open ALSA or OSS devices. A Flatpak needs
//     --socket=pulseaudio.
//   - Windows 10 and later: WASAPI in shared mode.
//   - macOS: Audio Queue Services in the AudioToolbox framework. No
//     permission is needed, and no run loop.
//
// On other systems every call gives an error that matches ErrNoDevice and
// errors.ErrUnsupported.
//
// # Status
//
// Experimental: the Linux backend is tested sample for sample against real
// PulseAudio 16.1 and PipeWire 1.0.5 servers with a virtual device, not
// yet by ear on a sound card. The Windows and macOS backends have not
// played on a real machine.
package sound
