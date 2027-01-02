package wavpack

import (
	"encoding/binary"
	"errors"
	"fmt"
	"math"
)

// The header of a block is 32 bytes: "wvpk", the size of what follows the
// first 8, the version, the high bytes of the 40-bit index and total, then
// total samples, index, samples, flags and CRC.
const headerSize = 32

// Flags of a block.
const (
	bytesStored   = 3 // bytes of a sample, less 1
	monoFlag      = 4
	hybrid        = 8
	jointStereo   = 0x10
	crossDecorr   = 0x20
	hybridShape   = 0x40
	floatData     = 0x80
	int32Data     = 0x100
	hybridBitrate = 0x200
	hybridBalance = 0x400
	initialBlock  = 0x800
	finalBlock    = 0x1000
	shiftShift    = 13 // 5 bits: zeros below every sample
	magShift      = 18 // 5 bits: the size of the largest value
	rateShift     = 23 // 4 bits
	hasChecksum   = 0x10000000
	newShaping    = 0x20000000
	falseStereo   = 0x40000000 // two channels that are the same
	dsdData       = 0x80000000
	monoData      = monoFlag | falseStereo
)

// Identifiers of the parts of a block.
const (
	idUnique   = 0x3f
	idOptional = 0x20
	idOddSize  = 0x40
	idLarge    = 0x80

	idDummy      = 0
	idTerms      = 2
	idWeights    = 3
	idSamples    = 4
	idEntropy    = 5
	idHybrid     = 6
	idShaping    = 7
	idFloat      = 8
	idInt32      = 9
	idWV         = 10
	idWVC        = 11
	idWVX        = 12
	idChannels   = 13
	idDSD        = 14
	idConfig     = idOptional | 5
	idMD5        = idOptional | 6
	idSampleRate = idOptional | 7
	idNewConfig  = idOptional | 10
	idChecksum   = idOptional | 15
)

// Bits of the "qualify mode" of the configuration, which says how the source
// stored its samples; the MD5 sum is over those bytes.
const (
	qBigEndian     = 1
	qSignedBytes   = 2
	qUnsignedWords = 4
	qReordered     = 8
)

const (
	minVersion = 0x402
	maxVersion = 0x410
	// maxBlockBytes bounds one block. The reference encoder's blocks hold
	// at most 131072 samples; the first may also carry the header of the
	// file it was made from.
	maxBlockBytes = 1 << 24
	maxFrames     = 1 << 18 // of one block
	maxTerms      = 16
)

var sampleRates = [15]int{6000, 8000, 9600, 11025, 12000, 16000, 22050, 24000, 32000, 44100, 48000, 64000, 88200, 96000, 192000}

// header is the header of a block.
type header struct {
	size    int // of the whole block
	version int
	index   int64 // of the first frame
	total   int64 // frames of the stream, or -1
	frames  int
	flags   uint32
	crc     uint32
}

// parseHeader reads the 32 bytes at the start of a block. ok is false when
// they are no header.
func parseHeader(b []byte) (h header, ok bool) {
	le := binary.LittleEndian
	if string(b[:4]) != "wvpk" {
		return h, false
	}
	size := le.Uint32(b[4:])
	h.version = int(le.Uint16(b[8:]))
	frames := le.Uint32(b[20:])
	if size&1 != 0 || size < headerSize-8 || size > maxBlockBytes || h.version < minVersion || h.version > maxVersion || frames > maxFrames {
		return h, false
	}
	h.size, h.frames = int(size)+8, int(frames)
	h.index = int64(le.Uint32(b[16:])) | int64(b[10])<<32
	h.total = -1
	if t := le.Uint32(b[12:]); t != math.MaxUint32 {
		h.total = int64(t) + int64(b[11])<<32 - int64(b[11])
	}
	h.flags, h.crc = le.Uint32(b[24:]), le.Uint32(b[28:])
	return h, true
}

var errBlock = errors.New("broken block")

// parts calls f for every part of a block, and checks the block's checksum
// when check is set.
func parts(block []byte, check bool, f func(id byte, data []byte) error) error {
	checked := false
	// A block may hold any number of checksums, each over all that is in
	// front of it, so the sum is kept from one to the next.
	sum, summed := uint32(math.MaxUint32), 0
	for at := headerSize; at < len(block); {
		if len(block)-at < 2 {
			return errBlock
		}
		id, size, start := block[at], int(block[at+1])<<1, at
		at += 2
		if id&idLarge != 0 {
			if len(block)-at < 2 {
				return errBlock
			}
			size += int(block[at])<<9 | int(block[at+1])<<17
			at += 2
		}
		if size > len(block)-at {
			return errBlock
		}
		data := block[at : at+size]
		at += size
		if id&idOddSize != 0 {
			if size == 0 {
				return errBlock
			}
			data = data[:size-1]
		}
		if check && id&idUnique == idChecksum {
			if id&idOddSize != 0 || size != 2 && size != 4 {
				return errBlock
			}
			for ; summed < start&^1; summed += 2 {
				sum = sum*3 + uint32(block[summed]) + uint32(block[summed+1])<<8
			}
			if size == 2 {
				if (sum^sum>>16)&0xffff != uint32(binary.LittleEndian.Uint16(data)) {
					return errBlock
				}
			} else if sum != binary.LittleEndian.Uint32(data) {
				return errBlock
			}
			checked = true
		}
		if err := f(id&^(idOddSize|idLarge), data); err != nil {
			return err
		}
	}
	if check && !checked && binary.LittleEndian.Uint32(block[24:])&hasChecksum != 0 {
		return errBlock
	}
	return nil
}

// info is what the parts of a block say about the stream.
type info struct {
	channels   int    // 0 when the block does not say
	mask       uint32 // of the speakers
	streams    int    // blocks of one set, 0 when not said
	rate       int    // 0 when the block does not say
	md5        [16]byte
	hasMD5     bool
	qmode      uint8
	hasQMode   bool
	unsupportd bool // DSD
}

// read takes what a part says about the stream; it ignores the others.
func (in *info) read(id byte, data []byte) error {
	switch id {
	case idChannels:
		n := len(data)
		switch {
		case n == 0 || n > 7:
			return errBlock
		case n >= 6:
			in.channels = int(data[0]) | int(data[2]&0xf)<<8
			in.channels++
			in.streams = (int(data[1]) | int(data[2]&0xf0)<<4) + 1
			in.mask = uint32(data[3]) | uint32(data[4])<<8 | uint32(data[5])<<16
			if n == 7 {
				in.mask |= uint32(data[6]) << 24
			}
		default:
			in.channels = int(data[0])
			in.mask = 0
			for i, b := range data[1:] {
				in.mask |= uint32(b) << (8 * i)
			}
		}
		if in.channels == 0 {
			return errBlock
		}
	case idSampleRate:
		if len(data) == 3 || len(data) == 4 {
			in.rate = int(data[0]) | int(data[1])<<8 | int(data[2])<<16
			if len(data) == 4 {
				in.rate |= int(data[3]&0x7f) << 24
			}
		}
	case idMD5:
		if len(data) == 16 {
			copy(in.md5[:], data)
			in.hasMD5 = true
		}
	case idConfig:
		// Three bytes of the configuration's flags, then more of it; the
		// qualify mode was the last byte before version 5.
		if len(data) >= 4 {
			at := 3
			if data[2]&0x02 != 0 { // extra mode
				at++
			}
			if len(data) > at {
				in.qmode, in.hasQMode = data[at], true
			}
		}
	case idNewConfig:
		if len(data) >= 2 {
			in.qmode, in.hasQMode = data[1], true
		}
	case idDSD:
		in.unsupportd = true
	}
	return nil
}

// decorr is one pass of the predictor.
type decorr struct {
	term, delta      int
	weightA, weightB int32
	samplesA         [8]int32
	samplesB         [8]int32
}

// decoder holds the state of one block while it is decoded.
type decoder struct {
	h      header
	passes [maxTerms]decorr
	terms  int
	w      words

	wv, wvc, wvx bitReader
	crcX         uint32 // stored for wvx

	sentBits, zeros, ones, dups uint8 // of int32 data
	int32Seen                   bool

	floatFlags, floatShift, floatExp, floatNorm uint8
	floatSeen                                   bool

	// Of the hybrid code's noise shaping.
	shapingAcc, shapingDelta, shapingError [2]int32
}

func get16(b []byte) int { return int(binary.LittleEndian.Uint16(b)) }

func exp16(b []byte) int32 { return wpExp2(int(int16(binary.LittleEndian.Uint16(b)))) }

// restoreWeight turns the byte that a block stores into a weight.
func restoreWeight(b byte) int32 {
	w := int32(int8(b)) * 8
	if w > 0 {
		w += (w + 64) >> 7
	}
	return w
}

// part takes one part of the block, or of the correction block.
func (d *decoder) part(id byte, data []byte) error {
	flags := d.h.flags
	mono := flags&monoData != 0
	per := 2 // channels of the data
	if mono {
		per = 1
	}
	switch id {
	case idDummy:
	case idTerms:
		if len(data) > maxTerms {
			return errBlock
		}
		d.terms = len(data)
		for i, b := range data {
			p := &d.passes[len(data)-1-i]
			*p = decorr{term: int(b&0x1f) - 5, delta: int(b >> 5)}
			switch t := p.term; {
			case t == 0 || t < -3 || t > 8 && t < 17 || t > 18, mono && t < 0:
				return errBlock
			}
		}
	case idWeights:
		n := len(data) / per
		if n > d.terms {
			return errBlock
		}
		for i := range d.terms {
			d.passes[i].weightA, d.passes[i].weightB = 0, 0
		}
		for i := range n {
			p := &d.passes[d.terms-1-i]
			p.weightA = restoreWeight(data[i*per])
			if !mono {
				p.weightB = restoreWeight(data[i*per+1])
			}
		}
	case idSamples:
		return d.history(data, mono)
	case idEntropy:
		if len(data) != 6*per {
			return errBlock
		}
		for ch := range per {
			for i := range 3 {
				d.w.c[ch].median[i] = uint32(wpExp2(get16(data[6*ch+2*i:])))
			}
		}
	case idHybrid:
		if flags&hybridBitrate != 0 {
			if len(data) < 2*per {
				return errBlock
			}
			for ch := range per {
				d.w.c[ch].slowLevel = uint32(wpExp2(get16(data[2*ch:])))
			}
			data = data[2*per:]
		}
		if len(data) != 2*per && len(data) != 4*per {
			return errBlock
		}
		for ch := range per {
			d.w.bitrate[ch] = uint32(get16(data[2*ch:])) << 16
			if len(data) == 4*per {
				d.w.bitrateDelta[ch] = uint32(exp16(data[2*per+2*ch:]))
			}
		}
	case idShaping:
		if len(data) == 2 {
			d.shapingAcc[0] = restoreWeight(data[0]) << 16
			d.shapingAcc[1] = restoreWeight(data[1]) << 16
			return nil
		}
		if len(data) < 4*per {
			return errBlock
		}
		for ch := range per {
			d.shapingError[ch] = exp16(data[4*ch:])
			d.shapingAcc[ch] = exp16(data[4*ch+2:])
		}
		if len(data) == 6*per {
			for ch := range per {
				d.shapingDelta[ch] = exp16(data[4*per+2*ch:])
			}
		}
	case idFloat:
		if len(data) != 4 {
			return errBlock
		}
		d.floatFlags, d.floatShift, d.floatExp, d.floatNorm, d.floatSeen = data[0], data[1], data[2], data[3], true
	case idInt32:
		if len(data) != 4 {
			return errBlock
		}
		d.sentBits, d.zeros, d.ones, d.dups, d.int32Seen = data[0]&0x1f, data[1]&0x1f, data[2]&0x1f, data[3]&0x1f, true
	case idWV, idWVC:
		if len(data) == 0 || len(data)&1 != 0 {
			return errBlock
		}
		if id == idWV {
			d.wv.reset(data)
		} else {
			d.wvc.reset(data)
		}
	case idWVX:
		if len(data) <= 4 || len(data)&1 != 0 {
			return errBlock
		}
		d.crcX = binary.LittleEndian.Uint32(data)
		d.wvx.reset(data[4:])
	case idChannels, idDSD: // see info
	default:
		if id&idOptional == 0 {
			return errBlock
		}
	}
	return nil
}

// history reads the samples that the passes start with.
func (d *decoder) history(data []byte, mono bool) error {
	per := 2
	if mono {
		per = 1
	}
	if d.h.version == 0x402 && d.h.flags&hybrid != 0 {
		if len(data) < 2*per {
			return errBlock
		}
		for ch := range per {
			d.shapingError[ch] = exp16(data[2*ch:])
		}
		data = data[2*per:]
	}
	for i := d.terms - 1; i >= 0 && len(data) > 0; i-- {
		p := &d.passes[i]
		switch {
		case p.term > 8:
			if len(data) < 4*per {
				return errBlock
			}
			p.samplesA[0], p.samplesA[1] = exp16(data), exp16(data[2:])
			if !mono {
				p.samplesB[0], p.samplesB[1] = exp16(data[4:]), exp16(data[6:])
			}
			data = data[4*per:]
		case p.term < 0:
			if len(data) < 4 {
				return errBlock
			}
			p.samplesA[0], p.samplesB[0] = exp16(data), exp16(data[2:])
			data = data[4:]
		default:
			for m := range p.term {
				if len(data) < 2*per {
					return errBlock
				}
				p.samplesA[m] = exp16(data)
				if !mono {
					p.samplesB[m] = exp16(data[2:])
				}
				data = data[2*per:]
			}
		}
	}
	if len(data) != 0 {
		return errBlock
	}
	return nil
}

// start reads the parts of a block and of its correction, if it has one.
func (d *decoder) start(h header, block, corr []byte, check bool) error {
	*d = decoder{h: h}
	if h.flags&dsdData != 0 || h.flags&monoData == monoData {
		return errBlock
	}
	if err := parts(block, check, d.part); err != nil {
		return err
	}
	if corr != nil {
		if err := parts(corr, check, d.part); err != nil {
			return err
		}
	}
	switch {
	case !d.wv.open:
		return fmt.Errorf("%w: no samples", errBlock)
	case h.flags&floatData != 0 && !d.floatSeen, h.flags&int32Data != 0 && !d.int32Seen:
		return errBlock
	}
	return nil
}
