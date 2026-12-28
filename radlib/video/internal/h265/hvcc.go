package h265

import (
	"encoding/binary"
	"fmt"
)

// Config is an HEVCDecoderConfigurationRecord, the content of an hvcC box
// (ISO 14496-15 8.3.3).
type Config struct {
	GeneralProfileSpace              uint8
	GeneralTierFlag                  bool
	GeneralProfileIDC                uint8
	GeneralProfileCompatibilityFlags uint32 // as stored: flag 0 is the top bit
	GeneralConstraintIndicatorFlags  uint64 // 48 bits
	GeneralLevelIDC                  uint8
	MinSpatialSegmentationIDC        uint16
	ParallelismType                  uint8
	ChromaFormatIDC                  uint8
	BitDepthLumaMinus8               uint8
	BitDepthChromaMinus8             uint8
	AvgFrameRate                     uint16
	ConstantFrameRate                uint8
	NumTemporalLayers                uint8
	TemporalIDNested                 bool
	LengthSize                       int      // bytes of the length before each NAL unit of a sample
	NALUnits                         [][]byte // the parameter sets and SEI, headers included
}

// ParseConfig reads an hvcC box's content. The NAL units are slices of b.
func ParseConfig(b []byte) (*Config, error) {
	bad := func() (*Config, error) { return nil, fmt.Errorf("%w: hvcC cut short or not one", ErrData) }
	// configurationVersion is 1; some early files have 0.
	if len(b) < 23 || b[0] > 1 {
		return bad()
	}
	c := &Config{
		GeneralProfileSpace:              b[1] >> 6,
		GeneralTierFlag:                  b[1]&0x20 != 0,
		GeneralProfileIDC:                b[1] & 31,
		GeneralProfileCompatibilityFlags: binary.BigEndian.Uint32(b[2:]),
		GeneralConstraintIndicatorFlags:  binary.BigEndian.Uint64(b[4:]) & (1<<48 - 1),
		GeneralLevelIDC:                  b[12],
		MinSpatialSegmentationIDC:        binary.BigEndian.Uint16(b[13:]) & 0xfff,
		ParallelismType:                  b[15] & 3,
		ChromaFormatIDC:                  b[16] & 3,
		BitDepthLumaMinus8:               b[17] & 7,
		BitDepthChromaMinus8:             b[18] & 7,
		AvgFrameRate:                     binary.BigEndian.Uint16(b[19:]),
		ConstantFrameRate:                b[21] >> 6,
		NumTemporalLayers:                b[21] >> 3 & 7,
		TemporalIDNested:                 b[21]&4 != 0,
		LengthSize:                       int(b[21]&3) + 1,
	}
	arrays := int(b[22])
	p := b[23:]
	for range arrays {
		if len(p) < 3 {
			return bad()
		}
		n := int(binary.BigEndian.Uint16(p[1:]))
		p = p[3:]
		for range n {
			if len(p) < 2 {
				return bad()
			}
			size := int(binary.BigEndian.Uint16(p))
			if size > len(p)-2 {
				return bad()
			}
			c.NALUnits = append(c.NALUnits, p[2:2+size:2+size])
			p = p[2+size:]
		}
	}
	return c, nil
}
