// Package shaders holds the Direct3D 11 shaders: their HLSL, a port of the
// GLSL in package vulkan, and what Microsoft's compiler made of it. After a
// change of a .hlsl file run package compile on Windows.
package shaders

import (
	"crypto/sha256"
	"embed"
	"encoding/hex"
	"fmt"
	"io/fs"
	"strings"
)

// One pattern for .hlsl and .dxbc, as a pattern of its own for .dxbc would
// not build before the first compile, and the compiler imports this package.
//
//go:embed *.[dh]??[cl]
var files embed.FS

// Names are the shaders. The source of one is in <name>.hlsl and the
// compiled shader in <name>.dxbc. The entry point of all is "main"; those
// ending in .vert are vs_5_0, the others ps_5_0.
var Names = []string{"paint.vert", "paint.frag", "composite.frag", "paint_lcd.frag", "effects.frag", "video.frag", "encode.frag", "copy.vert", "copy.frag"}

// Source returns the whole source of a shader, as it was when the program
// was built.
func Source(name string) (string, error) { return Assemble(files, name) }

// Assemble puts together the source of a shader from the files in fsys: each
// line #include "file" is replaced by that file, with #line directives so
// that the compiler's messages name the right file and line. An included file
// can't include others. Line ends are LF, whatever the files have.
func Assemble(fsys fs.FS, name string) (string, error) {
	read := func(file string) (string, error) {
		b, err := fs.ReadFile(fsys, file)
		return strings.ReplaceAll(string(b), "\r\n", "\n"), err
	}
	file := name + ".hlsl"
	text, err := read(file)
	if err != nil {
		return "", fmt.Errorf("shaders: %w", err)
	}
	var out strings.Builder
	for i, line := range strings.SplitAfter(text, "\n") {
		rest, ok := strings.CutPrefix(line, `#include "`)
		if !ok {
			out.WriteString(line)
			continue
		}
		inner, _, ok := strings.Cut(rest, `"`)
		if !ok {
			return "", fmt.Errorf("shaders: %s: line %d: bad #include", file, i+1)
		}
		included, err := read(inner)
		if err != nil {
			return "", fmt.Errorf("shaders: %s: line %d: %w", file, i+1, err)
		}
		fmt.Fprintf(&out, "#line 1 %q\n%s", inner, included)
		if !strings.HasSuffix(included, "\n") {
			out.WriteByte('\n')
		}
		fmt.Fprintf(&out, "#line %d %q\n", i+2, file)
	}
	return out.String(), nil
}

// Hash returns the SHA-256 of a source in hexadecimal.
func Hash(source string) string {
	sum := sha256.Sum256([]byte(source))
	return hex.EncodeToString(sum[:])
}

// Sum returns the hash of a shader's source, or "" if there is none. The
// file sources.sum has those of the sources that the .dxbc files were
// compiled from, one line for each shader: the hash, two spaces, the name.
func Sum(name string) string {
	s, err := Source(name)
	if err != nil {
		return ""
	}
	return Hash(s)
}

// Compiled returns a shader as D3DCompile made it.
func Compiled(name string) ([]byte, error) {
	b, err := files.ReadFile(name + ".dxbc")
	if err != nil {
		return nil, fmt.Errorf("shaders: %w", err)
	}
	return b, nil
}
