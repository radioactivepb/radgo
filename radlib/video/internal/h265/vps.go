package h265

import "fmt"

// VPS is a video parameter set (7.3.2.1).
type VPS struct {
	VPSVideoParameterSetID             uint8
	VPSBaseLayerInternalFlag           bool
	VPSBaseLayerAvailableFlag          bool
	VPSMaxLayersMinus1                 uint8
	VPSMaxSubLayersMinus1              uint8
	VPSTemporalIDNestingFlag           bool
	ProfileTierLevel                   ProfileTierLevel
	VPSSubLayerOrderingInfoPresentFlag bool
	DecPicBufMgr                       DecPicBufMgr
	VPSMaxLayerID                      uint8
	VPSNumLayerSetsMinus1              uint32
	VPSTimingInfoPresentFlag           bool
	VPSNumUnitsInTick                  uint32
	VPSTimeScale                       uint32
	VPSPocProportionalToTimingFlag     bool
	VPSNumTicksPocDiffOneMinus1        uint32
	VPSNumHRDParameters                uint32
	// HRD is the first of the HRD parameters, nil when there are none.
	HRD              *HRDParameters
	VPSExtensionFlag bool
}

// ParseVPS reads a video parameter set from its NAL unit, header included.
func ParseVPS(nal []byte) (*VPS, error) {
	r, err := newReader(nal, VPSNUT)
	if err != nil {
		return nil, err
	}
	v := &VPS{}
	v.VPSVideoParameterSetID = uint8(r.u(4))
	v.VPSBaseLayerInternalFlag = r.flag()
	v.VPSBaseLayerAvailableFlag = r.flag()
	v.VPSMaxLayersMinus1 = uint8(r.u(6))
	v.VPSMaxSubLayersMinus1 = uint8(r.u(3))
	v.VPSTemporalIDNestingFlag = r.flag()
	r.u(16) // vps_reserved_0xffff_16bits
	maxSub := int(v.VPSMaxSubLayersMinus1)
	if maxSub >= SubLayers {
		r.fail("vps_max_sub_layers_minus1 is %d", maxSub)
		return nil, r.err
	}
	r.profileTierLevel(&v.ProfileTierLevel, true, maxSub)
	v.VPSSubLayerOrderingInfoPresentFlag = r.flag()
	r.decPicBufMgr(&v.DecPicBufMgr, v.VPSSubLayerOrderingInfoPresentFlag, maxSub)
	v.VPSMaxLayerID = uint8(r.u(6))
	v.VPSNumLayerSetsMinus1 = r.uev("vps_num_layer_sets_minus1", 1023)
	r.skip(int(v.VPSNumLayerSetsMinus1) * (int(v.VPSMaxLayerID) + 1)) // layer_id_included_flag
	if v.VPSTimingInfoPresentFlag = r.flag(); v.VPSTimingInfoPresentFlag {
		v.VPSNumUnitsInTick = uint32(r.u(32))
		v.VPSTimeScale = uint32(r.u(32))
		if v.VPSPocProportionalToTimingFlag = r.flag(); v.VPSPocProportionalToTimingFlag {
			v.VPSNumTicksPocDiffOneMinus1 = r.ue()
		}
		v.VPSNumHRDParameters = r.uev("vps_num_hrd_parameters", 1024)
		var h HRDParameters
		for i := range int(v.VPSNumHRDParameters) {
			r.uev("hrd_layer_set_idx", 1023)
			common := true
			if i > 0 {
				common = r.flag() // cprms_present_flag
			}
			h.FixedPicRateGeneralFlag, h.FixedPicRateWithinCvsFlag, h.LowDelayHRDFlag = 0, 0, 0
			r.hrdParameters(&h, common, maxSub)
			if r.err != nil {
				break
			}
			if i == 0 {
				first := h
				v.HRD = &first
				// The others are read into one place of their own: a few
				// bytes can list a thousand.
				h.NAL, h.VCL = nil, nil
			}
		}
	}
	v.VPSExtensionFlag = r.flag()
	if r.err != nil {
		return nil, fmt.Errorf("VPS: %w", r.err)
	}
	return v, nil
}

// newReader returns a reader of the payload of a NAL unit of type t.
func newReader(nal []byte, t NALType) (*reader, error) {
	got, _, _, ok := nalHeader(nal)
	if !ok || got != t {
		return nil, fmt.Errorf("%w: not a NAL unit of type %d", ErrData, t)
	}
	if len(nal) > maxSetSize {
		return nil, fmt.Errorf("%w: a parameter set of %d bytes", ErrData, len(nal))
	}
	return &reader{data: rbsp(nal)}, nil
}

// maxSetSize bounds a parameter set's NAL unit. Real ones have some hundred
// bytes.
const maxSetSize = 1 << 16
