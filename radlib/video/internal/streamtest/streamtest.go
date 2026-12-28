// Package streamtest helps the tests of the bitstream parsers: it reads IVF
// files and the header traces of ffmpeg. Only tests import it.
package streamtest

import (
	"bufio"
	"bytes"
	"encoding/binary"
	"errors"
	"os"
	"os/exec"
	"regexp"
	"strconv"
	"strings"
	"testing"
)

// IVF returns the packets of an IVF file.
func IVF(data []byte) ([][]byte, error) {
	if len(data) < 32 || string(data[:4]) != "DKIF" {
		return nil, errors.New("not an IVF file")
	}
	data = data[32:]
	var out [][]byte
	for len(data) > 0 {
		if len(data) < 12 {
			return nil, errors.New("truncated IVF frame header")
		}
		n := binary.LittleEndian.Uint32(data)
		data = data[12:]
		if uint64(n) > uint64(len(data)) {
			return nil, errors.New("truncated IVF frame")
		}
		out = append(out, data[:n:n])
		data = data[n:]
	}
	return out, nil
}

// MakeIVF builds an IVF file of the packets.
func MakeIVF(fourcc string, w, h int, packets [][]byte) []byte {
	b := []byte("DKIF")
	b = binary.LittleEndian.AppendUint16(b, 0)
	b = binary.LittleEndian.AppendUint16(b, 32)
	b = append(b, fourcc...)
	b = binary.LittleEndian.AppendUint16(b, uint16(w))
	b = binary.LittleEndian.AppendUint16(b, uint16(h))
	b = binary.LittleEndian.AppendUint32(b, 30)
	b = binary.LittleEndian.AppendUint32(b, 1)
	b = binary.LittleEndian.AppendUint32(b, uint32(len(packets)))
	b = binary.LittleEndian.AppendUint32(b, 0)
	for i, p := range packets {
		b = binary.LittleEndian.AppendUint32(b, uint32(len(p)))
		b = binary.LittleEndian.AppendUint64(b, uint64(i))
		b = append(b, p...)
	}
	return b
}

// Field is one syntax element of a trace.
type Field struct {
	Pos   int // bit position in its unit
	Len   int // bits
	Name  string
	Value int64
}

// Section is a run of fields under one title, such as "Frame" or
// "Sequence Header".
type Section struct {
	Title  string
	Fields []Field
}

var (
	logLine   = regexp.MustCompile(`\[trace_headers @ [^\]]*\] (.*)$`)
	fieldLine = regexp.MustCompile(`^(\d+)\s+(\S+)\s+([01]*)\s*= (-?\d+)$`)
)

// HaveFFmpeg skips the test when ffmpeg is not installed.
func HaveFFmpeg(t testing.TB) {
	t.Helper()
	if _, err := exec.LookPath("ffmpeg"); err != nil {
		t.Skip("no ffmpeg")
	}
}

// Encode runs ffmpeg to make a clip and returns false when this ffmpeg
// lacks what the arguments ask for.
func Encode(t testing.TB, args ...string) bool {
	t.Helper()
	HaveFFmpeg(t)
	cmd := exec.Command("ffmpeg", append([]string{"-nostdin", "-nostats", "-v", "error", "-y"}, args...)...)
	out, err := cmd.CombinedOutput()
	if err != nil {
		t.Skipf("ffmpeg cannot make this clip: %v\n%s", err, out)
		return false
	}
	return true
}

// Trace returns ffmpeg's reading of the headers of a file: the sections of
// each packet, in the file's order.
func Trace(t testing.TB, path string) [][]Section {
	t.Helper()
	HaveFFmpeg(t)
	cmd := exec.Command("ffmpeg", "-nostdin", "-nostats", "-hide_banner", "-i", path, "-c", "copy", "-bsf:v", "trace_headers", "-f", "null", "-")
	var log bytes.Buffer
	cmd.Stderr = &log
	if err := cmd.Run(); err != nil {
		tail := log.String()
		t.Fatalf("ffmpeg trace_headers: %v\n%s", err, tail[max(0, len(tail)-2000):])
	}
	var packets [][]Section
	in := false // inside a packet, not the codec's extradata
	sc := bufio.NewScanner(&log)
	sc.Buffer(make([]byte, 1<<20), 1<<20)
	for sc.Scan() {
		m := logLine.FindStringSubmatch(sc.Text())
		if m == nil {
			continue
		}
		line := strings.TrimSpace(m[1])
		if strings.HasPrefix(line, "Packet:") {
			packets = append(packets, nil)
			in = true
			continue
		}
		if line == "Extradata" {
			in = false
			continue
		}
		if !in {
			continue
		}
		p := &packets[len(packets)-1]
		if f := fieldLine.FindStringSubmatch(line); f != nil {
			if len(*p) == 0 {
				t.Fatalf("field before a section: %q", line)
			}
			pos, _ := strconv.Atoi(f[1])
			v, err := strconv.ParseInt(f[4], 10, 64)
			if err != nil {
				t.Fatalf("trace value: %q", line)
			}
			s := &(*p)[len(*p)-1]
			s.Fields = append(s.Fields, Field{Pos: pos, Len: len(f[3]), Name: f[2], Value: v})
			continue
		}
		*p = append(*p, Section{Title: line})
	}
	if err := sc.Err(); err != nil {
		t.Fatal(err)
	}
	return packets
}

// ReadIVF reads the packets of an IVF file.
func ReadIVF(t testing.TB, path string) [][]byte {
	t.Helper()
	data, err := os.ReadFile(path)
	if err != nil {
		t.Fatal(err)
	}
	p, err := IVF(data)
	if err != nil {
		t.Fatalf("%s: %v", path, err)
	}
	return p
}

// Index splits "name[2][3]" into "name" and the indices.
func Index(name string) (string, []int) {
	base, rest, ok := strings.Cut(name, "[")
	if !ok {
		return name, nil
	}
	var idx []int
	suffix := ""
	for {
		n, after, ok := strings.Cut(rest, "]")
		if !ok {
			break
		}
		v, _ := strconv.Atoi(n)
		idx = append(idx, v)
		if !strings.HasPrefix(after, "[") {
			suffix = after
			break
		}
		rest = after[1:]
	}
	return base + suffix, idx
}
