package jxl

const quantTables = 17

type patch struct{}
type splines struct{}
type noise struct{}
type dctFrame struct{ planes [3]plane }

func (fr *frame) readPatches(r *bitReader)       { refuse("patches") }
func (fr *frame) readSplines(r *bitReader)       { refuse("splines") }
func readNoise(r *bitReader) *noise              { refuse("noise"); return nil }
func (fr *frame) newDCT(r *bitReader) *dctFrame  { refuse("dct"); return nil }
func (d *dctFrame) finishDC()                    {}
func (d *dctFrame) global(r *bitReader)          {}
func (d *dctFrame) group(g int, r []*bitReader)  {}
func (d *dctFrame) dcGroup(g int, r *bitReader)  {}
func (d *dctFrame) metadata(g int, r *bitReader) {}
func (fr *frame) sharpen()                       { refuse("gab") }
func (fr *frame) smooth()                        { refuse("epf") }
func (fr *frame) drawPatches()                   {}
func (s *splines) draw(p *picture)               {}
func (fr *frame) addNoise()                      {}
