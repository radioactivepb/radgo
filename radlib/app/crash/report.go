package crash

import (
	"bytes"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"runtime"
	"sort"
	"strings"
	"time"

	"git.radon.win/radon/radgo/radlib/sys/dirs"
)

// Report is what was kept of one run that crashed. The program shows it,
// sends it, saves it (WriteTo) or deletes it (Delete); Delete it once it
// is dealt with, or Pending returns it again on the next start. Text
// fields have home folder paths replaced by "~" and Options.Redact
// applied. A Report marshals to JSON with these field names.
type Report struct {
	// ID names the run: its UTC start time and a random suffix. IDs sort
	// by start time.
	ID string `json:"id"`

	// Version is Options.Version of the crashed run.
	Version string `json:"version,omitempty"`

	// GoVersion, OS and Arch are runtime.Version, runtime.GOOS and
	// runtime.GOARCH of the crashed run.
	GoVersion string `json:"go,omitempty"`
	OS        string `json:"os,omitempty"`
	Arch      string `json:"arch,omitempty"`

	// Build is the crashed run's build information in the text form of
	// runtime/debug.BuildInfo.String (debug.ParseBuildInfo reads it
	// back), or "" if the binary had none.
	Build string `json:"build,omitempty"`

	// Start is when the run called Init; Time is when the crash output
	// was last written. Uptime is Time - Start; it is not in the JSON,
	// which has both times. Start is zero when the file's header was lost,
	// and Uptime is then 0.
	Start  time.Time     `json:"start,omitzero"`
	Time   time.Time     `json:"time"`
	Uptime time.Duration `json:"-"`

	// Panic is the panic value as %+v formats it, when the panic came
	// through Go; "" otherwise.
	Panic string `json:"panic,omitempty"`

	// Stack is what the runtime printed: the panic or fatal error message
	// and the stack trace. Truncated says it was cut to Options.MaxSize.
	Stack     string `json:"stack"`
	Truncated bool   `json:"truncated,omitempty"`

	// Log is the run's last log records from Recorder.Handler, oldest
	// first, in slog.TextHandler's format.
	Log []string `json:"log,omitempty"`

	dir string
}

// maxHeader bounds the header line of a .crash file, in bytes.
const maxHeader = 256 << 10

// Pending returns the reports of earlier runs that crashed, newest first.
// It skips runs still going in another process (a second copy of the
// program), deletes runs that ended without a crash, and keeps only the
// newest Options.MaxReports reports on disk, deleting older ones.
//
// Two running copies of the program may both get the same report; the
// first Delete wins and the other's Delete returns nil.
func (r *Recorder) Pending() ([]*Report, error) {
	r.mu.Lock()
	closed := r.closed
	r.mu.Unlock()
	if closed {
		return nil, ErrClosed
	}
	return r.scan(true)
}

// sweep deletes finished runs that did not crash and reports over
// MaxReports, as Init does.
func (r *Recorder) sweep() { r.scan(false) }

type found struct {
	id   string
	data []byte
	mod  time.Time
}

func (r *Recorder) scan(read bool) ([]*Report, error) {
	ents, err := os.ReadDir(r.dir)
	if err != nil {
		return nil, fmt.Errorf("crash: %w", err)
	}
	limit := maxHeader + maxPanic + 1024 + r.opt.MaxSize
	var crashed []found
	for _, e := range ents {
		if lockAfterOpen && e.Type().IsRegular() && strings.HasSuffix(e.Name(), newExt) {
			removeStaleNew(filepath.Join(r.dir, e.Name()))
			continue
		}
		id, ok := strings.CutSuffix(e.Name(), crashExt)
		if !ok || id == r.id || !e.Type().IsRegular() {
			continue
		}
		f, err := claim(filepath.Join(r.dir, e.Name()))
		if err != nil {
			continue // running in another process, or unreadable
		}
		fi, err := f.Stat()
		var data []byte
		if err == nil {
			data, err = io.ReadAll(io.LimitReader(f, int64(limit)+1))
		}
		f.Close()
		if err != nil {
			continue
		}
		if !hasCrash(data) {
			removeRun(r.dir, id)
			continue
		}
		crashed = append(crashed, found{id, data, fi.ModTime()})
	}
	sort.Slice(crashed, func(i, j int) bool { return crashed[i].id > crashed[j].id })
	if len(crashed) > r.opt.MaxReports {
		for _, c := range crashed[r.opt.MaxReports:] {
			removeRun(r.dir, c.id)
		}
		crashed = crashed[:r.opt.MaxReports]
	}
	if !read {
		return nil, nil
	}
	red := newRedactor(dirs.Default().Home(), runtime.GOOS, r.opt.Redact)
	reports := make([]*Report, 0, len(crashed))
	for _, c := range crashed {
		rep := parse(c.data, r.opt.MaxSize, len(c.data) > limit)
		rep.ID, rep.dir, rep.Time = c.id, r.dir, c.mod
		if !rep.Start.IsZero() {
			// File times are coarser than the clock: never before Start.
			if rep.Time.Before(rep.Start) {
				rep.Time = rep.Start
			}
			rep.Uptime = rep.Time.Sub(rep.Start)
		}
		if r.opt.LogLines > 0 {
			rep.Log, _ = readLog(filepath.Join(r.dir, c.id), r.opt.LogLines)
		}
		rep.redact(red)
		reports = append(reports, rep)
	}
	return reports, nil
}

// staleNew is how old an unlocked ".crash-new" file must be for sweep to
// remove it: Init holds it for a moment only, from making it until it is
// locked and renamed, and must not lose it in that moment.
const staleNew = time.Minute

// removeStaleNew removes a ".crash-new" file left by an Init that died
// before renaming it, if no process holds it and it is old enough.
func removeStaleNew(path string) {
	fi, err := os.Stat(path)
	if err != nil || time.Since(fi.ModTime()) < staleNew {
		return
	}
	f, err := claim(path)
	if err != nil {
		return // locked by a running Init, or gone
	}
	os.Remove(path)
	f.Close()
}

// hasCrash reports whether a .crash file holds more than its header.
func hasCrash(data []byte) bool {
	if bytes.HasPrefix(data, []byte(headerPrefix)) {
		i := bytes.IndexByte(data, '\n')
		if i < 0 {
			return false
		}
		data = data[i+1:]
	}
	return len(bytes.TrimSpace(data)) > 0
}

// parse reads a .crash file: the header line, then the runtime's output
// with the panic lines Go wrote mixed in.
func parse(data []byte, maxSize int, cut bool) *Report {
	rep := &Report{Truncated: cut}
	if bytes.HasPrefix(data, []byte(headerPrefix)) {
		line, rest, _ := bytes.Cut(data, []byte{'\n'})
		var h header
		if json.Unmarshal(line[len(headerPrefix):], &h) == nil {
			rep.Version, rep.GoVersion, rep.OS, rep.Arch = h.Version, h.GoVersion, h.OS, h.Arch
			rep.Build, rep.Start = h.Build, h.Start
		}
		data = rest
	}
	var stack []byte
	for len(data) > 0 {
		line, rest, _ := bytes.Cut(data, []byte{'\n'})
		data = rest
		if p, ok := bytes.CutPrefix(line, []byte(panicPrefix)); ok {
			var s string
			if json.Unmarshal(p, &s) == nil {
				if rep.Panic == "" {
					rep.Panic = s
				}
				continue
			}
		}
		stack = append(append(stack, line...), '\n')
	}
	if len(stack) > maxSize {
		stack = []byte(truncUTF8(string(stack), maxSize))
		rep.Truncated = true
	}
	rep.Stack = strings.Trim(string(stack), "\n")
	return rep
}

func (rep *Report) redact(red func(string) string) {
	rep.Build = red(rep.Build)
	rep.Panic = red(rep.Panic)
	rep.Stack = red(rep.Stack)
	for i, l := range rep.Log {
		rep.Log[i] = red(l)
	}
}

// Delete removes the report's files. A report already deleted (by
// another copy of the program, say) is not an error.
func (rep *Report) Delete() error {
	if rep.dir == "" || rep.ID == "" {
		return errors.New("crash: Report not from Pending")
	}
	if err := removeRun(rep.dir, rep.ID); err != nil {
		return fmt.Errorf("crash: %w", err)
	}
	return nil
}

// String returns the report as plain text, as WriteTo writes it.
func (rep *Report) String() string {
	var b strings.Builder
	rep.WriteTo(&b)
	return b.String()
}

// WriteTo writes the report as plain text, for showing it to the user,
// attaching it to an email or saving it to a file. Use encoding/json for
// a machine-readable form.
func (rep *Report) WriteTo(w io.Writer) (int64, error) {
	var b strings.Builder
	fmt.Fprintf(&b, "Crash report %s\n", rep.ID)
	if rep.Version != "" {
		fmt.Fprintf(&b, "Version: %s\n", rep.Version)
	}
	if rep.GoVersion != "" || rep.OS != "" {
		fmt.Fprintf(&b, "Go:      %s %s/%s\n", rep.GoVersion, rep.OS, rep.Arch)
	}
	if !rep.Start.IsZero() {
		fmt.Fprintf(&b, "Started: %s\n", rep.Start.UTC().Format(time.RFC3339))
	}
	fmt.Fprintf(&b, "Crashed: %s", rep.Time.UTC().Format(time.RFC3339))
	if !rep.Start.IsZero() {
		fmt.Fprintf(&b, " (after %s)", rep.Time.Sub(rep.Start).Round(time.Second))
	}
	b.WriteString("\n")
	if rep.Panic != "" {
		fmt.Fprintf(&b, "\nPanic value:\n%s\n", rep.Panic)
	}
	fmt.Fprintf(&b, "\n%s\n", rep.Stack)
	if rep.Truncated {
		b.WriteString("[output cut]\n")
	}
	if len(rep.Log) > 0 {
		b.WriteString("\nLast log lines:\n")
		for _, l := range rep.Log {
			b.WriteString(l)
			b.WriteByte('\n')
		}
	}
	if rep.Build != "" {
		fmt.Fprintf(&b, "\nBuild:\n%s\n", strings.TrimRight(rep.Build, "\n"))
	}
	n, err := io.WriteString(w, b.String())
	return int64(n), err
}

// newRedactor returns a function that replaces the home folder home (and
// the folder it links to) with "~" in a text, then applies extra. On
// Windows and macOS, whose file systems usually ignore case, ASCII case
// is ignored; on Windows any run of slashes and backslashes separates the
// folders, since paths are written with either, and quoting, as by %q and
// slog's TextHandler, doubles backslashes.
func newRedactor(home, goos string, extra func(string) string) func(string) string {
	var homes []string
	add := func(h string) {
		if h == "" || h == "/" || len(h) < 3 {
			return
		}
		for _, x := range homes {
			if x == h {
				return
			}
		}
		homes = append(homes, h)
	}
	if home != "" {
		home = filepath.Clean(home)
		add(home)
		if real, err := filepath.EvalSymlinks(home); err == nil {
			add(real)
		}
	}
	sort.Slice(homes, func(i, j int) bool { return len(homes[i]) > len(homes[j]) })
	return func(s string) string {
		for _, h := range homes {
			s = replacePath(s, h, "~", goos)
		}
		if extra != nil {
			s = extra(s)
		}
		return s
	}
}

// replacePath replaces p in s with with where p is a whole path prefix:
// not preceded or followed by a byte that could be part of a file name.
func replacePath(s, p, with, goos string) string {
	var b strings.Builder
	done := 0 // s[:done] is in b
	for i := 0; i < len(s); {
		n := 0
		// A path that starts with separators (\\server) is looked for only at
		// the first of a run of them.
		if i == 0 || !nameByte(s[i-1]) && !(isSep(p[0], goos) && isSep(s[i-1], goos)) {
			n = pathPrefix(s[i:], p, goos)
		}
		if n == 0 || i+n < len(s) && nameByte(s[i+n]) {
			i++
			continue
		}
		b.WriteString(s[done:i])
		b.WriteString(with)
		i += n
		done = i
	}
	if done == 0 {
		return s
	}
	b.WriteString(s[done:])
	return b.String()
}

// pathPrefix returns the length of the path p at the start of s, compared
// as newRedactor says, or 0 if s does not start with it.
func pathPrefix(s, p, goos string) int {
	fold := goos == "windows" || goos == "darwin"
	i, j := 0, 0
	for j < len(p) {
		if i == len(s) {
			return 0
		}
		if isSep(p[j], goos) && isSep(s[i], goos) {
			for i < len(s) && isSep(s[i], goos) {
				i++
			}
			for j < len(p) && isSep(p[j], goos) {
				j++
			}
			continue
		}
		if s[i] != p[j] && !(fold && lower(s[i]) == lower(p[j])) {
			return 0
		}
		i++
		j++
	}
	return i
}

// isSep reports whether c is a separator that quoting may repeat, or that
// may be written in two ways.
func isSep(c byte, goos string) bool { return goos == "windows" && (c == '\\' || c == '/') }

func lower(c byte) byte {
	if 'A' <= c && c <= 'Z' {
		c += 'a' - 'A'
	}
	return c
}

// nameByte reports whether c can be part of a file name next to a path
// (so that /home/al does not match inside /home/alice).
func nameByte(c byte) bool {
	return c >= 0x80 || c == '.' || c == '-' || c == '_' ||
		'0' <= c && c <= '9' || 'a' <= c && c <= 'z' || 'A' <= c && c <= 'Z'
}
