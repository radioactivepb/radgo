package service

import (
	"errors"
	"strconv"
	"strings"
)

// maxLaunchctlList bounds the output parseLaunchctlList reads.
const maxLaunchctlList = 64 << 10

var errLaunchctlList = errors.New("service: cannot read launchctl list output")

// launchctlList is what Query needs from "launchctl list <label>".
type launchctlList struct {
	PID         int
	HasPID      bool
	LastExit    int
	HasLastExit bool
}

// parseLaunchctlList reads the old-style text dictionary that
// "launchctl list <label>" prints, for the top-level "PID" and
// "LastExitStatus" integers only. Nested dictionaries and arrays are
// skipped; quoted strings may hold any character but a line break.
func parseLaunchctlList(b []byte) (launchctlList, error) {
	var out launchctlList
	if len(b) > maxLaunchctlList {
		return out, errLaunchctlList
	}
	s := string(b)
	depth := 0
	for _, line := range strings.Split(s, "\n") {
		t := strings.TrimSpace(line)
		key, rest, isKey := cutQuoted(t)
		if depth == 1 && isKey {
			rest = strings.TrimSpace(rest)
			if v, ok := strings.CutPrefix(rest, "="); ok {
				v = strings.TrimSpace(v)
				if num, ok := strings.CutSuffix(v, ";"); ok {
					n, err := strconv.Atoi(strings.TrimSpace(num))
					switch {
					case err != nil:
					case key == "PID":
						out.PID, out.HasPID = n, true
					case key == "LastExitStatus":
						out.LastExit, out.HasLastExit = n, true
					}
				}
			}
		}
		d, err := nesting(t, depth)
		if err != nil {
			return launchctlList{}, err
		}
		depth = d
	}
	if depth != 0 {
		return launchctlList{}, errLaunchctlList
	}
	return out, nil
}

// cutQuoted returns the quoted string that starts t and what follows it.
func cutQuoted(t string) (q, rest string, ok bool) {
	if !strings.HasPrefix(t, `"`) {
		return "", t, false
	}
	for i := 1; i < len(t); i++ {
		switch t[i] {
		case '\\':
			i++
		case '"':
			return t[1:i], t[i+1:], true
		}
	}
	return "", t, false
}

// nesting returns the nesting depth after the line t, starting from d,
// skipping quoted strings. Depth may not go below 0 or above 64.
func nesting(t string, d int) (int, error) {
	inQ := false
	for i := 0; i < len(t); i++ {
		c := t[i]
		switch {
		case inQ && c == '\\':
			i++
		case c == '"':
			inQ = !inQ
		case inQ:
		case c == '{' || c == '(':
			d++
		case c == '}' || c == ')':
			d--
		}
		if d < 0 || d > 64 {
			return 0, errLaunchctlList
		}
	}
	if inQ {
		return 0, errLaunchctlList
	}
	return d, nil
}

// printedPath returns the plist path in "launchctl print" output: the
// top-level "path = ..." line, indented by one tab. Empty when missing.
func printedPath(out string) string {
	for _, l := range strings.Split(out, "\n") {
		if v, ok := strings.CutPrefix(l, "\tpath = "); ok {
			return strings.TrimRight(v, "\r")
		}
	}
	return ""
}
