//go:build unix && !darwin

package sound

import (
	"encoding/binary"
	"errors"
	"fmt"
	"strings"

	"git.radon.win/radon/radgo/radlib/media/audio"
)

// The PulseAudio native protocol: numbers and the tagged values of its
// packets ("tagstructs"). It is defined by the implementations only; the
// numbers here were read from PipeWire's server for it
// (src/modules/module-protocol-pulse, MIT licence).

// paVersion is the protocol version spoken: the last one before the
// device lists grew fields that are of no use here. PulseAudio 8 (2016)
// and every PipeWire serve it. An older server lowers it.
const paVersion = 32

// paMinVersion is what the packets below need (PulseAudio 0.9.21, 2009).
const paMinVersion = 21

const (
	paCmdError           = 0
	paCmdReply           = 2
	paCmdCreatePlayback  = 3
	paCmdAuth            = 8
	paCmdSetClientName   = 9
	paCmdDrainPlayback   = 12
	paCmdGetLatency      = 14
	paCmdGetServerInfo   = 20
	paCmdGetSinkInfoList = 22
	paCmdSubscribe       = 35
	paCmdCorkPlayback    = 41
	paCmdFlushPlayback   = 42
	paCmdRequest         = 61
	paCmdUnderflow       = 63
	paCmdStreamKilled    = 64
	paCmdSubscribeEvent  = 66
)

const (
	paInvalid        = 0xFFFFFFFF
	paSampleFloat32  = 5 // little-endian
	paCookieLen      = 256
	paSubscribeSink  = 0x0001
	paSubscribeSrv   = 0x0080
	paErrAccess      = 1
	paErrInvalid     = 3
	paErrNoEntity    = 5
	paErrAuthKey     = 9
	paErrTerminated  = 11
	paErrNotSupport  = 19
	paVolumeNormal   = 0x10000
	paDescriptorSize = 20
)

// paError is an error reply.
type paError uint32

func (e paError) Error() string {
	switch e {
	case paErrAccess:
		return "access denied"
	case paErrInvalid:
		return "invalid argument"
	case paErrNoEntity:
		return "no such device"
	case paErrAuthKey:
		return "no authentication key"
	case paErrTerminated:
		return "connection terminated"
	case paErrNotSupport:
		return "not supported"
	}
	return fmt.Sprintf("error %d", uint32(e))
}

// paChannels are the server's numbers for the bits of audio.Layout.
var paChannels = [...]byte{
	1,  // FrontLeft
	2,  // FrontRight
	3,  // FrontCenter
	7,  // LowFrequency
	5,  // BackLeft
	6,  // BackRight
	8,  // FrontLeftOfCenter
	9,  // FrontRightOfCenter
	4,  // BackCenter
	10, // SideLeft
	11, // SideRight
	44, // TopCenter
	45, // TopFrontLeft
	47, // TopFrontCenter
	46, // TopFrontRight
	48, // TopBackLeft
	50, // TopBackCenter
	49, // TopBackRight
}

const (
	paChannelMono = 0
	paChannelAux0 = 12
)

// paChannelMap returns the server's position of each channel.
func paChannelMap(l audio.Layout, chans int) []byte {
	if l == audio.Mono {
		return []byte{paChannelMono}
	}
	m := make([]byte, 0, chans)
	for i, p := range paChannels {
		if l&(1<<i) != 0 {
			m = append(m, p)
		}
	}
	if len(m) == chans {
		return m
	}
	m = m[:0]
	for i := range chans {
		m = append(m, byte(paChannelAux0+i))
	}
	return m
}

// paWriter builds a tagstruct.
type paWriter struct{ b []byte }

func (w *paWriter) u32raw(v uint32) { w.b = binary.BigEndian.AppendUint32(w.b, v) }
func (w *paWriter) u32(v uint32)    { w.b = append(w.b, 'L'); w.u32raw(v) }
func (w *paWriter) u8(v byte)       { w.b = append(w.b, 'B', v) }
func (w *paWriter) str(s string)    { w.b = append(append(append(w.b, 't'), s...), 0) }
func (w *paWriter) null()           { w.b = append(w.b, 'N') }

func (w *paWriter) bools(v ...bool) {
	for _, on := range v {
		if on {
			w.b = append(w.b, '1')
		} else {
			w.b = append(w.b, '0')
		}
	}
}

func (w *paWriter) arbitrary(p []byte) {
	w.b = append(w.b, 'x')
	w.u32raw(uint32(len(p)))
	w.b = append(w.b, p...)
}

func (w *paWriter) timeval(sec, usec uint32) {
	w.b = append(w.b, 'T')
	w.u32raw(sec)
	w.u32raw(usec)
}

func (w *paWriter) sampleSpec(format, chans byte, rate uint32) {
	w.b = append(w.b, 'a', format, chans)
	w.u32raw(rate)
}

func (w *paWriter) channelMap(m []byte) {
	w.b = append(w.b, 'm', byte(len(m)))
	w.b = append(w.b, m...)
}

func (w *paWriter) volume(chans int) {
	w.b = append(w.b, 'v', byte(chans))
	for range chans {
		w.u32raw(paVolumeNormal)
	}
}

// proplist takes keys and values in turn and leaves out empty values.
func (w *paWriter) proplist(kv ...string) {
	w.b = append(w.b, 'P')
	for i := 0; i+1 < len(kv); i += 2 {
		if kv[i+1] == "" {
			continue
		}
		w.str(kv[i])
		w.u32(uint32(len(kv[i+1]) + 1))
		w.arbitrary(append([]byte(kv[i+1]), 0))
	}
	w.null()
}

// errPacket says that a packet is not what the protocol prescribes.
var errPacket = errors.New("malformed packet")

// paReader reads a tagstruct. After the first mistake every read gives
// zero and err is set. It never reads outside b.
type paReader struct {
	b   []byte
	err error
}

func (r *paReader) take(n int) []byte {
	if r.err != nil || n < 0 || n > len(r.b) {
		r.err = errPacket
		return nil
	}
	p := r.b[:n]
	r.b = r.b[n:]
	return p
}

func (r *paReader) tag(t byte) {
	if p := r.take(1); p != nil && p[0] != t {
		r.err = errPacket
	}
}

func (r *paReader) raw32() uint32 {
	if p := r.take(4); p != nil {
		return binary.BigEndian.Uint32(p)
	}
	return 0
}

func (r *paReader) raw64() uint64 {
	if p := r.take(8); p != nil {
		return binary.BigEndian.Uint64(p)
	}
	return 0
}

func (r *paReader) raw8() byte {
	if p := r.take(1); p != nil {
		return p[0]
	}
	return 0
}

func (r *paReader) u32() uint32 { r.tag('L'); return r.raw32() }
func (r *paReader) u8() byte    { r.tag('B'); return r.raw8() }
func (r *paReader) u64() uint64 { r.tag('R'); return r.raw64() }
func (r *paReader) s64() int64  { r.tag('r'); return int64(r.raw64()) }
func (r *paReader) usec() uint64 {
	r.tag('U')
	return r.raw64()
}

func (r *paReader) boolean() bool {
	switch r.raw8() {
	case '1':
		return true
	case '0':
		return false
	}
	r.err = errPacket
	return false
}

// str reads a string; the null string is "".
func (r *paReader) str() string {
	switch r.raw8() {
	case 'N':
		return ""
	case 't':
		for i, c := range r.b {
			if c == 0 {
				s := string(r.b[:i])
				r.b = r.b[i+1:]
				return s
			}
		}
	}
	r.err = errPacket
	return ""
}

func (r *paReader) timeval() { r.tag('T'); r.take(8) }

func (r *paReader) sampleSpec() (format, chans byte, rate uint32) {
	r.tag('a')
	return r.raw8(), r.raw8(), r.raw32()
}

func (r *paReader) channelMap() { r.tag('m'); r.take(int(r.raw8())) }
func (r *paReader) cvolume()    { r.tag('v'); r.take(4 * int(r.raw8())) }
func (r *paReader) volume()     { r.tag('V'); r.take(4) }

func (r *paReader) proplist() { r.props(nil) }

// props reads a property list and gives each key and value to add, when
// that is not nil. The values lose the zero byte that ends a string.
func (r *paReader) props(add func(key, value string)) {
	r.tag('P')
	for r.err == nil {
		if len(r.b) > 0 && r.b[0] == 'N' {
			r.take(1)
			return
		}
		key := r.str()
		n := r.u32()
		r.tag('x')
		if r.raw32() != n {
			r.err = errPacket
		}
		value := r.take(int(min(n, 1<<30)))
		if add != nil && r.err == nil {
			add(key, strings.TrimRight(string(value), "\x00"))
		}
	}
}

func (r *paReader) formatInfo() {
	r.tag('f')
	r.u8()
	r.proplist()
}

// paSink is what a device list entry says.
type paSink struct {
	index      uint32
	name, desc string
	chans      byte
	rate       uint32
}

// sink reads one entry of a GET_SINK_INFO_LIST reply.
func (r *paReader) sink(version uint32) (s paSink) {
	s.index = r.u32()
	s.name = r.str()
	s.desc = r.str()
	_, s.chans, s.rate = r.sampleSpec()
	r.channelMap()
	r.u32() // module
	r.cvolume()
	r.boolean() // muted
	r.u32()     // monitor source
	r.str()
	r.usec()     // latency
	r.str()      // driver
	r.u32()      // flags
	r.proplist() // from version 13
	r.usec()     // configured latency
	r.volume()   // from 15: base volume
	r.u32()      // state
	r.u32()      // volume steps
	r.u32()      // card
	// From 16: ports.
	for n := r.u32(); n > 0 && r.err == nil; n-- {
		r.str()
		r.str()
		r.u32()
		if version >= 24 {
			r.u32() // available
		}
	}
	r.str() // active port
	// From 21: formats.
	for n := r.u8(); n > 0 && r.err == nil; n-- {
		r.formatInfo()
	}
	return s
}
