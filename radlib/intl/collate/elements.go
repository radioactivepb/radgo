package collate

// rootElements answers the builder's questions about root weights. It is
// a port of ICU's CollationRootElements; see buildElements for the layout.
type rootElements struct {
	e []uint32
	r *rootData
}

func isEndOfPrimaryRange(q uint32) bool { return q&secTerDeltaFlag == 0 && q&primaryStepMask != 0 }

func (re rootElements) tertiaryBoundary() uint32 { return (re.e[ixSecTerBoundaries] << 8) & 0xff00 }
func (re rootElements) firstTertiaryCE() uint32 {
	return re.e[re.e[ixFirstTertiary]] &^ secTerDeltaFlag
}
func (re rootElements) lastTertiaryCE() uint32 {
	return re.e[re.e[ixFirstSecondary]-1] &^ secTerDeltaFlag
}
func (re rootElements) lastCommonSecondary() uint32 { return (re.e[ixSecTerBoundaries] >> 16) & 0xff00 }
func (re rootElements) secondaryBoundary() uint32   { return (re.e[ixSecTerBoundaries] >> 8) & 0xff00 }
func (re rootElements) firstSecondaryCE() uint32 {
	return re.e[re.e[ixFirstSecondary]] &^ secTerDeltaFlag
}
func (re rootElements) lastSecondaryCE() uint32 {
	return re.e[re.e[ixFirstPrimary]-1] &^ secTerDeltaFlag
}
func (re rootElements) firstPrimary() uint32   { return re.e[re.e[ixFirstPrimary]] }
func (re rootElements) firstPrimaryCE() uint64 { return makeCE(re.firstPrimary()) }

func (re rootElements) lastCEWithPrimaryBefore(p uint32) uint64 {
	if p == 0 {
		return 0
	}
	index := re.findP(p)
	q := re.e[index]
	var secTer uint32
	if p == q&0xffffff00 {
		secTer = re.e[index-1]
		if secTer&secTerDeltaFlag == 0 {
			p = secTer & 0xffffff00
			secTer = commonSecTerCE
		} else {
			index -= 2
			for {
				p = re.e[index]
				if p&secTerDeltaFlag == 0 {
					p &= 0xffffff00
					break
				}
				index--
			}
		}
	} else {
		p = q & 0xffffff00
		secTer = commonSecTerCE
		for {
			index++
			q = re.e[index]
			if q&secTerDeltaFlag == 0 {
				break
			}
			secTer = q
		}
	}
	return uint64(p)<<32 | uint64(secTer&^secTerDeltaFlag)
}

func (re rootElements) firstCEWithPrimaryAtLeast(p uint32) uint64 {
	if p == 0 {
		return 0
	}
	index := re.findP(p)
	if p != re.e[index]&0xffffff00 {
		for {
			index++
			p = re.e[index]
			if p&secTerDeltaFlag == 0 {
				break
			}
		}
	}
	return uint64(p)<<32 | commonSecTerCE
}

func (re rootElements) primaryBefore(p uint32, compressible bool) uint32 {
	index := re.findPrimary(p)
	var step int
	q := re.e[index]
	if p == q&0xffffff00 {
		step = int(q & primaryStepMask)
		if step == 0 {
			for {
				index--
				p = re.e[index]
				if p&secTerDeltaFlag == 0 {
					return p & 0xffffff00
				}
			}
		}
	} else {
		step = int(re.e[index+1] & primaryStepMask)
	}
	if p&0xffff == 0 {
		return decTwoBytePrimaryByOneStep(p, compressible, step)
	}
	return decThreeBytePrimaryByOneStep(p, compressible, step)
}

func (re rootElements) secondaryBefore(p, s uint32) uint32 {
	var index int
	var prevSec, sec uint32
	if p == 0 {
		index = int(re.e[ixFirstSecondary])
		prevSec = 0
		sec = re.e[index] >> 16
	} else {
		index = re.findPrimary(p) + 1
		prevSec = beforeWeight16
		sec = re.firstSecTerForPrimary(index) >> 16
	}
	for s > sec {
		prevSec = sec
		sec = re.e[index] >> 16
		index++
	}
	return prevSec
}

func (re rootElements) tertiaryBefore(p, s, t uint32) uint32 {
	var index int
	var prevTer, secTer uint32
	if p == 0 {
		if s == 0 {
			index = int(re.e[ixFirstTertiary])
			prevTer = 0
		} else {
			index = int(re.e[ixFirstSecondary])
			prevTer = beforeWeight16
		}
		secTer = re.e[index] &^ secTerDeltaFlag
	} else {
		index = re.findPrimary(p) + 1
		prevTer = beforeWeight16
		secTer = re.firstSecTerForPrimary(index)
	}
	st := s<<16 | t
	for st > secTer {
		if secTer>>16 == s {
			prevTer = secTer
		}
		secTer = re.e[index] &^ secTerDeltaFlag
		index++
	}
	return prevTer & 0xffff
}

func (re rootElements) primaryAfter(p uint32, index int, compressible bool) uint32 {
	index++
	q := re.e[index]
	if q&secTerDeltaFlag == 0 {
		if step := int(q & primaryStepMask); step != 0 {
			if p&0xffff == 0 {
				return incTwoBytePrimaryByOffset(p, compressible, step)
			}
			return incThreeBytePrimaryByOffset(p, compressible, step)
		}
	}
	for q&secTerDeltaFlag != 0 {
		index++
		q = re.e[index]
	}
	return q
}

func (re rootElements) secondaryAfter(index int, s uint32) uint32 {
	var secTer, secLimit uint32
	if index == 0 {
		index = int(re.e[ixFirstSecondary])
		secTer = re.e[index]
		secLimit = 0x10000
	} else {
		secTer = re.firstSecTerForPrimary(index + 1)
		secLimit = re.secondaryBoundary()
	}
	for {
		sec := secTer >> 16
		if sec > s {
			return sec
		}
		index++
		secTer = re.e[index]
		if secTer&secTerDeltaFlag == 0 {
			return secLimit
		}
	}
}

func (re rootElements) tertiaryAfter(index int, s, t uint32) uint32 {
	var secTer, terLimit uint32
	if index == 0 {
		if s == 0 {
			index = int(re.e[ixFirstTertiary])
			terLimit = 0x4000
		} else {
			index = int(re.e[ixFirstSecondary])
			terLimit = re.tertiaryBoundary()
		}
		secTer = re.e[index] &^ secTerDeltaFlag
	} else {
		secTer = re.firstSecTerForPrimary(index + 1)
		terLimit = re.tertiaryBoundary()
	}
	st := s<<16 | t
	for {
		if secTer > st {
			return secTer & 0xffff
		}
		index++
		secTer = re.e[index]
		if secTer&secTerDeltaFlag == 0 || secTer>>16 > s {
			return terLimit
		}
		secTer &^= secTerDeltaFlag
	}
}

func (re rootElements) firstSecTerForPrimary(index int) uint32 {
	secTer := re.e[index]
	if secTer&secTerDeltaFlag == 0 {
		return commonSecTerCE
	}
	secTer &^= secTerDeltaFlag
	if secTer > commonSecTerCE {
		return commonSecTerCE
	}
	return secTer
}

func (re rootElements) findPrimary(p uint32) int { return re.findP(p) }

func (re rootElements) findP(p uint32) int {
	start := int(re.e[ixFirstPrimary])
	limit := len(re.e) - 1
	for start+1 < limit {
		i := (start + limit) / 2
		q := re.e[i]
		if q&secTerDeltaFlag != 0 {
			j := i + 1
			for j != limit {
				q = re.e[j]
				if q&secTerDeltaFlag == 0 {
					i = j
					break
				}
				j++
			}
			if q&secTerDeltaFlag != 0 {
				j = i - 1
				for j != start {
					q = re.e[j]
					if q&secTerDeltaFlag == 0 {
						i = j
						break
					}
					j--
				}
				if q&secTerDeltaFlag != 0 {
					break
				}
			}
		}
		if p < q&0xffffff00 {
			limit = i
		} else {
			start = i
		}
	}
	return start
}
