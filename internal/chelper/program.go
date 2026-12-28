//go:build linux && (amd64 || arm64)

package chelper

import (
	"bytes"
	"debug/elf"
	"encoding/binary"
	"errors"
	"fmt"
	"io"
)

// interpreter returns the path of the system's dynamic loader: the one
// that a program which every system has asks for.
func interpreter() (string, error) {
	var first error
	for _, name := range []string{"/bin/sh", "/usr/bin/env"} {
		s, err := interpreterOf(name)
		if err == nil {
			return s, nil
		}
		if first == nil {
			first = err
		}
	}
	return "", first
}

func interpreterOf(name string) (string, error) {
	f, err := elf.Open(name)
	if err != nil {
		return "", err
	}
	defer f.Close()
	if f.Machine != machine || f.Class != elf.ELFCLASS64 {
		return "", fmt.Errorf("%s is for %v", name, f.Machine)
	}
	for _, p := range f.Progs {
		if p.Type != elf.PT_INTERP {
			continue
		}
		b, err := io.ReadAll(io.LimitReader(p.Open(), interpMax+1))
		if err != nil {
			return "", err
		}
		b = bytes.TrimRight(b, "\x00")
		if len(b) == 0 || len(b) >= interpMax {
			return "", fmt.Errorf("%s: bad loader path", name)
		}
		return string(b), nil
	}
	return "", errors.New(name + " is static")
}

// Where things are in the program's first page.
const (
	symAt     = 0x200
	relaAt    = 0x300
	hashAt    = 0x380
	strAt     = 0x400
	interpAt  = 0x500
	interpMax = 0x400
	mainAt    = 0x100 // in the code page; the code computes it too
	dynAt     = 0x100 // in the table's page
)

// imports are the first words of the table at the start of the third page.
// The code knows their order; the arena's address and size follow.
var imports = []string{"__libc_start_main", "dlopen", "dlsym"}

// program returns the helper program as an ELF file of three pages: the
// headers and what ld.so reads, the code, and the table with the dynamic
// section.
func program(interp string, arena, size uint64) []byte {
	le := binary.LittleEndian
	const code, table, dyn = pageSize, 2 * pageSize, 2*pageSize + dynAt
	img := make([]byte, 3*pageSize)

	strs := []byte{0}
	str := func(s string) uint64 {
		at := len(strs)
		strs = append(append(strs, s...), 0)
		return uint64(at)
	}
	libc, libdl := str("libc.so.6"), str("libdl.so.2") // libdl: dlopen, before glibc 2.34
	for i, s := range imports {
		sym := img[symAt+24*(i+1):]
		le.PutUint32(sym, uint32(str(s)))
		sym[4] = byte(elf.ST_INFO(elf.STB_GLOBAL, elf.STT_FUNC))
		rela := img[relaAt+24*i:]
		le.PutUint64(rela, uint64(table+8*i))
		le.PutUint64(rela[8:], uint64(i+1)<<32|relocGlobDat)
	}
	copy(img[strAt:interpAt], strs)
	copy(img[interpAt:interpAt+interpMax], interp)
	// A hash table with one bucket. ld.so reads the number of symbols
	// from it, and nobody looks anything up.
	n := uint32(len(imports) + 1)
	hash := []uint32{1, n, 1, 0}
	for i := uint32(1); i < n; i++ {
		hash = append(hash, (i+1)%n)
	}
	for i, v := range hash {
		le.PutUint32(img[hashAt+4*i:], v)
	}

	copy(img[code:code+mainAt], startCode)
	copy(img[code+mainAt:table], loopCode)
	le.PutUint64(img[table+8*len(imports):], arena)
	le.PutUint64(img[table+8*len(imports)+8:], size)
	dynamic := []struct {
		tag elf.DynTag
		val uint64
	}{
		{elf.DT_NEEDED, libc}, {elf.DT_NEEDED, libdl},
		{elf.DT_HASH, hashAt}, {elf.DT_STRTAB, strAt}, {elf.DT_SYMTAB, symAt},
		{elf.DT_STRSZ, uint64(len(strs))}, {elf.DT_SYMENT, 24},
		{elf.DT_RELA, relaAt}, {elf.DT_RELASZ, uint64(24 * len(imports))}, {elf.DT_RELAENT, 24},
		{elf.DT_BIND_NOW, 0}, {elf.DT_NULL, 0},
	}
	for i, d := range dynamic {
		le.PutUint64(img[dyn+16*i:], uint64(d.tag))
		le.PutUint64(img[dyn+16*i+8:], d.val)
	}

	segments := []struct {
		typ              elf.ProgType
		flags            elf.ProgFlag
		off, size, align uint64
	}{
		{elf.PT_PHDR, elf.PF_R, 64, 0, 8}, // ld.so learns the load address from it
		{elf.PT_INTERP, elf.PF_R, interpAt, uint64(len(interp) + 1), 1},
		{elf.PT_LOAD, elf.PF_R, 0, pageSize, pageSize},
		{elf.PT_LOAD, elf.PF_R | elf.PF_X, code, pageSize, pageSize},
		{elf.PT_LOAD, elf.PF_R | elf.PF_W, table, pageSize, pageSize},
		{elf.PT_DYNAMIC, elf.PF_R | elf.PF_W, dyn, uint64(16 * len(dynamic)), 8},
		{elf.PT_GNU_STACK, elf.PF_R | elf.PF_W, 0, 0, 16}, // not executable
	}
	segments[0].size = uint64(56 * len(segments))
	copy(img, "\x7fELF\x02\x01\x01")
	le.PutUint16(img[16:], uint16(elf.ET_DYN))
	le.PutUint16(img[18:], uint16(machine))
	le.PutUint32(img[20:], 1)
	le.PutUint64(img[24:], code) // entry point
	le.PutUint64(img[32:], 64)   // program headers
	le.PutUint16(img[52:], 64)
	le.PutUint16(img[54:], 56)
	le.PutUint16(img[56:], uint16(len(segments)))
	for i, s := range segments {
		b := img[64+56*i:]
		le.PutUint32(b, uint32(s.typ))
		le.PutUint32(b[4:], uint32(s.flags))
		for j, v := range []uint64{s.off, s.off, s.off, s.size, s.size, s.align} {
			le.PutUint64(b[8+8*j:], v)
		}
	}
	return img
}
