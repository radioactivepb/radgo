package age

import (
	"bufio"
	"errors"
	"fmt"
	"io"
	"strings"
)

// ParseIdentities reads an identity file as age-keygen writes it: one
// "AGE-SECRET-KEY-1..." key per line, with blank lines and lines
// starting with '#' ignored. Other key types (plugins, post-quantum,
// SSH) are an error naming the line. It reads at most MaxKeyFileSize
// bytes.
func ParseIdentities(r io.Reader) ([]Identity, error) {
	var ids []Identity
	err := keyLines(r, func(n int, line string) error {
		id, err := ParseX25519Identity(line)
		if err != nil {
			return fmt.Errorf("age: identity file line %d: unsupported or malformed key", n)
		}
		ids = append(ids, id)
		return nil
	})
	if err != nil {
		return nil, err
	}
	if len(ids) == 0 {
		return nil, errors.New("age: no identities in identity file")
	}
	return ids, nil
}

// ParseRecipients reads a recipients file: one "age1..." key per line,
// with blank lines and lines starting with '#' ignored. Other key types
// are an error naming the line. It reads at most MaxKeyFileSize bytes.
func ParseRecipients(r io.Reader) ([]Recipient, error) {
	var rs []Recipient
	err := keyLines(r, func(n int, line string) error {
		rc, err := ParseX25519Recipient(line)
		if err != nil {
			return fmt.Errorf("age: recipients file line %d: unsupported or malformed key", n)
		}
		rs = append(rs, rc)
		return nil
	})
	if err != nil {
		return nil, err
	}
	if len(rs) == 0 {
		return nil, errors.New("age: no recipients in recipients file")
	}
	return rs, nil
}

func keyLines(r io.Reader, f func(n int, line string) error) error {
	lr := &io.LimitedReader{R: r, N: MaxKeyFileSize + 1}
	sc := bufio.NewScanner(lr)
	sc.Buffer(nil, MaxKeyFileSize+1)
	n := 0
	for sc.Scan() {
		n++
		line := strings.TrimSpace(sc.Text())
		if line == "" || strings.HasPrefix(line, "#") {
			continue
		}
		if err := f(n, line); err != nil {
			return err
		}
	}
	if lr.N <= 0 {
		return fmt.Errorf("%w: key file over %d bytes", ErrTooLarge, MaxKeyFileSize)
	}
	return sc.Err()
}
