// Package ppmdopt checks PPMd (variant H) encoder options without building
// an encoder, so that compress/ppmd and archive/sevenzip refuse bad options
// up front with one set of rules and no allocation (issue #201). The model
// memory is allocated in full by the encoder, so a throwaway encoder is
// expensive.
package ppmdopt

import (
	"errors"
	"math/bits"
)

// Bounds, as compress/ppmd's exported constants (tested there).
const (
	MinOrder   = 2
	MaxOrder   = 64
	MinMemSize = 1 << 11
	MaxMemSize = 0xFFFFFFFF - 12*3
)

// LevelOrders is the model order of each level, 1 to 9 (index 0 is
// unused). The level's memory is 1<<(19+level).
var LevelOrders = [10]int{3, 4, 4, 5, 5, 6, 8, 16, 24, 32}

// Errors. ErrProps is compress/ppmd's ErrProps.
var (
	ErrProps = errors.New("ppmd: invalid order or memory size")
	errLevel = errors.New("ppmd: level out of range")
)

// Options are the encoder options to check, as in ppmd.WriterOptions.
type Options struct {
	Level   int // 0 means 5
	Order   int // 0 picks it from Level
	MemSize uint32
}

// CheckProps reports whether order and memSize are valid model settings.
func CheckProps(order int, memSize uint32) error {
	if order < MinOrder || order > MaxOrder || memSize < MinMemSize || memSize > MaxMemSize {
		return ErrProps
	}
	if bits.UintSize == 32 && memSize > 1<<30 {
		return ErrProps
	}
	return nil
}

// Resolve checks o and returns the order and memory size it gives. It does
// not allocate.
func Resolve(o Options) (order int, mem uint32, err error) {
	lvl := o.Level
	if lvl == 0 {
		lvl = 5
	}
	if lvl < 1 || lvl > 9 {
		return 0, 0, errLevel
	}
	order, mem = o.Order, o.MemSize
	if order == 0 {
		order = LevelOrders[lvl]
	}
	if mem == 0 {
		mem = 1 << (19 + lvl)
	}
	return order, mem, CheckProps(order, mem)
}
