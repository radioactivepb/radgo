// Package airplay plays sound on AirPlay 2 speakers: HomePods, Apple TVs,
// Macs and other makers' speakers, one or several at once and in step. It is
// the sending side only, in pure Go.
//
// # Quick start
//
// Find the speakers, connect one, and write 16 bit stereo sound with
// 44100 frames a second:
//
//	found, err := airplay.Browse(ctx)
//	...
//	s := airplay.NewSender(id, &airplay.Options{Name: "My Player"})
//	defer s.Close()
//	sp, err := s.Connect(ctx, device, &airplay.ConnectOptions{Volume: 0.3})
//	...
//	_, err = io.Copy(s, pcm)
//	err = s.Drain(ctx) // until the last of it was heard
//
// The Identity is what the computer is to the speakers. Make it once with
// NewIdentity and keep it. A speaker that wants a PIN or password makes
// Connect fail with ErrPairing: StartPairing and Pairing.Finish give the Peer
// to keep and to pass to Connect.
//
// # Music and live sound
//
// Music is there before it is heard. Write takes up to Options.Buffer of it
// ahead and then waits, and the speakers get it as early as they take it,
// which rides over gaps in the Wi-Fi. A pause, a jump and a change of the
// volume are still heard at once: Pause, Resume and Flush don't wait for
// what is buffered, and Pause keeps it.
//
// Live sound, such as that of a game or of another program, can't be sent
// before it exists. With Options.Live, Write never waits, and all of the
// sound is heard Options.Delay after it was written. A source whose clock is
// a little off is stretched or squeezed by less than 0.04 percent to keep
// that so. ExampleSender_Write sends the sound of another program this way.
//
// # The delay
//
// Options.Delay is the time from the first Write, or from Resume, until it is
// heard, and with Options.Live for all of the sound. Within it a lost packet
// has to be missed, asked for and sent again. So a short one suits wired
// networks and good Wi-Fi, and a long one poor Wi-Fi. A HomePod mini
// says that it needs 68 ms of it for itself. In fact some 20 ms more go by,
// as a Sender starts a few packets later than the delay alone asks for.
//
// # Clocks and ports
//
// Speakers play in step because they share a clock. HomePods want PTP for
// it, which has the fixed UDP ports 319 and 320. Windows and macOS let every
// program open those. Linux keeps ports below 1024 for programs with the
// capability cap_net_bind_service. An app there can have a small helper with
// that capability open the two and hand them over, and return them from
// Options.ClockPorts. Without the ports, Connect fails with ErrClockPorts for
// a HomePod, and other speakers get NTP.
//
// The PTP messages follow those of Music Assistant's airplay-cli.
//
// Speakers also send to this computer on UDP ports FirstPort to LastPort, two
// for each, which a firewall has to let in.
//
// # Two kinds of stream
//
// AirPlay 2 has realtime streams, over UDP and at most 2 s ahead, and buffered
// ones, over TCP and many seconds ahead. A Sender uses buffered ones for
// HomePods, Apple TVs and Macs that take them, unless the sound is live, and
// realtime ones for everything else: other makers' speakers may take the
// buffered kind and play nothing, as Shairport Sync does. All keep to the same time. The sound goes as Apple Lossless, not
// compressed, which is 1.4 Mbit/s for each speaker.
//
// # Security
//
// Speakers are untrusted: all that comes from the network has a limit. A
// speaker that needs no PIN is not authenticated (see auth/homekit), so
// someone on the network can pose as it and hear the sound. Its clock is not
// authenticated either: who can send packets in the speaker's name can stop
// the sound.
//
// # Not supported
//
// The first version of AirPlay, receiving, video, titles and artwork, the
// buttons of the speaker, more than two channels, and other sample rates: put
// a resampler of media/audio/dsp in front.
//
// Apple does not document the protocol. This follows what is publicly known
// of it, and the behaviour of other senders.
//
// # Status
//
// Experimental: the protocol is not public and can change. By ear it has been
// checked on one HomePod mini only, with software 27.3: both kinds of stream,
// Pause, Resume and Flush, with a delay of 300 ms. The realtime kind is that of
// RadMusic, which has also played on a Mac and an Apple TV with a delay of
// 1.5 s. Shairport Sync 4.3.7 and 5.9 played the realtime kind into a file.
// Three of them on one computer, and so mostly by one clock, stayed within a
// few ms of each other for three hours at delays of 100 and 200 ms. One whose
// clock was made to run 80 millionths fast ended 24 ms early. With Apple's
// speakers, delays under 300 ms, several at once and hours of playing are
// tested only against the speaker in this package's tests.
//
// A HomePod can get into a state in which it takes a stream and plays nothing,
// or sounds wrong with other senders too. Stats can't show that. A restart of
// the HomePod helped.
package airplay

import (
	"errors"
	"net/netip"
	"strings"
)

// The format of the sound a Sender takes: signed 16 bit little-endian,
// interleaved.
const (
	SampleRate = 44100
	Channels   = 2
	frameBytes = 2 * Channels
)

// Errors of Connect, StartPairing and Finish, to be tested with errors.Is.
var (
	// ErrPairing means that the speaker wants to be paired first, or again:
	// see StartPairing. Anyone on the network can cause it, so keep the old
	// Peer until there is a new one.
	ErrPairing = errors.New("airplay: the speaker has to be paired first")
	// ErrRefused means that the speaker's settings don't let this computer
	// play on it.
	ErrRefused = errors.New("airplay: the speaker refused")
	// ErrUnreachable means that no connection to the speaker could be made,
	// or that it hung up or stopped answering.
	ErrUnreachable = errors.New("airplay: can't reach the speaker")
	// ErrBlocked means that the speaker could be reached, but could not
	// reach this computer to ask for the time: a firewall blocks it.
	ErrBlocked = errors.New("airplay: the speaker can't reach this computer")
	// ErrClockPorts means that the speaker needs PTP, and that UDP ports 319
	// and 320 could not be opened. The error matches the cause too, such as
	// fs.ErrPermission.
	ErrClockPorts = errors.New("airplay: can't open UDP ports 319 and 320, which this speaker needs")
	// ErrWrongPIN means that the PIN or password was not right.
	ErrWrongPIN = errors.New("airplay: wrong PIN or password")
	// ErrProtocol means that an answer of the speaker makes no sense.
	ErrProtocol = errors.New("airplay: invalid answer")
	// ErrClosed means that the Sender was closed.
	ErrClosed = errors.New("airplay: closed")
)

// Feature bits a Device announces.
const (
	featAudio        = 1 << 9
	featUnifiedMedia = 1 << 38
	featBuffered     = 1 << 40
	featPTP          = 1 << 41
	featSystemPair   = 1 << 43
	featHomeKit      = 1 << 46 // pairing with a PIN
	featCorePairing  = 1 << 48 // transient pairing
)

// Status flags a Device announces.
const (
	flagPIN         = 1 << 3
	flagPassword    = 1 << 7
	flagPairOnce    = 1 << 9
	flagStereoFirst = 1 << 13 // the leader of a stereo pair
	flagPlaying     = 1 << 20 // seen on a HomePod mini, see checkStart
)

// Device is a speaker on the network, as Browse finds it. An app can store it
// to connect without waiting for Browse, but its addresses may change.
type Device struct {
	ID       string       // stays the same, as "AA:BB:CC:DD:EE:FF"
	Name     string       // as the user named it, or the stereo pair
	Model    string       // such as "AudioAccessory5,1"; may be empty
	Addrs    []netip.Addr // tried in turn, IPv4 first
	Port     uint16       // TCP
	Features uint64       // the feature bits that it announces
	Flags    uint64       // the status bits that it announces

	pair string // the same for both halves of a stereo pair
}

// Kind is what a Device is, for choosing an icon or words.
type Kind int

// The kinds of Device.
const (
	OtherDevice Kind = iota // a speaker or TV of another maker
	HomePod
	AppleTV
	Mac
)

// Kind tells what d is by its model name.
func (d Device) Kind() Kind {
	switch {
	case strings.HasPrefix(d.Model, "AudioAccessory"):
		return HomePod
	case strings.HasPrefix(d.Model, "AppleTV"):
		return AppleTV
	case strings.HasPrefix(d.Model, "Mac"), strings.HasPrefix(d.Model, "iMac"):
		return Mac
	}
	return OtherDevice
}

// shairport reports whether d is the receiver Shairport Sync. It plays
// buffered streams only as AAC, which this package doesn't send, and it takes
// a PTP clock without asking for the time. Its version 5 calls itself by
// one word.
func (d Device) shairport() bool {
	return d.Model == "Shairport Sync" || d.Model == "ShairportSync"
}

// playable reports whether this package can play on d at all.
func (d Device) playable() bool {
	return d.ID != "" && d.Port != 0 && d.Features&featAudio != 0 &&
		d.Features&(featHomeKit|featCorePairing|featSystemPair|featUnifiedMedia) != 0
}

// addrs is the addresses to try, IPv4 first. IPv6 link-local addresses need
// a zone, so those without one are left out.
func (d Device) addrs() []netip.AddrPort {
	var v4, v6 []netip.AddrPort
	for _, a := range d.Addrs {
		a = a.Unmap()
		ap := netip.AddrPortFrom(a, d.Port)
		switch {
		case !a.IsValid():
		case a.Is4():
			v4 = append(v4, ap)
		case !a.IsLinkLocalUnicast() || a.Zone() != "":
			v6 = append(v6, ap)
		}
	}
	all := append(v4, v6...)
	return all[:min(len(all), maxAddrs)]
}
