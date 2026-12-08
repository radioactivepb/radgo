//go:build av1wip

package av1

// Temporary stubs for the parts not yet ported.

type interBlockState struct{}
type motionFieldState struct{}

func (t *frameState) interFrameModeInfo() {
	t.d.fail(errUnsupported)
}

func (t *frameState) findMvStack(isCompound bool) { t.d.fail(errUnsupported) }
func (t *frameState) assignMv(isCompound bool)    { t.d.fail(errUnsupported) }

func (t *frameState) computePrediction() {
	if t.isInter {
		t.d.fail(errUnsupported)
	}
}

func (d *Decoder) loopFilterFrame() {}

func (d *Decoder) postFilter() *picture { return d.cur.frame }

func (d *Decoder) motionFieldStorage()    {}
func (d *Decoder) motionFieldEstimation() {}

func filmGrain(f *Frame, g *filmGrainParams, s *SequenceHeader) {}
