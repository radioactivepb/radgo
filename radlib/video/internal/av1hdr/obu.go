package av1hdr

// OBU types (obu_type).
const (
	obuSequenceHeader       = 1
	obuTemporalDelimiter    = 2
	obuFrameHeader          = 3
	obuTileGroup            = 4
	obuMetadata             = 5
	obuFrame                = 6
	obuRedundantFrameHeader = 7
	obuTileList             = 8
)

type obu struct {
	typ                   int
	extension             bool
	temporalID, spatialID uint8
	start                 int // of the OBU header in the data
	payload, end          int
}

// readOBU reads the header of the OBU at data[pos:].
func readOBU(data []byte, pos int) (obu, error) {
	o := obu{start: pos}
	b := data[pos]
	if b&0x80 != 0 {
		return o, invalid("obu_forbidden_bit set")
	}
	o.typ = int(b >> 3 & 15)
	o.extension = b&4 != 0
	hasSize := b&2 != 0
	pos++
	if o.extension {
		if pos >= len(data) {
			return o, errTruncated
		}
		o.temporalID, o.spatialID = data[pos]>>5, data[pos]>>3&3
		pos++
	}
	o.end = len(data)
	if hasSize {
		v, n, err := leb128(data[pos:])
		if err != nil {
			return o, err
		}
		pos += n
		if v > uint64(len(data)-pos) {
			return o, invalid("obu_size %d exceeds the data", v)
		}
		o.end = pos + int(v)
	}
	o.payload = pos
	return o, nil
}
