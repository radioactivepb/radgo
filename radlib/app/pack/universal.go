package pack

import (
	"bytes"
	"debug/macho"
	"encoding/binary"
	"errors"
	"fmt"
	"os"
)

// Universal merges thin Mach-O executables for different architectures
// (typically GOARCH=amd64 and arm64 builds) into one universal binary at
// out, as lipo -create does. Each slice keeps its own code signature.
func Universal(out string, thin ...string) error {
	if len(thin) < 2 {
		return errors.New("pack: Universal needs at least two binaries")
	}
	var progs [][]byte
	for _, p := range thin {
		b, err := os.ReadFile(p)
		if err != nil {
			return err
		}
		progs = append(progs, b)
	}
	buf, err := merge(thin, progs)
	if err != nil {
		return fmt.Errorf("pack: %w", err)
	}
	return os.WriteFile(out, buf, 0o755)
}

// merge puts thin programs together into a universal binary. names say which
// is which in errors.
func merge(names []string, progs [][]byte) ([]byte, error) {
	type slice struct {
		cpu, sub uint32
		align    uint32
		data     []byte
	}
	var slices []slice
	seen := map[macho.Cpu]bool{}
	for i, b := range progs {
		f, err := macho.NewFile(bytes.NewReader(b))
		if err != nil {
			return nil, fmt.Errorf("%s: %w", names[i], err)
		}
		if seen[f.Cpu] {
			return nil, fmt.Errorf("two binaries for %v", f.Cpu)
		}
		seen[f.Cpu] = true
		align := uint32(12) // 4 KiB pages
		if f.Cpu == macho.CpuArm64 || f.Cpu == macho.CpuArm {
			align = 14 // 16 KiB pages
		}
		slices = append(slices, slice{uint32(f.Cpu), f.SubCpu, align, b})
	}
	var hdr bytes.Buffer
	binary.Write(&hdr, binary.BigEndian, [2]uint32{macho.MagicFat, uint32(len(slices))})
	off := uint64(8 + 20*len(slices))
	var offsets []uint64
	for _, s := range slices {
		a := uint64(1) << s.align
		off = (off + a - 1) &^ (a - 1)
		if off+uint64(len(s.data)) > 1<<32-1 {
			return nil, errors.New("universal binary larger than 4 GiB")
		}
		offsets = append(offsets, off)
		binary.Write(&hdr, binary.BigEndian, [5]uint32{s.cpu, s.sub, uint32(off), uint32(len(s.data)), s.align})
		off += uint64(len(s.data))
	}
	buf := make([]byte, off)
	copy(buf, hdr.Bytes())
	for i, s := range slices {
		copy(buf[offsets[i]:], s.data)
	}
	return buf, nil
}
