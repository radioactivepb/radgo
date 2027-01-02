package vp9

import "git.radon.win/radon/radgo/radlib/video/internal/codec"

// builder is the second step of decoding: it predicts and reconstructs the
// samples of the blocks that a tileReader read.
type builder struct {
	*frame
	itx         itxState
	above, left edge
	second      [64 * 64]uint16                                // the second prediction
	rows        [64*(64+7) + codec.ReadMargin]uint16           // between two filters
	around      [aroundStride*(64+7) + codec.ReadMargin]uint16 // of a reference frame's edge
	tall        []uint16
	edges       superblockEdges
}

func (f *frame) getBuilder() *builder {
	b := take(&f.d.pools, &f.d.pools.builders)
	b.frame = f
	return b
}

func (f *frame) putBuilder(b *builder) {
	b.frame = nil
	give(&f.d.pools, &f.d.pools.builders, b)
}

// rebuildRow predicts and reconstructs a row of superblocks, and filters those
// that this makes ready for it.
func (b *builder) rebuildRow(r *sbRow) {
	block, mvs, txs, coefs := 0, r.mvs, r.txs, r.coefs
	for i, end := range r.sbEnd {
		if r.above != nil {
			b.job.Wait(r.above, i+1)
		}
		for ; block < int(end); block++ {
			rec := &r.blocks[block]
			inter := rec.ref[0] > intraFrame
			if inter {
				var m *[2][4]mv
				if rec.size < block8x8 {
					m, mvs = &mvs[0], mvs[1:]
				}
				b.predictInter(rec, m)
				if rec.skip {
					continue
				}
			}
			txs, coefs = b.residual(rec, r.miCol, inter, txs, coefs)
		}
		b.job.Done(r.progress, i+1)
	}
	b.rebuilt(int(r.miRow)>>3, &b.edges)
}

// residual predicts an intra block and adds the transform blocks of either
// kind. It returns the ones that are left.
func (b *builder) residual(r *blockRec, tileCol int, inter bool, txs []txRec, coefs []uint32) ([]txRec, []uint32) {
	size := int(r.size)
	w8, h8 := int(num8x8BlocksWide[size]), int(num8x8BlocksHigh[size])
	miRow, miCol := int(r.miRow), int(r.miCol)
	for plane := range 3 {
		sx, sy := b.planeSub(plane)
		tx, mode := int(r.tx), r.mode
		if plane > 0 {
			tx, mode = int(b.uvTxSize(r.size, r.tx)), r.uvMode
		}
		p := &b.pic.planes[plane]
		n := 4 << tx
		x0, y0 := miCol*8>>sx, miRow*8>>sy
		w, h := w8*8>>sx, h8*8>>sy
		visW, visH := min(w, b.miCols*8>>sx-x0), min(h, b.miRows*8>>sy-y0)
		for y := 0; y < visH; y += n {
			for x := 0; x < visW; x += n {
				if !inter {
					if plane == 0 && size < block8x8 {
						mode = r.subModes[y>>2*2+x>>2]
					}
					b.predictIntra(plane, x0+x, y0+y, tx, x > 0 || miCol > tileCol, y > 0 || miRow > 0, x+n < w, mode)
				}
				if r.skip {
					continue
				}
				t := txs[0]
				txs = txs[1:]
				if t.n != 0 {
					b.reconstruct(p.pix[(y0+y)*p.stride+x0+x:], p.stride, tx, int(t.typ), coefs[:t.n])
					coefs = coefs[t.n:]
				}
			}
		}
	}
	return txs, coefs
}
