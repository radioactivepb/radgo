package vp9

import "git.radon.win/radon/radgo/radlib/video/internal/codec"

// The trees of the syntax elements (9.3.1). A positive number is the index of
// the next node, the others are values, negated.

var partitionTree = [6]int8{0, 2, -partitionHorz, 4, -partitionVert, -partitionSplit}

var intraModeTree = [18]int8{
	-dcPred, 2, -tmPred, 4, -vPred, 6, 8, 12, -hPred, 10, -d135Pred, -d117Pred,
	-d45Pred, 14, -d63Pred, 16, -d153Pred, -d207Pred,
}

var segmentTree = [14]int8{2, 4, 6, 8, 10, 12, 0, -1, -2, -3, -4, -5, -6, -7}

var binaryTree = [2]int8{0, -1}

// txSizeTrees by the largest transform size.
var txSizeTrees = [4][]int8{
	nil,
	{-tx4x4, -tx8x8},
	{-tx4x4, 2, -tx8x8, -tx16x16},
	{-tx4x4, 2, -tx8x8, 4, -tx16x16, -tx32x32},
}

var interModeTree = [6]int8{-(zeroMV - nearestMV), 2, 0, 4, -(nearMV - nearestMV), -(newMV - nearestMV)}

var interpFilterTree = [4]int8{0, 2, -1, -2}

var mvJointTree = [6]int8{-mvJointZero, 2, -mvJointHnzvz, 4, -mvJointHzvnz, -mvJointHnzvnz}

var mvClassTree = [20]int8{0, 2, -1, 4, 6, 8, -2, -3, 10, 12, -4, -5, -6, 14, 16, 18, -7, -8, -9, -10}

var mvFrTree = [6]int8{0, 2, -1, 4, -2, -3}

var smallTokenTree = [6]int8{0, 0, 0, 4, -1, -2}

const (
	partitionNone = iota
	partitionHorz
	partitionVert
	partitionSplit
)

const (
	block4x4 = iota
	block4x8
	block8x4
	block8x8
	block8x16
	block16x8
	block16x16
	block16x32
	block32x16
	block32x32
	block32x64
	block64x32
	block64x64
	blockInvalid
)

const (
	tx4x4 = iota
	tx8x8
	tx16x16
	tx32x32
)

const txModeSelect = 4 // tx_mode

// Transform types: the columns come first in the names.
const (
	dctDct = iota
	adstDct
	dctAdst
	adstAdst
)

// The prediction modes: y_mode.
const (
	dcPred = iota
	vPred
	hPred
	d45Pred
	d135Pred
	d117Pred
	d153Pred
	d207Pred
	d63Pred
	tmPred
	nearestMV
	nearMV
	zeroMV
	newMV
)

const (
	mvJointZero = iota
	mvJointHnzvz
	mvJointHzvnz
	mvJointHnzvnz
)

// Values of ref_frame. NONE is 0 too, for the second one.
const (
	intraFrame = iota
	lastFrame
	goldenFrame
	altrefFrame
)

// Values of reference_mode.
const (
	singleReference = iota
	compoundReference
	referenceModeSelect
)

// Segmentation features.
const (
	segLvlAltQ = iota
	segLvlAltL
	segLvlRefFrame
	segLvlSkip
)

// initBool is init_bool over data.
func initBool(b *codec.BoolDecoder, data []byte) error {
	if len(data) == 0 {
		return invalid("no data for the symbols")
	}
	b.Init(data)
	if b.Read(128) != 0 {
		return invalid("marker bit is set")
	}
	return nil
}
