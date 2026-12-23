package editorconfig

import (
	"errors"
	"fmt"
	"io"
	"io/fs"
	"os"
	"path"
	"path/filepath"
	"strconv"
	"strings"
)

// FileName is the name of the files Find looks for.
const FileName = ".editorconfig"

// DefaultMaxFileSize is the largest .editorconfig file read, in bytes,
// when Options.MaxFileSize is zero. Real files are a few KiB; the limit
// bounds the work a hostile file in a cloned repository can cause.
const DefaultMaxFileSize = 256 << 10

// ErrTooLarge means an .editorconfig file is larger than the
// Options.MaxFileSize limit. The error Find returns names the file.
var ErrTooLarge = errors.New("editorconfig: file too large")

// Options configures Find and FindFS. A nil *Options means all
// defaults.
type Options struct {
	// FileName is the name of the files to read in each directory.
	// Empty means FileName (".editorconfig").
	FileName string

	// MaxFileSize is the largest file read, in bytes; a larger file
	// makes Find fail with ErrTooLarge. Zero or negative means
	// DefaultMaxFileSize.
	MaxFileSize int64
}

func (o *Options) fileName() string {
	if o != nil && o.FileName != "" {
		return o.FileName
	}
	return FileName
}

func (o *Options) maxFileSize() int64 {
	if o != nil && o.MaxFileSize > 0 {
		return o.MaxFileSize
	}
	return DefaultMaxFileSize
}

// Properties are the EditorConfig properties that apply to a file, as
// the EditorConfig cores report them: names in lower case; the values
// of indent_style, indent_size, end_of_line, charset,
// insert_final_newline and trim_trailing_whitespace in lower case;
// other values as written. A value of "unset" is kept as "unset",
// which means the property is not set (Settings treats it so).
//
// After merging, the cores' defaults are applied: indent_style = tab
// with no indent_size gives indent_size = tab; a numeric indent_size
// with no tab_width gives tab_width the same value; indent_size = tab
// with a tab_width gives indent_size that value.
//
// Unknown properties are kept, so editors can read their own
// (Properties["max_line_length"], Properties["spelling_language"]).
type Properties map[string]string

// lowercased lists the properties whose values the cores lower-case.
var lowercased = []string{"end_of_line", "indent_style", "indent_size",
	"insert_final_newline", "trim_trailing_whitespace", "charset"}

func (p Properties) applyDefaults() {
	for _, k := range lowercased {
		if v, ok := p[k]; ok {
			p[k] = strings.ToLower(v)
		}
	}
	if p["indent_style"] == "tab" {
		if _, ok := p["indent_size"]; !ok {
			p["indent_size"] = "tab"
		}
	}
	size, hasSize := p["indent_size"]
	width, hasWidth := p["tab_width"]
	if hasSize && !hasWidth && size != "tab" {
		p["tab_width"] = size
	}
	if hasSize && hasWidth && size == "tab" {
		p["indent_size"] = width
	}
}

// configFile is one .editorconfig file found on the way up: its parsed
// form and the target's path relative to its directory.
type configFile struct {
	f   *file
	rel string
}

// resolve merges the files, nearest first, stopping after a root file.
func resolve(files []configFile) Properties {
	n := len(files)
	for i, c := range files {
		if c.f.root {
			n = i + 1
			break
		}
	}
	props := Properties{}
	for i := n - 1; i >= 0; i-- {
		files[i].f.apply(props, files[i].rel)
	}
	props.applyDefaults()
	return props
}

// readLimited reads all of r, failing with ErrTooLarge past max bytes.
func readLimited(r io.Reader, max int64, name string) ([]byte, error) {
	data, err := io.ReadAll(io.LimitReader(r, max+1))
	if err != nil {
		return nil, fmt.Errorf("editorconfig: %s: %w", name, err)
	}
	if int64(len(data)) > max {
		return nil, fmt.Errorf("editorconfig: %s: %w (over %d bytes)", name, ErrTooLarge, max)
	}
	return data, nil
}

// missing reports whether err means "no file here": the file or a
// directory does not exist, is not readable, or is a directory.
func missing(err error) bool {
	return errors.Is(err, fs.ErrNotExist) || errors.Is(err, fs.ErrPermission)
}

// Find returns the EditorConfig properties for the file at path, which
// need not exist (an editor may ask before saving a new file). A
// relative path is made absolute with the current directory.
//
// Find reads the .editorconfig file (Options.FileName) of the file's
// directory and of each parent directory up to the file system root,
// stopping after a file whose preamble says root = true. Nearer files
// override farther ones, and in one file later sections override
// earlier ones. Missing and unreadable files are skipped. It returns
// an empty map when no property applies.
//
// Sections are matched against the path as given (made absolute and
// cleaned, with filepath.ToSlash), case-sensitively on every system,
// and symbolic links are not resolved. Errors wrap ErrTooLarge or the
// read error, and name the file.
func Find(path string, opt *Options) (Properties, error) {
	abs, err := filepath.Abs(path)
	if err != nil {
		return nil, fmt.Errorf("editorconfig: %w", err)
	}
	name := opt.fileName()
	max := opt.maxFileSize()
	var files []configFile
	dir := filepath.Dir(abs)
	for {
		cfg := filepath.Join(dir, name)
		data, err := readOSFile(cfg, max)
		if err != nil {
			if !missing(err) {
				return nil, err
			}
		} else {
			rel := strings.TrimPrefix(abs, dir)
			rel = strings.TrimPrefix(filepath.ToSlash(rel), "/")
			f := parse(data)
			files = append(files, configFile{f, rel})
			if f.root {
				break
			}
		}
		parent := filepath.Dir(dir)
		if parent == dir {
			break
		}
		dir = parent
	}
	return resolve(files), nil
}

func readOSFile(name string, max int64) ([]byte, error) {
	f, err := os.Open(name)
	if err != nil {
		return nil, err
	}
	defer f.Close()
	if st, err := f.Stat(); err == nil && st.IsDir() {
		return nil, fs.ErrNotExist
	}
	return readLimited(f, max, name)
}

// FindFS is Find for a file of fsys. name is a slash-separated path
// valid for fs.ValidPath ("src/main.go"); the file need not exist.
// Directories are searched from name's directory up to the root of
// fsys, which counts as the file system root.
//
// In fsys, sections are matched against paths relative to each
// .editorconfig file's directory, so the result does not depend on
// where fsys lies on disk.
func FindFS(fsys fs.FS, name string, opt *Options) (Properties, error) {
	if !fs.ValidPath(name) || name == "." {
		return nil, fmt.Errorf("editorconfig: invalid path %q: %w", name, fs.ErrInvalid)
	}
	fname := opt.fileName()
	max := opt.maxFileSize()
	var files []configFile
	dir := path.Dir(name)
	for {
		cfg := path.Join(dir, fname)
		data, err := readFSFile(fsys, cfg, max)
		if err != nil {
			if !missing(err) {
				return nil, err
			}
		} else {
			rel := name
			if dir != "." {
				rel = name[len(dir)+1:]
			}
			f := parse(data)
			files = append(files, configFile{f, rel})
			if f.root {
				break
			}
		}
		if dir == "." {
			break
		}
		dir = path.Dir(dir)
	}
	return resolve(files), nil
}

func readFSFile(fsys fs.FS, name string, max int64) ([]byte, error) {
	f, err := fsys.Open(name)
	if err != nil {
		return nil, err
	}
	defer f.Close()
	if st, err := f.Stat(); err == nil && st.IsDir() {
		return nil, fs.ErrNotExist
	}
	return readLimited(f, max, name)
}

// Bool is a boolean property that may be unset.
type Bool int8

// Values of a Bool.
const (
	Unset Bool = iota // not set, set to "unset", or not "true" or "false"
	True
	False
)

// String returns "unset", "true" or "false".
func (b Bool) String() string {
	switch b {
	case True:
		return "true"
	case False:
		return "false"
	}
	return "unset"
}

// maxNumber is the largest indent_size, tab_width or max_line_length
// Settings accepts; larger values are treated as not set, so a hostile
// file cannot make an editor insert billions of spaces.
const maxNumber = 1 << 16

// Settings are the typed form of the properties the EditorConfig spec
// defines. A property that is not set, is "unset", or has a value the
// spec does not allow, has the zero value. Values are compared without
// regard to case.
type Settings struct {
	// IndentStyle is "tab" or "space"; empty when not set.
	IndentStyle string

	// IndentSize is the width of one indentation level, in columns.
	// For indent_size = tab it is TabWidth. Zero means not set: with
	// IndentStyle "tab" that means one tab per level, at the editor's
	// own tab width.
	IndentSize int

	// TabWidth is the width of a tab character, in columns; zero means
	// not set.
	TabWidth int

	// EndOfLine is "lf", "crlf" or "cr"; empty when not set.
	EndOfLine string

	// Charset is "latin1", "utf-8", "utf-8-bom", "utf-16be" or
	// "utf-16le"; empty when not set.
	Charset string

	// TrimTrailingWhitespace says whether to remove white space at the
	// ends of lines.
	TrimTrailingWhitespace Bool

	// InsertFinalNewline says whether the file should end with a
	// newline.
	InsertFinalNewline Bool

	// MaxLineLength is the line length, in columns, at which to wrap
	// or mark lines; zero means not set or "off". It is not in the
	// core spec but widely supported.
	MaxLineLength int
}

// Settings returns the typed values of the properties the spec defines.
// Numbers above 65536 are treated as not set.
func (p Properties) Settings() Settings {
	get := func(k string) string { return strings.ToLower(p[k]) }
	num := func(k string) int {
		n, err := strconv.Atoi(p[k])
		if err != nil || n <= 0 || n > maxNumber {
			return 0
		}
		return n
	}
	oneOf := func(k string, allowed ...string) string {
		v := get(k)
		for _, a := range allowed {
			if v == a {
				return v
			}
		}
		return ""
	}
	boolean := func(k string) Bool {
		switch get(k) {
		case "true":
			return True
		case "false":
			return False
		}
		return Unset
	}
	s := Settings{
		IndentStyle:            oneOf("indent_style", "tab", "space"),
		IndentSize:             num("indent_size"),
		TabWidth:               num("tab_width"),
		EndOfLine:              oneOf("end_of_line", "lf", "crlf", "cr"),
		Charset:                oneOf("charset", "latin1", "utf-8", "utf-8-bom", "utf-16be", "utf-16le"),
		TrimTrailingWhitespace: boolean("trim_trailing_whitespace"),
		InsertFinalNewline:     boolean("insert_final_newline"),
		MaxLineLength:          num("max_line_length"),
	}
	if get("indent_size") == "tab" {
		s.IndentSize = s.TabWidth
	}
	return s
}
