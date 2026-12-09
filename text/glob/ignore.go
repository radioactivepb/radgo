package glob

import "io/fs"

// Default limits for ignore files, which are untrusted input (a cloned
// repository, an archive). Each can be changed with the IgnoreOptions
// field of the same name, where zero means the default.
const (
	// DefaultMaxIgnoreFileSize is the largest ignore file AddFile,
	// LoadIgnore and WalkDir accept, in bytes (1 MiB).
	DefaultMaxIgnoreFileSize = 1 << 20

	// DefaultMaxRules is the most rules one Ignore holds, over all its
	// files and lines.
	DefaultMaxRules = 65536

	// DefaultMaxIgnoreFiles is the most per-directory ignore files
	// LoadIgnore reads, and WalkDir reads in one walk.
	DefaultMaxIgnoreFiles = 4096
)

// IgnoreOptions configures an Ignore. The zero value (or a nil
// *IgnoreOptions) gives git's behaviour with core.ignorecase=false and
// the default limits.
type IgnoreOptions struct {
	// IgnoreCase matches rules without regard to case, like git's
	// core.ignorecase (which git sets on macOS and Windows clones). It
	// uses Unicode simple case folding; git folds ASCII letters only, so
	// the two differ for non-ASCII letters. False means exact matching on
	// every platform.
	IgnoreCase bool

	// FileName is the per-directory ignore file that LoadIgnore and
	// WalkDir read. Empty means ".gitignore".
	FileName string

	// WalkGitDir makes WalkDir and LoadIgnore enter directories named
	// ".git". False means they skip them, as git does; Match and Check
	// never treat ".git" specially.
	WalkGitDir bool

	// MaxFileSize bounds each ignore file, in bytes. Zero means
	// DefaultMaxIgnoreFileSize.
	MaxFileSize int64

	// MaxRules bounds the total number of rules. Zero means
	// DefaultMaxRules.
	MaxRules int

	// MaxFiles bounds the number of ignore files read by one LoadIgnore
	// or WalkDir call. Zero means DefaultMaxIgnoreFiles.
	MaxFiles int

	// MaxPatternLength bounds each rule, in UTF-8 bytes after the line
	// is trimmed. Zero means DefaultMaxPatternLength.
	MaxPatternLength int
}

// Rule is one parsed gitignore line.
type Rule struct {
	Pattern  string // the line with trailing unescaped spaces removed
	Source   string // the source name given to AddFile; "" from AddLines
	Line     int    // 1-based line number in Source (or index in AddLines)
	Dir      string // directory the rule belongs to, "" for the root
	Negate   bool   // the line began with '!'
	DirOnly  bool   // the line ended with '/': matches directories only
	Anchored bool   // the line had a '/' before its end: relative to Dir
}

// Result is the outcome of Check, like the output of
// git check-ignore --verbose --non-matching.
type Result struct {
	// Ignored reports whether the path is excluded.
	Ignored bool

	// Matched reports whether a rule decided the result; Rule is that
	// rule (the last matching one, by precedence). A negated Rule with
	// Ignored false means the path was re-included.
	Matched bool
	Rule    Rule

	// ExcludedDir is the nearest ancestor directory of the path that is
	// itself excluded, or "". When it is set, Ignored is true whatever
	// rules match the path itself, because git does not re-include a
	// path whose parent directory is excluded; Rule is then the rule
	// that excluded ExcludedDir.
	ExcludedDir string
}

// Ignore is a set of gitignore rules from one or more files, matched with
// the semantics of gitignore(5) and git's wildmatch:
//
//   - blank lines and lines starting with '#' are skipped; "\#" and "\!"
//     start a pattern with a literal '#' or '!'
//   - trailing spaces are removed unless escaped ("\ "); tabs are kept;
//     a trailing "\r" (CRLF files) and a leading UTF-8 BOM are removed
//   - '!' negates: a later match re-includes the path, unless one of its
//     parent directories is excluded
//   - a trailing '/' matches directories only (and so everything below)
//   - a '/' at the start or in the middle anchors the pattern to the
//     rule's directory; otherwise it matches the name at any depth below
//     that directory
//   - "**/x", "x/**" and "x/**/y" match across directories; other "**"
//     are ordinary '*'; "a/**" does not match "a" itself
//   - braces are literal; '*', '?', '[...]' and '\' are as in Pattern
//   - a malformed pattern (unclosed '[', trailing '\', unknown class
//     name) never matches, as in git, and is not an error
//
// Precedence follows git: rules of a deeper directory beat rules of a
// shallower one, and within one directory the rule added last wins. To
// mirror git's sources, add core.excludesFile, then
// $GIT_DIR/info/exclude, then the root .gitignore, all with dir "".
//
// Use NewIgnore or LoadIgnore. The Add methods must not run concurrently
// with each other or with any other method; once building is done,
// Match, Check, Rules and WalkDir are safe for concurrent use.
type Ignore struct {
	opt IgnoreOptions
}

// NewIgnore returns an empty Ignore (which ignores nothing) with the
// given options; nil means defaults. It does not retain opt.
func NewIgnore(opt *IgnoreOptions) *Ignore {
	ig := &Ignore{}
	if opt != nil {
		ig.opt = *opt
	}
	return ig
}

// LoadIgnore reads the per-directory ignore file (IgnoreOptions.FileName)
// of every directory of fsys that is not itself ignored, as git does when
// it lists untracked files, and returns the resulting Ignore. Ignore
// files are read with fs.ReadFile; a missing file is not an error.
//
// It returns an error wrapping ErrTooLarge past MaxFileSize, MaxRules or
// MaxFiles, and the first error from reading fsys other than
// fs.ErrNotExist for an ignore file.
func LoadIgnore(fsys fs.FS, opt *IgnoreOptions) (*Ignore, error) {
	return nil, errUnimplemented
}

// AddFile parses data as the contents of the ignore file in directory dir
// (a slash path relative to the root, "" or "." for the root) and adds
// its rules after those already present. Source names the file in each
// Rule (for example "sub/.gitignore"). AddFile does not retain data.
//
// It returns an error wrapping ErrTooLarge when data is longer than
// MaxFileSize, a line is longer than MaxPatternLength or the rules would
// exceed MaxRules; no rules are added then. It returns an error wrapping
// fs.ErrInvalid when dir is not a valid fs.FS path.
func (ig *Ignore) AddFile(dir, source string, data []byte) error {
	return errUnimplemented
}

// AddLines adds each line as a rule of directory dir, as if it were a
// line of that directory's ignore file. It returns the errors of AddFile.
func (ig *Ignore) AddLines(dir string, lines ...string) error {
	return errUnimplemented
}

// Match reports whether path is ignored. Path is a slash-separated path
// relative to the root, as fs.FS names it; isDir says whether it names a
// directory (rules ending in '/' need it). Every ancestor directory of
// path is checked too, so a path below an excluded directory is ignored.
// A path that is not a valid fs.FS path, and ".", is never ignored.
//
// Cost: for each ancestor and the path itself, the applicable rules are
// tried from the highest precedence down until one matches, each in time
// linear in the rule's size times the name's length.
func (ig *Ignore) Match(path string, isDir bool) bool {
	panic("unimplemented")
}

// Check is Match with the deciding rule, for diagnostics and for
// comparing with git check-ignore -v.
func (ig *Ignore) Check(path string, isDir bool) Result {
	panic("unimplemented")
}

// Rules returns a copy of the rules in precedence order, lowest first.
func (ig *Ignore) Rules() []Rule {
	panic("unimplemented")
}

// WalkDir walks fsys from root as fs.WalkDir does, but does not call fn
// for ignored paths and does not enter ignored directories. Before
// visiting a directory's entries it reads that directory's ignore file
// (IgnoreOptions.FileName), and before starting it reads those of root's
// ancestors, so the rules in effect are git's for every path. The new
// rules apply to this walk only: ig is not modified, and may be nil for
// no initial rules and default options. Directories named ".git" are skipped unless
// WalkGitDir is set.
//
// Errors reading ignore files (other than fs.ErrNotExist) and limit
// errors wrapping ErrTooLarge are passed to fn with the directory's path,
// as fs.WalkDir passes directory read errors; fn decides whether to stop.
func (ig *Ignore) WalkDir(fsys fs.FS, root string, fn fs.WalkDirFunc) error {
	return errUnimplemented
}
