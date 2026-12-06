package ssh

import (
	"encoding/binary"
	"errors"
	"math/big"
	"strings"
)

var errShort = errors.New("ssh: truncated message")

// buf builds SSH wire-format messages.
type buf []byte

func (b buf) byte(v byte) buf { return append(b, v) }
func (b buf) bool(v bool) buf {
	if v {
		return append(b, 1)
	}
	return append(b, 0)
}
func (b buf) u32(v uint32) buf     { return binary.BigEndian.AppendUint32(b, v) }
func (b buf) u64(v uint64) buf     { return binary.BigEndian.AppendUint64(b, v) }
func (b buf) bytes(v []byte) buf   { return append(b.u32(uint32(len(v))), v...) }
func (b buf) str(v string) buf     { return append(b.u32(uint32(len(v))), v...) }
func (b buf) names(v []string) buf { return b.str(strings.Join(v, ",")) }
func (b buf) mpint(v *big.Int) buf { return b.bytes(mpintBytes(v)) }

// mpintBytes encodes a non-negative integer as an SSH mpint body.
func mpintBytes(v *big.Int) []byte {
	if v.Sign() == 0 {
		return nil
	}
	b := v.Bytes()
	if b[0]&0x80 != 0 {
		b = append([]byte{0}, b...)
	}
	return b
}

// mpintFromBytes encodes unsigned big-endian bytes as an mpint body.
func mpintFromBytes(b []byte) []byte {
	for len(b) > 0 && b[0] == 0 {
		b = b[1:]
	}
	if len(b) > 0 && b[0]&0x80 != 0 {
		return append([]byte{0}, b...)
	}
	return b
}

// rd parses SSH wire-format messages.
type rd struct {
	b   []byte
	err error
}

func (r *rd) fail() {
	if r.err == nil {
		r.err = errShort
	}
}

func (r *rd) byte() byte {
	if len(r.b) < 1 {
		r.fail()
		return 0
	}
	v := r.b[0]
	r.b = r.b[1:]
	return v
}

func (r *rd) bool() bool { return r.byte() != 0 }

func (r *rd) u32() uint32 {
	if len(r.b) < 4 {
		r.fail()
		return 0
	}
	v := binary.BigEndian.Uint32(r.b)
	r.b = r.b[4:]
	return v
}

func (r *rd) u64() uint64 {
	if len(r.b) < 8 {
		r.fail()
		return 0
	}
	v := binary.BigEndian.Uint64(r.b)
	r.b = r.b[8:]
	return v
}

func (r *rd) bytes() []byte {
	n := r.u32()
	if r.err != nil || uint64(n) > uint64(len(r.b)) {
		r.fail()
		return nil
	}
	v := r.b[:n:n]
	r.b = r.b[n:]
	return v
}

func (r *rd) str() string { return string(r.bytes()) }

func (r *rd) names() []string {
	s := r.str()
	if s == "" {
		return nil
	}
	return strings.Split(s, ",")
}

func (r *rd) mpint() *big.Int {
	b := r.bytes()
	if len(b) > 0 && b[0]&0x80 != 0 {
		r.err = errors.New("ssh: negative mpint")
		return new(big.Int)
	}
	return new(big.Int).SetBytes(b)
}

// Message numbers (RFC 4250 4.1).
const (
	msgDisconnect          = 1
	msgIgnore              = 2
	msgUnimplemented       = 3
	msgDebug               = 4
	msgServiceRequest      = 5
	msgServiceAccept       = 6
	msgExtInfo             = 7
	msgKexInit             = 20
	msgNewKeys             = 21
	msgKexDHInit           = 30
	msgKexDHReply          = 31
	msgUserauthRequest     = 50
	msgUserauthFailure     = 51
	msgUserauthSuccess     = 52
	msgUserauthBanner      = 53
	msgUserauthPKOK        = 60 // also INFO_REQUEST for keyboard-interactive
	msgUserauthInfoResp    = 61
	msgGlobalRequest       = 80
	msgRequestSuccess      = 81
	msgRequestFailure      = 82
	msgChannelOpen         = 90
	msgChannelOpenConfirm  = 91
	msgChannelOpenFailure  = 92
	msgChannelWindowAdjust = 93
	msgChannelData         = 94
	msgChannelExtendedData = 95
	msgChannelEOF          = 96
	msgChannelClose        = 97
	msgChannelRequest      = 98
	msgChannelSuccess      = 99
	msgChannelFailure      = 100
)
