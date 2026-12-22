package pdf

import (
	"errors"
	"fmt"

	"git.radon.win/radon/radgo/radlib/internal/ccitt"
)

// ccittDecode decodes a CCITTFaxDecode stream (PDF 32000-1 7.4.6) into
// packed 1-bit rows, (Columns+7)/8 bytes each, as the filter defines its
// output. Missing parameters take the table 11 defaults. Data that uses
// uncompressed mode is reported as an *UnsupportedFilterError.
func ccittDecode(data []byte, parms Dict, max int64) ([]byte, error) {
	p := ccitt.Params{
		K:                      intParm(parms, "K", 0),
		Columns:                intParm(parms, "Columns", 1728),
		Rows:                   intParm(parms, "Rows", 0),
		EndOfLine:              boolParm(parms, "EndOfLine", false),
		ByteAlign:              boolParm(parms, "EncodedByteAlign", false),
		EndOfBlock:             boolParm(parms, "EndOfBlock", true),
		BlackIs1:               boolParm(parms, "BlackIs1", false),
		DamagedRowsBeforeError: intParm(parms, "DamagedRowsBeforeError", 0),
	}
	if p.Rows < 0 {
		p.Rows = 0
	}
	if p.DamagedRowsBeforeError < 0 {
		p.DamagedRowsBeforeError = 0
	}
	out, err := ccitt.Decode(data, p, max)
	switch {
	case err == nil:
		return out, nil
	case errors.Is(err, ccitt.ErrTooLarge):
		return out, ErrTooLarge
	case errors.Is(err, ccitt.ErrUncompressed):
		return out, &UnsupportedFilterError{"CCITTFaxDecode"}
	default:
		// Return what was decoded with the error, so runPlan charges it
		// to MaxDecodeTotal; the data is not used.
		return out, fmt.Errorf("%w: CCITTFaxDecode: %v", ErrMalformed, err)
	}
}

func boolParm(d Dict, k Name, def bool) bool {
	if v, ok := d[k].(bool); ok {
		return v
	}
	return def
}
