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
//
// parms also has the Height of an image, put there by plan. Without Rows it
// is the row count: decoding stops there, so bytes after the last row (the
// separator before an inline image's EI, padding) are not read as rows. It
// is too when Rows is less and EndOfBlock is true, since the end-of-block
// code and not Rows then ends the data (table 11).
//
// With stage not nil, rows that are cut or missing, and damaged rows that
// were replaced, are noted there.
func ccittDecode(data []byte, parms Dict, limit int64, stage *FilterStage) ([]byte, error) {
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
	rows := max(p.Rows, 0)
	p.Rows = rows
	if h := intParm(parms, "Height", 0); rows == 0 || p.EndOfBlock && h > rows {
		p.Rows = h
	}
	if p.DamagedRowsBeforeError < 0 {
		p.DamagedRowsBeforeError = 0
	}
	out, cut, replaced, err := ccitt.DecodeDamage(data, p, limit)
	if stage != nil {
		// The rows promised: Rows, or the image's Height where that is
		// less or there is no Rows.
		want := rows
		if h := intParm(parms, "Height", 0); h > 0 && (want == 0 || h < want) {
			want = h
		}
		// Where all those are whole, a cut row after them is none: it is
		// padding, as when the end-of-block code is missing.
		short := false
		if err == nil {
			whole := len(out) / ((p.Columns-1)/8 + 1)
			if cut {
				whole--
			}
			short = whole < want || cut && want == 0
		}
		stage.Cut, stage.Damaged = short, replaced
	}
	switch {
	case err == nil:
		return out, nil
	case errors.Is(err, ccitt.ErrTooLarge):
		return out, ErrTooLarge
	case rows > 0 && p.Columns > 0 && len(out)/((p.Columns-1)/8+1) >= rows:
		// Every row that Rows promises is there; what follows is no row,
		// as when the end-of-block code is missing.
		return out, nil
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
