package elevate

import (
	"bytes"
	"encoding/binary"
	"encoding/json"
	"fmt"
	"io"
	"reflect"
	"strconv"
	"strings"
)

// Frame kinds.
const (
	kindHello    = "hello"    // helper to caller, first: version, pid
	kindCall     = "call"     // caller to helper: id, cmd, args
	kindProgress = "progress" // helper to caller: id, done, total
	kindResult   = "result"   // helper to caller: id, value or error
)

// frame is one message on the channel: a 4-byte big-endian length, then
// a JSON object of that many bytes.
type frame struct {
	Kind    string          `json:"kind"`
	Version int             `json:"version,omitempty"`
	PID     int             `json:"pid,omitempty"`
	EUID    *int            `json:"euid,omitempty"` // hello: -1 on Windows
	Max     int             `json:"max,omitempty"`  // hello: Server.MaxMessage; call: Options.MaxMessage
	ID      uint64          `json:"id,omitempty"`
	Cmd     string          `json:"cmd,omitempty"`
	Args    json.RawMessage `json:"args,omitempty"`
	Done    int64           `json:"done,omitempty"`
	Total   int64           `json:"total,omitempty"`
	Value   json.RawMessage `json:"value,omitempty"`
	Error   string          `json:"error,omitempty"`
}

// writeFrame writes f in one Write. A frame over max bytes is not sent.
func writeFrame(w io.Writer, f *frame, max int) error {
	b, err := json.Marshal(f)
	if err != nil {
		return err
	}
	if len(b) > max {
		return ErrTooLarge
	}
	buf := make([]byte, 4, 4+len(b))
	binary.BigEndian.PutUint32(buf, uint32(len(b)))
	_, err = w.Write(append(buf, b...))
	return err
}

// readFrame reads one frame of at most max bytes and checks its shape.
// io.EOF means the other side closed the channel between frames.
func readFrame(r io.Reader, max int) (*frame, error) {
	var hdr [4]byte
	if _, err := io.ReadFull(r, hdr[:]); err != nil {
		if err == io.ErrUnexpectedEOF {
			return nil, fmt.Errorf("%w: short length", errProtocol)
		}
		return nil, err
	}
	n := binary.BigEndian.Uint32(hdr[:])
	if n == 0 {
		return nil, fmt.Errorf("%w: empty frame", errProtocol) // SR0 M8
	}
	if uint64(n) > uint64(max) {
		return nil, ErrTooLarge
	}
	b := make([]byte, n)
	if _, err := io.ReadFull(r, b); err != nil {
		return nil, fmt.Errorf("%w: short frame", errProtocol)
	}
	if t := bytes.TrimLeft(b, " \t\r\n"); len(t) == 0 || t[0] != '{' {
		return nil, fmt.Errorf("%w: not a JSON object", errProtocol)
	}
	unknown, err := checkKeys(b)
	if err != nil {
		return nil, err
	}
	// Of a hello, the version first: another version's may not decode as f.
	var v struct {
		Kind    string `json:"kind"`
		Version int    `json:"version"`
	}
	if json.Unmarshal(b, &v); v.Kind == kindHello && v.Version > 0 && v.Version != protocolVersion {
		return nil, fmt.Errorf("%w (its channel has version %d, this program's %d)", ErrVersion, v.Version, protocolVersion)
	}
	var f frame
	dec := json.NewDecoder(bytes.NewReader(b))
	if err := dec.Decode(&f); err != nil {
		return nil, fmt.Errorf("%w: %v", errProtocol, err)
	}
	if _, err := dec.Token(); err != io.EOF {
		return nil, fmt.Errorf("%w: trailing data", errProtocol)
	}
	// A hello may name more than this version knows: a later helper says
	// there what else it can do, and a caller uses only what it knows.
	if unknown != "" && f.Kind != kindHello {
		return nil, fmt.Errorf("%w: unknown field %s", errProtocol, unknown)
	}
	if err := f.check(); err != nil {
		return nil, err
	}
	return &f, nil
}

// frameKeys are the names a frame may have, from frame's json tags.
var frameKeys = func() map[string]bool {
	m, t := map[string]bool{}, reflect.TypeFor[frame]()
	for i := range t.NumField() {
		name, _, _ := strings.Cut(t.Field(i).Tag.Get("json"), ",")
		m[name] = true
	}
	return m
}()

// checkKeys refuses a frame that names a field twice or in another case:
// encoding/json takes the last of two and ignores case, where another
// JSON reader may see something else. It looks at the frame's own names;
// what is inside args and value belongs to the commands. unknown is the
// first name that is no field of a frame, "" if there is none.
func checkKeys(b []byte) (unknown string, err error) {
	dec := json.NewDecoder(bytes.NewReader(b))
	if _, err := dec.Token(); err != nil { // the opening brace
		return "", fmt.Errorf("%w: %v", errProtocol, err)
	}
	seen := map[string]bool{}
	for dec.More() {
		t, err := dec.Token()
		if err != nil {
			return "", fmt.Errorf("%w: %v", errProtocol, err)
		}
		k, _ := t.(string)
		if !frameKeys[k] {
			for known := range frameKeys {
				if strings.EqualFold(k, known) { // encoding/json would take it
					return "", fmt.Errorf("%w: field %q is not spelled %q", errProtocol, sanitize(k, 64), known)
				}
			}
			if unknown == "" {
				unknown = strconv.Quote(sanitize(k, 64)) // never ""
			}
		}
		if seen[k] {
			return "", fmt.Errorf("%w: field %q twice", errProtocol, sanitize(k, 64))
		}
		seen[k] = true
		var v json.RawMessage
		if err := dec.Decode(&v); err != nil {
			return "", fmt.Errorf("%w: %v", errProtocol, err)
		}
	}
	return unknown, nil
}

// check refuses a frame whose fields do not fit its kind.
func (f *frame) check() error {
	bad := func(why string) error { return fmt.Errorf("%w: %s frame: %s", errProtocol, f.Kind, why) }
	switch f.Kind {
	case kindHello:
		if f.Version != protocolVersion {
			return bad(fmt.Sprintf("version %d, want %d", f.Version, protocolVersion))
		}
		if f.PID <= 0 {
			return bad("no pid")
		}
	case kindCall:
		if f.ID == 0 || f.Cmd == "" || len(f.Cmd) > 256 {
			return bad("needs an id and a command")
		}
		if f.Max < 0 {
			return bad("negative max")
		}
	case kindProgress:
		if f.ID == 0 || f.Done < 0 || f.Total < 0 {
			return bad("needs an id and counts of 0 or more")
		}
	case kindResult:
		if f.ID == 0 {
			return bad("needs an id")
		}
		if f.Error != "" && len(f.Value) > 0 {
			return bad("has both a value and an error")
		}
	default:
		return fmt.Errorf("%w: unknown frame kind %q", errProtocol, f.Kind)
	}
	return nil
}
