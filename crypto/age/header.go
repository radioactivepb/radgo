package age

import (
	"bufio"
	"bytes"
	"encoding/base64"
	"errors"
	"fmt"
	"io"
	"strings"
)

// b64 is the header's base64: standard alphabet, no padding, canonical.
var b64 = base64.RawStdEncoding.Strict()

const columns = 64

type header struct {
	stanzas  []*Stanza
	macInput []byte // header up to and including "---"
	mac      []byte
}

func headerErr(format string, args ...any) error {
	return fmt.Errorf("%w: "+format, append([]any{ErrInvalidHeader}, args...)...)
}

// readHeaderLine reads one LF-terminated line, keeping the raw bytes in
// raw. Read errors other than EOF (such as armor errors) are returned as
// they are.
func readHeaderLine(br *bufio.Reader, raw *bytes.Buffer) (string, error) {
	start := raw.Len()
	for {
		chunk, err := br.ReadSlice('\n')
		if raw.Len()+len(chunk) > MaxHeaderSize {
			return "", fmt.Errorf("%w: header over %d bytes", ErrTooLarge, MaxHeaderSize)
		}
		raw.Write(chunk)
		if err == nil {
			break
		}
		if err == bufio.ErrBufferFull {
			continue
		}
		if err == io.EOF {
			return "", headerErr("unexpected end of header")
		}
		return "", err
	}
	return string(raw.Bytes()[start : raw.Len()-1]), nil
}

// isB64Line reports whether s has only characters of the base64
// alphabet. Go's decoder skips '\r' and '\n', which the format forbids.
func isB64Line(s string) bool {
	for i := 0; i < len(s); i++ {
		c := s[i]
		if !('A' <= c && c <= 'Z' || 'a' <= c && c <= 'z' || '0' <= c && c <= '9' || c == '+' || c == '/') {
			return false
		}
	}
	return true
}

// decodeB64 decodes canonical unpadded base64.
func decodeB64(s string) ([]byte, error) {
	if !isB64Line(s) {
		return nil, errors.New("invalid base64 character")
	}
	return b64.DecodeString(s)
}

func isArg(s string) bool {
	if s == "" {
		return false
	}
	for i := 0; i < len(s); i++ {
		if s[i] < 0x21 || s[i] > 0x7e {
			return false
		}
	}
	return true
}

func parseHeader(br *bufio.Reader) (*header, error) {
	var raw bytes.Buffer
	line, err := readHeaderLine(br, &raw)
	if err != nil {
		return nil, err
	}
	if line+"\n" != intro {
		if strings.HasPrefix(line, "age-encryption.org/") {
			return nil, headerErr("unsupported version %q", line)
		}
		return nil, headerErr("not an age file")
	}
	h := &header{}
	for {
		start := raw.Len()
		line, err := readHeaderLine(br, &raw)
		if err != nil {
			return nil, err
		}
		if strings.HasPrefix(line, "---") {
			rest, ok := strings.CutPrefix(line, "--- ")
			if !ok || len(rest) != 43 {
				return nil, headerErr("malformed MAC line")
			}
			mac, err := decodeB64(rest)
			if err != nil {
				return nil, headerErr("malformed MAC: %v", err)
			}
			h.mac = mac
			h.macInput = append(raw.Bytes()[:start:start], "---"...)
			return h, nil
		}
		rest, ok := strings.CutPrefix(line, "-> ")
		if !ok {
			return nil, headerErr("unexpected line %q", truncate(line))
		}
		args := strings.Split(rest, " ")
		for _, a := range args {
			if !isArg(a) {
				return nil, headerErr("malformed stanza arguments %q", truncate(rest))
			}
		}
		s := &Stanza{Type: args[0], Args: args[1:]}
		for {
			line, err := readHeaderLine(br, &raw)
			if err != nil {
				return nil, err
			}
			if len(line) > columns {
				return nil, headerErr("stanza body line over %d columns", columns)
			}
			b, err := decodeB64(line)
			if err != nil {
				return nil, headerErr("malformed stanza body: %v", err)
			}
			s.Body = append(s.Body, b...)
			if len(line) < columns {
				break
			}
		}
		h.stanzas = append(h.stanzas, s)
	}
}

func truncate(s string) string {
	if len(s) > 40 {
		return s[:40] + "..."
	}
	return s
}

func checkStanza(s *Stanza) error {
	if !isArg(s.Type) {
		return fmt.Errorf("age: invalid stanza type %q", s.Type)
	}
	for _, a := range s.Args {
		if !isArg(a) {
			return fmt.Errorf("age: invalid argument %q in %s stanza", a, s.Type)
		}
	}
	return nil
}

func writeStanza(w *bytes.Buffer, s *Stanza) {
	w.WriteString("-> ")
	w.WriteString(s.Type)
	for _, a := range s.Args {
		w.WriteByte(' ')
		w.WriteString(a)
	}
	w.WriteByte('\n')
	body := b64.EncodeToString(s.Body)
	for len(body) >= columns {
		w.WriteString(body[:columns])
		w.WriteByte('\n')
		body = body[columns:]
	}
	w.WriteString(body)
	w.WriteByte('\n')
}
