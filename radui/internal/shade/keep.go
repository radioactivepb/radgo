package shade

import (
	"encoding/binary"
	"fmt"
	"os"
	"path/filepath"
	"sync/atomic"
)

var kept atomic.Int32

// Keep is for tests: it saves an effect, what it reads and what the processor
// made of it, for a graphics card's picture to be compared with. It does so in
// the folder that SHADE_CASES names, and nothing without that. The files are
// N.glsl, N.spv, N.hlsl, N.metal and N.case, N being a letter for the test program
// and a number. A case is numbers of 32 bits:
// width, height, rows of the block, textures; the block; for each texture
// width, height, numbers per pixel, repeat and its floats; then the picture as
// floats, the top row first.
func (p *Program) Keep(src string, s *Set, w, h int, picture [][4]float32) error {
	dir := os.Getenv("SHADE_CASES")
	if dir == "" {
		return nil
	}
	spv, err := p.SPIRV()
	if err != nil {
		return err
	}
	hlsl, err := p.HLSL()
	if err != nil {
		return err
	}
	metal, err := p.Metal()
	if err != nil {
		return err
	}
	block := p.Block(nil, s, w, h)
	names := p.Samplers()
	b := []uint32{uint32(w), uint32(h), uint32(len(block) / 4), uint32(len(names))}
	b = append(b, block...)
	for _, n := range names {
		x := s.Textures[n]
		if x == nil {
			x = black
		}
		per := 4
		if x.One {
			per = 1
		}
		repeat := uint32(0)
		if x.Repeat {
			repeat = 1
		}
		b = append(b, uint32(x.W), uint32(x.H), uint32(per), repeat)
		for y := range x.H {
			for i := range x.W {
				var c [4]float32
				x.texel(i, y, &c)
				for _, v := range c[:per] {
					b = append(b, bits(v))
				}
			}
		}
	}
	for _, c := range picture {
		for _, v := range c {
			b = append(b, bits(toHalf(v)))
		}
	}
	bin := make([]byte, 0, 4*len(b))
	for _, v := range b {
		bin = binary.LittleEndian.AppendUint32(bin, v)
	}
	base := filepath.Join(dir, fmt.Sprintf("%s%04d", filepath.Base(os.Args[0])[:1], kept.Add(1)))
	for ext, data := range map[string][]byte{".glsl": []byte(src), ".spv": spv, ".hlsl": []byte(hlsl), ".metal": []byte(metal), ".case": bin} {
		if err := os.WriteFile(base+ext, data, 0o644); err != nil {
			return err
		}
	}
	return nil
}
