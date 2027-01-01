package docscheck_test

import (
	"os"
	"path"
	"path/filepath"
	"regexp"
	"slices"
	"strings"
	"testing"
)

// discoveryTasks is the fixed set of tasks that discovery is measured
// with. Keep it unchanged, so that numbers stay comparable.
var discoveryTasks = []struct{ task, pkg, name string }{
	{"show a toast", "radui/widget", "ShowToast"},
	{"parse a DXF", "radlib/cad/dxf", "Read"},
	{"window with a list", "radui/widget", "NewList"},
	{"settings window", "radui/widget", "NewSettingsView"},
	{"save settings", "radlib/app/settings", "Open"},
	{"run work in the background", "radui/widget", "Go"},
	{"open a file dialog", "radui/widget", "ShowFileDialog"},
	{"tray icon", "radui/widget/tray", "New"},
	{"desktop notification", "radlib/sys/notify", "Send"},
	{"dropped files", "radui/widget", "OnDrop"},
	{"play a video", "radui/widget/playerview", "New"},
	{"retry an HTTP request", "radlib/net/retry", "Do"},
	{"download with progress", "radlib/net/download", "File"},
	{"key-value store", "radlib/storage/kv", "Open"},
	{"line chart", "radui/widget/chart", "NewLineChart"},
	{"single instance", "radlib/app/instance", "Start"},
	{"write a file atomically", "radlib/sys/atomicfile", "WriteFile"},
	{"store a password", "radlib/sys/keyring", "SetPassword"},
	{"extract a zip", "radlib/archive/extract", "File"},
	{"auto update", "radlib/app/update", "NewChecker"},
}

// budget is the most a reader following README.md and the cookbook may
// have to read for any task.
const budget = 24 << 10

// TestDiscovery measures what a reader opens to get from README.md to
// the package and name for a task. With docs/cookbook.md: README.md and
// the cookbook. Without it: README.md, the library's README.md and, if
// that does not name both, the package's README.md. The figures are
// whole files, and (top-down) the bytes read when stopping at the first
// line that names the answer. Set DOCS_TREE to measure another checkout.
//
//	go test -run Discovery -v ./internal/docscheck
func TestDiscovery(t *testing.T) {
	tree := os.Getenv("DOCS_TREE")
	if tree == "" {
		tree = root
	}
	load := func(p string) string {
		b, _ := os.ReadFile(filepath.Join(tree, p))
		return string(b)
	}
	// upTo is the length of s through the first line that matches.
	upTo := func(s string, re *regexp.Regexp) int {
		m := re.FindStringIndex(s)
		if m == nil {
			return len(s)
		}
		end := strings.IndexByte(s[m[1]:], '\n')
		if end < 0 {
			return len(s)
		}
		return m[1] + end + 1
	}
	readme := load("README.md")
	cookbook := load("docs/cookbook.md")
	var rs []recipe
	if cookbook != "" {
		rs = recipes(t, cookbook)
	}
	var files, whole, top, found int
	for _, task := range discoveryTasks {
		word := regexp.MustCompile(`\b` + regexp.QuoteMeta(task.name) + `\b`)
		n, size, read := 0, 0, 0
		open := func(s string, stop *regexp.Regexp) {
			n++
			size += len(s)
			if stop == nil {
				read += len(s)
			} else {
				read += upTo(s, stop)
			}
		}
		ok := false
		open(readme, nil)
		i := slices.IndexFunc(rs, func(r recipe) bool {
			return r.pkg == task.pkg && slices.ContainsFunc(r.names, func(s string) bool { return word.MatchString(s) })
		})
		if i >= 0 {
			row := regexp.MustCompile(regexp.QuoteMeta("| " + rs[i].task + " |"))
			open(cookbook, row)
			ok = true
		} else {
			lib, short, _ := strings.Cut(task.pkg, "/")
			area := load(lib + "/README.md")
			named := word.MatchString(area) && strings.Contains(area, short)
			open(area, word)
			if !named {
				pkg := load(path.Join(task.pkg, "README.md"))
				open(pkg, word)
				named = word.MatchString(pkg)
			}
			ok = named
		}
		if ok {
			found++
		}
		files, whole, top = files+n, whole+size, top+read
		t.Logf("%-28s files %d  bytes %7d  top-down %7d  found %v", task.task, n, size, read, ok)
		if tree == root && (!ok || size > budget) {
			t.Errorf("%q: the cookbook must lead to %s %s within %d bytes", task.task, task.pkg, task.name, budget)
		}
	}
	k := len(discoveryTasks)
	t.Logf("mean of %d tasks: files %.1f, bytes %d, top-down %d, found %d", k, float64(files)/float64(k), whole/k, top/k, found)
}
