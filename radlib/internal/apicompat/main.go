package main

import (
	"encoding/json"
	"errors"
	"flag"
	"fmt"
	"io"
	"os"
	"os/exec"
	"path/filepath"
	"sort"
	"strings"
	"sync"
)

// Exit codes.
const (
	exitOK    = 0 // no failing break
	exitBreak = 1 // at least one failing break
	exitUsage = 2 // usage, git, load or type-checking error
)

func main() {
	os.Exit(run(os.Args[1:], os.Stdout, os.Stderr))
}

// modSrcFlag collects repeated -modsrc path=dir flags.
type modSrcFlag map[string]string

func (m modSrcFlag) String() string { return "" }

func (m modSrcFlag) Set(s string) error {
	p, d, ok := strings.Cut(s, "=")
	if !ok || p == "" || d == "" {
		return errors.New("want module/path=dir")
	}
	abs, err := filepath.Abs(d)
	if err != nil {
		return err
	}
	m[p] = abs
	return nil
}

// run is the command: it parses args, materialises the trees, checks them
// and writes the report to stdout. It returns the exit code.
func run(args []string, stdout, stderr io.Writer) int {
	fs := flag.NewFlagSet("apicompat", flag.ContinueOnError)
	fs.SetOutput(stderr)
	var (
		dir        string
		oldRef     = fs.String("old", "", "old git `ref` (default: highest vX.Y.Z tag reachable from HEAD)")
		newRef     = fs.String("new", "", "new git `ref` (default: the working tree)")
		platsFlag  = fs.String("platforms", "", "comma-separated GOOS/GOARCH `list` (default linux/amd64,linux/arm64,linux/386,darwin/arm64,windows/amd64)")
		allowPath  = fs.String("allow", "", "allowlist `file` (default <dir>/api-breaks.txt, optional)")
		acceptPath = fs.String("accept", "", "`file` of accepted new names (default <dir>/api-new.txt, optional)")
		onlyBreaks = fs.Bool("only-breaks", false, "do not list compatible additions")
		jsonOut    = fs.Bool("json", false, "write the report as JSON")
		verbose    = fs.Bool("v", false, "log where trees and dependencies come from to stderr")
		modSrc     = modSrcFlag{}
		oldPaths   pathMapFlag
		oldSubs    oldSubFlag
	)
	fs.StringVar(&dir, "dir", ".", "module `directory` to check")
	fs.StringVar(&dir, "C", ".", "same as -dir")
	fs.Var(modSrc, "modsrc", "`module=dir`: take a required module from this git repository (repeatable)")
	fs.Var(&oldPaths, "oldpath", "`old=new`: compare old-tree import path old (and paths below it) as new (repeatable)")
	fs.Var(&oldSubs, "oldsub", "`dir=ref`: build the old tree from ref's whole tree in folder dir, its module path mapped to <module>/dir (repeatable; replaces -old)")
	fs.Usage = func() {
		fmt.Fprintln(stderr, "usage: apicompat [-dir module] [-old ref | -oldsub dir=ref ...] [-new ref] [flags]")
		fs.PrintDefaults()
	}
	if err := fs.Parse(args); err != nil {
		return exitUsage
	}
	if fs.NArg() != 0 {
		fs.Usage()
		return exitUsage
	}
	fail := func(err error) int {
		fmt.Fprintln(stderr, "apicompat:", err)
		return exitUsage
	}
	logf := func(format string, args ...any) {
		if *verbose {
			fmt.Fprintf(stderr, "apicompat: "+format+"\n", args...)
		}
	}

	plats := defaultPlatforms
	if *platsFlag != "" {
		var err error
		if plats, err = parsePlatforms(*platsFlag); err != nil {
			return fail(err)
		}
	}
	dir, err := filepath.Abs(dir)
	if err != nil {
		return fail(err)
	}
	if !fileExists(filepath.Join(dir, "go.mod")) {
		return fail(fmt.Errorf("%s has no go.mod (want a module root)", dir))
	}
	top, prefix, err := gitTop(dir)
	if err != nil {
		return fail(fmt.Errorf("%s is not in a git work tree: %v", dir, err))
	}
	if len(oldSubs) > 0 && *oldRef != "" {
		return fail(errors.New("-old and -oldsub cannot be used together"))
	}
	if *oldRef == "" && len(oldSubs) == 0 {
		*oldRef, err = latestTag(dir)
		if err != nil {
			return fail(fmt.Errorf("no -old given: %v", err))
		}
	}

	res := &resolver{modSrc: map[string]string{}, log: logf}
	defer res.Close()
	if out, err := exec.Command("go", "env", "GOMODCACHE").Output(); err == nil {
		res.modCache = strings.TrimSpace(string(out))
	}
	// The module containing the current directory is a source for itself,
	// so `go run ./internal/apicompat -dir ../radui-go` inside radlib-go
	// resolves radui-go's radlib-go requirement offline.
	if cwd, err := os.Getwd(); err == nil {
		if root, ok := findModuleRoot(cwd); ok {
			if gm, err := parseGoMod(root); err == nil {
				res.modSrc[gm.Module] = root
			}
		}
	}
	for p, d := range modSrc {
		res.modSrc[p] = d
	}

	newDir, newLabel := dir, "working tree"
	if *newRef != "" {
		if newDir, err = res.archive(top, prefix, *newRef); err != nil {
			return fail(err)
		}
		newLabel = refLabel(top, *newRef)
	}
	newT, err := newTree(newLabel, newDir, res)
	if err != nil {
		return fail(fmt.Errorf("new tree %s: %v", newLabel, err))
	}
	var oldT *tree
	if len(oldSubs) > 0 {
		if oldT, err = assembleOld(res, top, newT.Root.Path, oldSubs, oldPaths); err != nil {
			return fail(fmt.Errorf("old tree: %v", err))
		}
	} else {
		oldDir, err := res.archive(top, prefix, *oldRef)
		if err != nil {
			return fail(err)
		}
		oldLabel := refLabel(top, *oldRef)
		if oldT, err = newTree(oldLabel, oldDir, res); err != nil {
			return fail(fmt.Errorf("old tree %s: %v", oldLabel, err))
		}
		oldT.pathMap = oldPaths
		for _, m := range oldPaths {
			logf("old tree: import path %s is compared as %s", m.Old, m.New)
		}
	}
	if oldT.Root.Path != newT.Root.Path {
		if majorBase(oldT.Root.Path) == majorBase(newT.Root.Path) {
			logf("module path changed: %s -> %s; packages are compared with the major-version suffix dropped", oldT.Root.Path, newT.Root.Path)
		} else {
			logf("module path changed: %s -> %s; packages are compared by path", oldT.Root.Path, newT.Root.Path)
		}
	}

	ap, mustExist := *allowPath, true
	if ap == "" {
		ap, mustExist = filepath.Join(dir, allowFile), false
	}
	allow, err := readAllowlist(ap, mustExist)
	if err != nil {
		return fail(err)
	}

	np, newMustExist := *acceptPath, true
	if np == "" {
		np, newMustExist = filepath.Join(dir, newFile), false
	}
	accept, err := readNewNames(np, newMustExist)
	if err != nil {
		return fail(err)
	}

	r, err := check(oldT, newT, plats, allow, accept)
	if err != nil {
		return fail(err)
	}
	if allow != nil {
		r.Allowlist = ap
	}
	if *onlyBreaks {
		r.hideCompatible()
	}
	if *jsonOut {
		enc := json.NewEncoder(stdout)
		enc.SetIndent("", "  ")
		if err := enc.Encode(r); err != nil {
			return fail(err)
		}
	} else {
		r.writeText(stdout)
	}
	if r.Failing+r.NewNames > 0 {
		return exitBreak
	}
	return exitOK
}

// refLabel returns "ref (abbreviated commit)".
func refLabel(top, ref string) string {
	if h, err := git(top, "rev-parse", "--short=12", ref+"^{commit}"); err == nil {
		return ref + " (" + h + ")"
	}
	return ref
}

// Report is the outcome of a check.
type Report struct {
	Module    string   `json:"module"`
	Old       string   `json:"old"`
	New       string   `json:"new"`
	Platforms []string `json:"platforms"`
	Allowlist string   `json:"allowlist,omitempty"`
	Changes   []Change `json:"changes"`
	// Unused lists API lines of the allowlist that matched no break.
	Unused []UnusedAllow `json:"unusedAllow,omitempty"`
	// Behaviour counts the behaviour-only allowlist lines, which the
	// checker records but cannot verify.
	Behaviour int `json:"behaviourLines"`

	// UnusedNew lists names of the accepted-names file that matched no
	// new name.
	UnusedNew []UnusedAllow `json:"unusedNew,omitempty"`
	// BlockMarked lists the new names that are outside the promise only
	// because the line heading their block is marked.
	BlockMarked []string `json:"blockMarked,omitempty"`

	Failing      int `json:"failing"`
	Allowed      int `json:"allowed"`
	Experimental int `json:"experimental"`
	Compatible   int `json:"compatible"`
	// NewNames counts the new unmarked names of Stable packages that are
	// not accepted; like Failing, more than none fails the check.
	NewNames  int `json:"newNames"`
	Accepted  int `json:"accepted"`
	Graduated int `json:"graduated"`
}

// UnusedAllow is an API line of the allowlist that matched no break.
type UnusedAllow struct {
	Line int    `json:"line"`
	Text string `json:"text"`
}

// check loads both trees on every platform (platforms in parallel), diffs
// them, and classifies each change against the allowlist, the accepted new
// names and the experimental markers.
func check(oldT, newT *tree, plats []platform, allow []*allowEntry, accept []*newEntry) (*Report, error) {
	for _, e := range allow {
		e.used = false
	}
	for _, e := range accept {
		e.used = false
	}
	type platResult struct {
		changes  []Change
		old, new map[string]*pkgAPI
		err      error
	}
	results := make([]platResult, len(plats))
	var wg sync.WaitGroup
	for i, p := range plats {
		wg.Add(1)
		go func(i int, p platform) {
			defer wg.Done()
			w := newWorld(p)
			r := &results[i]
			oldAPI, err := loadAPI(w, oldT)
			if err != nil {
				r.err = fmt.Errorf("old tree %s: %w", oldT.Label, err)
				return
			}
			newAPI, err := loadAPI(w, newT)
			if err != nil {
				r.err = fmt.Errorf("new tree %s: %w", newT.Label, err)
				return
			}
			r.old, r.new = oldAPI, newAPI
			r.changes = diffAPIs(p.String(), oldAPI, newAPI)
		}(i, p)
	}
	wg.Wait()

	rep := &Report{Module: majorBase(newT.Root.Path), Old: oldT.Label, New: newT.Label}
	var perPlat [][]Change
	old, new := newTreeNames(), newTreeNames()
	for i, r := range results {
		if r.err != nil {
			return nil, r.err
		}
		rep.Platforms = append(rep.Platforms, plats[i].String())
		perPlat = append(perPlat, r.changes)
		old.add(r.old)
		new.add(r.new)
	}
	rep.Changes = mergeChanges(perPlat, rep.Platforms)
	rep.Changes = append(rep.Changes, statusChanges(old, new, rep.Platforms)...)
	mod := majorBase(newT.Root.Path)
	for i := range rep.Changes {
		c := &rep.Changes[i]
		var e, hint *allowEntry
		if !c.Compatible {
			e, hint = matchAllow(allow, mod, c)
		}
		if hint != nil {
			c.BehaviourLine = hint.Line
		}
		// The old tree's marks count: they are the released promise. A
		// name or package marked only now still fails on its breaks; one
		// that lost its mark does not.
		var listed *newEntry
		if c.Compatible {
			if n := addedMarked(old, new, c); n != nil {
				listed = listedName(accept, relPackage(mod, c.Package), c.Ident)
				if n.block && listed == nil {
					rep.BlockMarked = append(rep.BlockMarked, relPackage(mod, c.Package)+": "+c.Ident)
				}
			}
		}
		switch {
		case listed != nil:
			c.Status, c.marked = StatusNew, true
			c.Message += fmt.Sprintf("; %s line %d lists it, but it is marked Experimental (by its comment or by the line heading its block), so it would not be promised", newFile, listed.Line)
		case c.Compatible && isNewName(old, new, c):
			// "-" stands for the names of a package that had no
			// promise to add to: a new or an Experimental one.
			whole := c.Kind == KindPackageAdded || old.experimental[c.Package]
			c.Status = StatusNew
			if accepts(accept, relPackage(mod, c.Package), c.Ident, whole) {
				c.Status = StatusAccepted
			}
		case c.Compatible:
			c.Status = StatusCompatible
		case e != nil:
			c.Status, c.Reason, c.Release, c.AllowLine = StatusAllowed, e.Reason, e.Version, e.Line
		case c.Kind != KindDemoted && (old.experimental[c.Package] || markedBefore(old, c)):
			c.Status = StatusExperimental
		default:
			c.Status = StatusBreak
		}
	}
	sortChanges(rep.Changes)
	for _, e := range allow {
		switch {
		case !e.API:
			rep.Behaviour++
		case !e.used:
			rep.Unused = append(rep.Unused, UnusedAllow{e.Line, e.Text})
		}
	}
	for _, e := range accept {
		if !e.used {
			rep.UnusedNew = append(rep.UnusedNew, UnusedAllow{e.Line, e.Package + ": " + e.Name})
		}
	}
	rep.count()
	return rep, nil
}

var statusOrder = map[string]int{StatusBreak: 0, StatusNew: 1, StatusAllowed: 2, StatusAccepted: 3, StatusExperimental: 4, StatusCompatible: 5}

// sortChanges orders changes by package, status (failing first),
// identifier, kind and message: the output is deterministic.
func sortChanges(cs []Change) {
	sort.SliceStable(cs, func(i, j int) bool {
		a, b := cs[i], cs[j]
		if a.Package != b.Package {
			return a.Package < b.Package
		}
		if statusOrder[a.Status] != statusOrder[b.Status] {
			return statusOrder[a.Status] < statusOrder[b.Status]
		}
		if a.Ident != b.Ident {
			return a.Ident < b.Ident
		}
		if a.Kind != b.Kind {
			return a.Kind < b.Kind
		}
		if a.Message != b.Message {
			return a.Message < b.Message
		}
		return strings.Join(a.Platforms, ",") < strings.Join(b.Platforms, ",")
	})
}

func (r *Report) count() {
	r.Failing, r.Allowed, r.Experimental, r.Compatible = 0, 0, 0, 0
	r.NewNames, r.Accepted, r.Graduated = 0, 0, 0
	for _, c := range r.Changes {
		if c.Kind == KindGraduated {
			r.Graduated++
			continue
		}
		switch c.Status {
		case StatusBreak:
			r.Failing++
		case StatusAllowed:
			r.Allowed++
		case StatusExperimental:
			r.Experimental++
		case StatusCompatible:
			r.Compatible++
		case StatusNew:
			r.NewNames++
		case StatusAccepted:
			r.Accepted++
		}
	}
}

func (r *Report) hideCompatible() {
	kept := r.Changes[:0]
	for _, c := range r.Changes {
		// Graduated names stay: they are now promised, maybe by a
		// mark lost by accident.
		if c.Kind == KindGraduated || c.Status != StatusCompatible && c.Status != StatusAccepted {
			kept = append(kept, c)
		}
	}
	r.Changes = kept
}

// writeText writes the human-readable report, grouped by package.
func (r *Report) writeText(w io.Writer) {
	fmt.Fprintf(w, "module:    %s\nold:       %s\nnew:       %s\nplatforms: %s\n",
		r.Module, r.Old, r.New, strings.Join(r.Platforms, " "))
	if r.Allowlist != "" {
		fmt.Fprintf(w, "allowlist: %s\n", r.Allowlist)
	}
	all := strings.Join(r.Platforms, ",")
	label := map[string]string{
		StatusBreak: "BREAK", StatusAllowed: "allowed", StatusExperimental: "experimental (not failing)", StatusCompatible: "compatible",
		StatusNew: "NEW, not accepted", StatusAccepted: "accepted",
	}
	pkg := ""
	for _, c := range r.Changes {
		if c.Package != pkg {
			pkg = c.Package
			fmt.Fprintf(w, "\n%s\n", pkg)
		}
		fmt.Fprintf(w, "  %-26s %s %s: %s", label[c.Status], c.Ident, c.Kind, c.Message)
		if strings.Join(c.Platforms, ",") != all {
			fmt.Fprintf(w, " [only %s]", strings.Join(c.Platforms, " "))
		}
		if c.Status == StatusAllowed {
			fmt.Fprintf(w, " (allowed for %s by line %d: %s)", c.Release, c.AllowLine, c.Reason)
		}
		if c.BehaviourLine > 0 {
			fmt.Fprintf(w, " (allowlist line %d names it but reads as behaviour-only; word its CHANGE as an API change to allow this)", c.BehaviourLine)
		}
		fmt.Fprintln(w)
	}
	if len(r.Unused) > 0 {
		fmt.Fprintln(w)
		for _, u := range r.Unused {
			fmt.Fprintf(w, "warning: allowlist line %d is an API line but matches no break: %s\n", u.Line, u.Text)
		}
	}
	if len(r.BlockMarked) > 0 {
		fmt.Fprintln(w)
		for _, n := range r.BlockMarked {
			fmt.Fprintf(w, "note: new and Experimental only by the mark heading its block: %s\n", n)
		}
	}
	r.writeNewNames(w)
	fmt.Fprintf(w, "\nsummary: %d failing, %d allowed, %d experimental (not failing), %d compatible",
		r.Failing, r.Allowed, r.Experimental, r.Compatible)
	if r.NewNames+r.Accepted+r.Graduated > 0 {
		fmt.Fprintf(w, "; new unmarked names: %d not accepted, %d accepted; %d graduated", r.NewNames, r.Accepted, r.Graduated)
	}
	if r.Allowlist != "" {
		fmt.Fprintf(w, "; allowlist: %d behaviour-only lines (not checked), %d unused API lines", r.Behaviour, len(r.Unused))
	}
	fmt.Fprintln(w)
}

// writeNewNames ends the report with the warnings about the accepted names
// and, when new names are not accepted, the lines that would accept them.
func (r *Report) writeNewNames(w io.Writer) {
	if len(r.UnusedNew) > 0 {
		fmt.Fprintln(w)
		for _, u := range r.UnusedNew {
			fmt.Fprintf(w, "warning: %s line %d matches no new name: %s\n", newFile, u.Line, u.Text)
		}
	}
	var pkgs []string
	names := map[string][]string{}
	for _, c := range r.Changes {
		if c.Status != StatusNew || c.marked {
			continue
		}
		p := relPackage(r.Module, c.Package)
		if names[p] == nil {
			pkgs = append(pkgs, p)
		}
		names[p] = append(names[p], c.Ident)
	}
	if len(pkgs) == 0 {
		return
	}
	fmt.Fprintf(w, "\nNew names in Stable packages have no \"Experimental:\" mark. Mark them, or\npromise them by adding to %s:\n", newFile)
	for _, p := range pkgs {
		fmt.Fprintf(w, "%s: %s\n", p, strings.Join(names[p], ", "))
	}
}
