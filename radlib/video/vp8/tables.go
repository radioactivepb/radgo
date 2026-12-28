package vp8

// The modes of a macroblock: those of intra prediction, then those of inter
// prediction.
const (
	dcPred = iota
	vPred
	hPred
	tmPred
	bPred // each 4x4 block has a mode of its own
	nearestMV
	nearMV
	zeroMV
	newMV
	splitMV
)

// The modes of 4x4 blocks, in the order of vp8data.BlockModes.
const (
	bDC = iota
	bTM
	bVE
	bHE
	bRD
	bVR
	bLD
	bVL
	bHD
	bHU
)

// blockMode is the mode that the 4x4 blocks of a macroblock count as if it
// has one for all of them.
var blockMode = [5]uint8{dcPred: bDC, vPred: bVE, hPred: bHE, tmPred: bTM}

// How a vector of 4x4 blocks is given.
const (
	left4x4 = iota
	above4x4
	zero4x4
	new4x4
)

// The trees: a positive number is the place of the next node, others are the
// negated values at the leaves.
var (
	keyModeTree   = [8]int8{-bPred, 2, 4, 6, -dcPred, -vPred, -hPred, -tmPred}
	modeTree      = [8]int8{-dcPred, 2, 4, 6, -vPred, -hPred, -tmPred, -bPred}
	uvModeTree    = [6]int8{-dcPred, 2, -vPred, 4, -hPred, -tmPred}
	blockModeTree = [18]int8{-bDC, 2, -bTM, 4, -bVE, 6, 8, 12, -bHE, 10, -bRD, -bVR, -bLD, 14, -bVL, 16, -bHD, -bHU}
	segmentTree   = [6]int8{2, 4, -0, -1, -2, -3}
	mvModeTree    = [8]int8{-zeroMV, 2, -nearestMV, 4, -nearMV, 6, -newMV, -splitMV}
	splitTree     = [6]int8{-3, 2, -2, 4, -0, -1}
	blockMvTree   = [6]int8{-left4x4, 2, -above4x4, 4, -zero4x4, -new4x4}
	smallMvTree   = [14]int8{2, 8, 4, 6, -0, -1, -2, -3, 10, 12, -4, -5, -6, -7}
)

// The probabilities that don't change.
var (
	keyModeProbs   = [4]uint8{145, 156, 163, 128}
	keyUVModeProbs = [3]uint8{142, 114, 183}
	blockModeProbs = [9]uint8{120, 90, 79, 133, 87, 85, 80, 111, 151}
	splitProbs     = [3]uint8{110, 111, 150}
	blockMvProbs   = [5][3]uint8{{147, 136, 18}, {106, 145, 1}, {179, 121, 1}, {223, 1, 34}, {208, 1, 1}}
	mvModeProbs    = [6][4]uint8{
		{7, 1, 1, 143},
		{14, 18, 14, 107},
		{135, 64, 57, 68},
		{60, 56, 128, 65},
		{159, 134, 128, 34},
		{234, 188, 128, 28},
	}
)

// The probabilities at a key frame, and those that a frame changes one of a
// vector. The parts of a vector's are: whether it is long, the sign, the tree
// of short ones and the bits of long ones.
var (
	defaultModeProbs   = [4]uint8{112, 86, 140, 37}
	defaultUVModeProbs = [3]uint8{162, 101, 204}
	defaultMvProbs     = [2][mvProbs]uint8{
		{162, 128, 225, 146, 172, 147, 214, 39, 156, 128, 129, 132, 75, 145, 178, 206, 239, 254, 254},
		{164, 128, 204, 170, 119, 235, 140, 230, 228, 128, 130, 130, 74, 148, 180, 203, 236, 254, 254},
	}
	mvUpdates = [2][mvProbs]uint8{
		{237, 246, 253, 253, 254, 254, 254, 254, 254, 254, 254, 254, 254, 254, 250, 250, 252, 254, 254},
		{231, 243, 245, 253, 254, 254, 254, 254, 254, 254, 254, 254, 254, 254, 251, 251, 254, 254, 254},
	}
)

const (
	mvLong   = 0
	mvSign   = 1
	mvShort  = 2
	mvBits   = mvShort + 7
	longBits = 10
	mvProbs  = mvBits + longBits
)

// partitions are the ways to split a macroblock: the part of each 4x4 block.
var partitions = [4]struct {
	n    int
	part [16]uint8
}{
	{2, [16]uint8{0, 0, 0, 0, 0, 0, 0, 0, 1, 1, 1, 1, 1, 1, 1, 1}},
	{2, [16]uint8{0, 0, 1, 1, 0, 0, 1, 1, 0, 0, 1, 1, 0, 0, 1, 1}},
	{4, [16]uint8{0, 0, 1, 1, 0, 0, 1, 1, 2, 2, 3, 3, 2, 2, 3, 3}},
	{16, [16]uint8{0, 1, 2, 3, 4, 5, 6, 7, 8, 9, 10, 11, 12, 13, 14, 15}},
}

// The interpolation filters by eighths of a sample, with zeros around them
// for the eight taps of codec.FilterH.
var sixTap = [8][8]int16{
	{0, 0, 0, 128, 0, 0, 0, 0},
	{0, 0, -6, 123, 12, -1, 0, 0},
	{0, 2, -11, 108, 36, -8, 1, 0},
	{0, 0, -9, 93, 50, -6, 0, 0},
	{0, 3, -16, 77, 77, -16, 3, 0},
	{0, 0, -6, 50, 93, -9, 0, 0},
	{0, 1, -8, 36, 108, -11, 2, 0},
	{0, 0, -1, 12, 123, -6, 0, 0},
}

var bilinear = [8][8]int16{
	{0, 0, 0, 128, 0, 0, 0, 0},
	{0, 0, 0, 112, 16, 0, 0, 0},
	{0, 0, 0, 96, 32, 0, 0, 0},
	{0, 0, 0, 80, 48, 0, 0, 0},
	{0, 0, 0, 64, 64, 0, 0, 0},
	{0, 0, 0, 48, 80, 0, 0, 0},
	{0, 0, 0, 32, 96, 0, 0, 0},
	{0, 0, 0, 16, 112, 0, 0, 0},
}

var zigzag = [16]uint8{0, 1, 4, 8, 5, 2, 3, 6, 9, 12, 13, 10, 7, 11, 14, 15}

// bands are the bands of the probabilities by the place in the scan; the last
// one is for what would follow.
var bands = [17]uint8{0, 1, 2, 3, 6, 4, 5, 6, 6, 6, 6, 6, 6, 6, 6, 7, 0}

// The probabilities of the extra bits of the larger tokens.
var (
	cat3 = [...]uint8{173, 148, 140}
	cat4 = [...]uint8{176, 155, 140, 135}
	cat5 = [...]uint8{180, 157, 141, 134, 130}
	cat6 = [...]uint8{254, 254, 243, 230, 196, 177, 153, 140, 133, 130, 129}
)
