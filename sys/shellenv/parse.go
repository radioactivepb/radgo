package shellenv

import (
	"bytes"
)

// parse extracts the NUL-separated "key=value" entries printed between
// the first two markers in out. Entries without "=" or with an empty key
// are dropped. It reports false if the markers are missing or no entry is
// left.
func parse(out []byte, marker string) ([]string, bool) {
	m := []byte(marker)
	_, rest, ok := bytes.Cut(out, m)
	if !ok {
		return nil, false
	}
	body, _, ok := bytes.Cut(rest, m)
	if !ok {
		return nil, false
	}
	var env []string
	for _, e := range bytes.Split(body, []byte{0}) {
		k, _, ok := bytes.Cut(e, []byte{'='})
		if !ok || len(k) == 0 {
			continue
		}
		env = append(env, string(e))
	}
	return env, len(env) > 0
}
