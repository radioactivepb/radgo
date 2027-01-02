// Package vfw knows the names that Video for Windows has for codecs, which are
// in AVI files and in some Matroska files.
package vfw

import (
	"bytes"
	"strings"

	"git.radon.win/radon/radgo/radlib/media"
)

// codecs are the names that are known, in capitals.
var codecs = map[string]string{
	"H264": media.CodecH264, "X264": media.CodecH264, "AVC1": media.CodecH264,
	"H265": media.CodecH265, "HEVC": media.CodecH265, "HEV1": media.CodecH265, "HVC1": media.CodecH265,
	"VP80": media.CodecVP8, "VP90": media.CodecVP9, "AV01": media.CodecAV1,
	// Those of Motion JPEG are Microsoft's, Apple's, Matrox's, Avid's and
	// Intergraph's.
	"MJPG": media.CodecMJPEG, "JPEG": media.CodecMJPEG, "MJPA": media.CodecMJPEG, "MJPB": media.CodecMJPEG,
	"DMB1": media.CodecMJPEG, "AVRN": media.CodecMJPEG, "AVDJ": media.CodecMJPEG, "IJPG": media.CodecMJPEG,
	"DIV3": "msmpeg4v3", "MP43": "msmpeg4v3", "MPG2": media.CodecMPEG2, "MPEG": media.CodecMPEG1,
}

func init() {
	// Every seller of an encoder for MPEG-4 Part 2 had a name of its own.
	for _, name := range strings.Fields(`XVID DIVX DX50 FMP4 MP4V MP4S M4S2 XVIX UMP4 3IV2 BLZ0
		DXGM FFDS FVFW HDX4 LMP4 NDIG QMP4 RMP4 SEDG SMP4 WV1F`) {
		codecs[name] = media.CodecMPEG4
	}
}

// Codec returns media's name of a codec, or "" if it isn't known.
func Codec(fourcc string) string { return codecs[strings.ToUpper(fourcc)] }

// KeyMPEG4 reports whether a packet of MPEG-4 Part 2 begins with a picture that
// needs no other. Others may follow it: DivX puts two into one.
func KeyMPEG4(data []byte) bool {
	at := bytes.Index(data, []byte{0, 0, 1, 0xb6})
	return at >= 0 && at+4 < len(data) && data[at+4]>>6 == 0
}
