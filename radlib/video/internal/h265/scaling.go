package h265

// ScalingLists are the lists of scaling_list_data() (7.3.4) after prediction,
// each in the order of the up-right diagonal scan in which they are coded, as
// ScalingList[sizeId][matrixId][i] of 7.4.5 and as Vulkan wants them. The two
// 32x32 lists are those of matrixId 0 and 3.
type ScalingLists struct {
	ScalingList4x4         [6][16]uint8
	ScalingList8x8         [6][64]uint8
	ScalingList16x16       [6][64]uint8
	ScalingList32x32       [2][64]uint8
	ScalingListDCCoef16x16 [6]uint8
	ScalingListDCCoef32x32 [2]uint8
}

// The default lists for 8x8 and larger (tables 7-5 and 7-6), row by row. They
// are symmetric.
var (
	defaultIntra = [64]uint8{
		16, 16, 16, 16, 17, 18, 21, 24,
		16, 16, 16, 16, 17, 19, 22, 25,
		16, 16, 17, 18, 20, 22, 25, 29,
		16, 16, 18, 21, 24, 27, 31, 36,
		17, 17, 20, 24, 30, 35, 41, 47,
		18, 19, 22, 27, 35, 44, 54, 65,
		21, 22, 25, 31, 41, 54, 70, 88,
		24, 25, 29, 36, 47, 65, 88, 115,
	}
	defaultInter = [64]uint8{
		16, 16, 16, 16, 17, 18, 20, 24,
		16, 16, 16, 17, 18, 20, 24, 25,
		16, 16, 17, 18, 20, 24, 25, 28,
		16, 17, 18, 20, 24, 25, 28, 33,
		17, 18, 20, 24, 25, 28, 33, 41,
		18, 20, 24, 25, 28, 33, 41, 54,
		20, 24, 25, 28, 33, 41, 54, 71,
		24, 25, 28, 33, 41, 54, 71, 91,
	}
)

// defaultLists are the lists when a stream turns scaling on and gives none.
var defaultLists = func() (s ScalingLists) {
	// The up-right diagonal scan of an 8x8 block (6.5.3).
	var intra, inter [64]uint8
	i := 0
	for d := 0; d < 15; d++ {
		for x := 0; x <= d; x++ {
			if y := d - x; x < 8 && y < 8 {
				intra[i], inter[i] = defaultIntra[8*y+x], defaultInter[8*y+x]
				i++
			}
		}
	}
	for m := range 6 {
		l := &intra
		if m >= 3 {
			l = &inter
		}
		for j := range s.ScalingList4x4[m] {
			s.ScalingList4x4[m][j] = 16
		}
		s.ScalingList8x8[m], s.ScalingList16x16[m], s.ScalingListDCCoef16x16[m] = *l, *l, 16
	}
	s.ScalingList32x32 = [2][64]uint8{intra, inter}
	s.ScalingListDCCoef32x32 = [2]uint8{16, 16}
	return s
}()

// list returns list matrixID of size sizeID and its DC coefficient, nil for
// sizes that have none.
func (s *ScalingLists) list(sizeID, matrixID int) ([]uint8, *uint8) {
	switch sizeID {
	case 0:
		return s.ScalingList4x4[matrixID][:], nil
	case 1:
		return s.ScalingList8x8[matrixID][:], nil
	case 2:
		return s.ScalingList16x16[matrixID][:], &s.ScalingListDCCoef16x16[matrixID]
	}
	return s.ScalingList32x32[matrixID/3][:], &s.ScalingListDCCoef32x32[matrixID/3]
}

func (r *reader) scalingListData() *ScalingLists {
	s := defaultLists
	for sizeID := range 4 {
		step := 1
		if sizeID == 3 {
			step = 3
		}
		for matrixID := 0; matrixID < 6 && r.err == nil; matrixID += step {
			l, dc := s.list(sizeID, matrixID)
			if !r.flag() { // scaling_list_pred_mode_flag
				// A copy of an earlier list, or of the default one when
				// scaling_list_pred_matrix_id_delta is 0.
				d := int(r.uev("scaling_list_pred_matrix_id_delta", uint32(matrixID/step))) * step
				if d != 0 {
					from, fromDC := s.list(sizeID, matrixID-d)
					copy(l, from)
					if dc != nil {
						*dc = *fromDC
					}
				}
				continue
			}
			next := int32(8)
			if dc != nil {
				next = r.sev("scaling_list_dc_coef_minus8", -7, 247) + 8
				*dc = uint8(next)
			}
			for i := range l {
				next = (next + r.sev("scaling_list_delta_coef", -128, 127) + 256) % 256
				l[i] = uint8(next)
			}
		}
	}
	return &s
}
