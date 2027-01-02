// Package sound plays sound on the computer's output device, with no C
// code. It takes the samples of any audio.Source: a decoder such as
// media/mp3, media/opus, media/vorbis, media/flac or media/wav, a filter
// of media/audio/dsp, or samples the program makes itself.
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
// lost. A device named in Options.Device is opened again when it comes
// back at once, after a change of its settings for example; on Linux the
// sound server also moves the sound to another device by itself. When
// nothing can be opened for about 5 seconds the error matches
// ErrDeviceLost. While the sound is paused nothing is tried.
//
// Devices lists the devices, WatchDevices reports changes, for a menu to
// choose from, and SetDevice moves a sound that plays.
//
// # One track after another
//
// OnEnd and Wait come when the last sample was heard, too late to start
// the next track without a gap. For that, give Play one source that goes
// on with the next track's samples by itself.
//
// # One program's sound
//
// CaptureProgram takes the sound that one program plays, to send it
// somewhere else, such as a network speaker. The Capture is an
// audio.Source:
//
//	cmd := exec.Command("firefox")
//	if err := cmd.Start(); err != nil { ... }
//	c, err := sound.CaptureProgram(ctx, cmd.Process.Pid, nil)
//	if err != nil { ... }
//	defer c.Close()
//	buf := make([]float32, 4800)
//	for {
//		n, err := c.ReadFloat32(buf)
//		if err != nil { ... }
//		send(buf[:n])
//	}
//
// On Linux the program is silent on this computer meanwhile, and gets its
// speakers back when the capturing program ends, however it ends. Windows
// gives a copy of the sound and the program is still heard (Capture.Heard).
// On macOS 14.2 and later the program is silent too, and the user is asked for
// permission first. See CaptureProgram for the details.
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
//     permission is needed, and no run loop. The latency is at least 40 ms.
//
// On other systems every call gives an error that matches ErrNoDevice and
// errors.ErrUnsupported.
//
// # Status
//
// Stable: inside the compatibility promise (API.md, "Stability and
// experimental packages"). The Linux backend is tested sample for sample
// against real PulseAudio 16.1 and PipeWire 1.0.5 servers with a virtual
// device; the Windows backend is tested under Wine 9.0. The macOS backend is
// tested against a stand-in for Audio Queues, and on GitHub's Macs it plays to
// their virtual devices. The live test has also passed on real Fedora,
// Windows 11 and macOS machines. Played by ear, macOS was clean; on one
// Windows 11 PC short skips were heard, and Windows' own PlaySound skipped as
// often there (#183). The BSDs use the Linux backend and are not tested.
//
// CaptureProgram and its types are experimental. On Linux they are tested
// against real PulseAudio 16.1 and 17.0 and PipeWire 1.0.5 servers with
// virtual devices, on macOS 15 and 26 on GitHub's Macs.
package sound
