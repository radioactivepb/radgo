// Command vimoracle checks section globs against the EditorConfig core
// that ships with Vim (pack/dist/opt/editorconfig, a port of
// editorconfig-core-py that passes the EditorConfig core tests) and
// writes ../vim-oracle.json, read by TestVimOracle. Run it from
// text/editorconfig:
//
//	go run ./testdata/vimoracle > testdata/vim-oracle.json
//
// It needs vim on PATH with that package installed. Patterns are random
// sequences of glob tokens chosen to avoid the places where this
// package deliberately differs from the cores (backslashes, special
// characters inside brackets, a lone '[' or ']', '+' before a number,
// which Vim reads as 0); names are random instances of each pattern
// plus random strings. TestVimOracle lets "[!a]" match '/' as Vim does.
package main

import (
	"encoding/json"
	"fmt"
	"math/rand"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
)

const script = `set rtp+=%s
let s:dir = $ECDIR . '/'
let s:pats = readfile($ECPATS)
let s:names = readfile($ECNAMES)
let s:out = []
for p in s:pats
  let g = substitute(p, '\v\\([#;])', '\1', 'g')
  if stridx(g, '/') != -1
    if g[0] ==# '/'
      let g = g[1:]
    endif
    let path = s:dir
  else
    let path = s:dir[:-2]
    let g = '**/' . g
  endif
  let row = ''
  for n in s:names
    try
      let row .= editorconfig_core#fnmatch#fnmatch(s:dir . n, path, g) ? '1' : '0'
    catch
      let row .= 'E'
    endtry
  endfor
  call add(s:out, row)
endfor
call writefile(s:out, $ECOUT)
qa!
`

// token is a glob piece and a function giving a string it matches.
type token struct {
	glob string
	inst []string
}

var tokens = []token{
	{"a", []string{"a"}}, {"b", []string{"b"}}, {"c", []string{"c"}},
	{".", []string{"."}}, {"/", []string{"/"}},
	{"*", []string{"", "a", "bc", "a.b"}},
	{"**", []string{"", "a", "a/b", "/", "c/"}},
	{"?", []string{"a", "."}},
	{"[ab]", []string{"a", "b"}}, {"[!a]", []string{"b", "c", "/"}},
	{"[a-c]", []string{"b", "c"}}, {"[^b]", []string{"a"}},
	{"{a,b}", []string{"a", "b"}}, {"{,a}", []string{"", "a"}},
	{"{a,b*}", []string{"a", "b", "bc"}}, {"{a,{b,c}}", []string{"a", "c"}},
	{"{1..3}", []string{"1", "2", "3", "4", "03", "0"}},
	{"{-1..2}", []string{"-1", "0", "-0", "2", "3"}},
	{"{a}", []string{"{a}", "a"}},
	{"/**/", []string{"/", "/a/", "/a/b/"}},
	{"{", []string{"{"}}, {"}", []string{"}"}}, {",", []string{","}},
}

// sample keeps one in this many non-matching names.
var sample = 40

func main() {
	if os.Getenv("VIMORACLE_ALL") != "" {
		sample = 1
	}
	vimrt := "/usr/share/vim/vim91/pack/dist/opt/editorconfig"
	if len(os.Args) > 1 {
		vimrt = os.Args[1]
	}
	r := rand.New(rand.NewSource(480))
	var pats, names []string
	seen := map[string]bool{}
	addName := func(n string) {
		if n != "" && !strings.HasPrefix(n, "/") && !strings.Contains(n, "//") && !seen[n] {
			seen[n] = true
			names = append(names, n)
		}
	}
	for len(pats) < 300 {
		k := 1 + r.Intn(5)
		var g strings.Builder
		var parts [][]string
		lone, numeric := false, false
		for i := 0; i < k; i++ {
			t := tokens[r.Intn(len(tokens))]
			g.WriteString(t.glob)
			parts = append(parts, t.inst)
			lone = lone || t.glob == "{" || t.glob == "}"
			numeric = numeric || strings.Contains(t.glob, "..")
		}
		if lone && numeric {
			// Vim finds "{num1..num2}" anywhere in a brace's content
			// ("{a{1..3}" is a range there, literal in core-py and
			// here): a Vim quirk, left out.
			continue
		}
		pats = append(pats, g.String())
		for j := 0; j < 2; j++ {
			var n strings.Builder
			if r.Intn(3) == 0 {
				n.WriteString([]string{"d/", "a/", "d/e/"}[r.Intn(3)])
			}
			for _, p := range parts {
				n.WriteString(p[r.Intn(len(p))])
			}
			addName(n.String())
		}
	}
	for len(names) < 700 {
		n := make([]byte, 1+r.Intn(6))
		for i := range n {
			n[i] = "abc./{}1-,"[r.Intn(10)]
		}
		addName(string(n))
	}
	tmp, err := os.MkdirTemp("", "vimoracle")
	check(err)
	defer os.RemoveAll(tmp)
	write := func(name, data string) string {
		p := filepath.Join(tmp, name)
		check(os.WriteFile(p, []byte(data), 0o600))
		return p
	}
	sc := write("t.vim", fmt.Sprintf(script, vimrt))
	out := filepath.Join(tmp, "out.txt")
	cmd := exec.Command("vim", "-u", "NONE", "-N", "-es", "-S", sc)
	cmd.Env = append(os.Environ(),
		"ECDIR=/ecoracle480",
		"ECPATS="+write("p.txt", strings.Join(pats, "\n")+"\n"),
		"ECNAMES="+write("n.txt", strings.Join(names, "\n")+"\n"),
		"ECOUT="+out)
	check(cmd.Run())
	data, err := os.ReadFile(out)
	check(err)
	rows := strings.Split(strings.TrimSuffix(string(data), "\n"), "\n")
	if len(rows) != len(pats) {
		check(fmt.Errorf("vim wrote %d rows for %d patterns", len(rows), len(pats)))
	}
	ver, err := exec.Command("vim", "--version").Output()
	check(err)
	type pattern struct {
		Glob    string   `json:"glob"`
		Match   []string `json:"match"`
		NoMatch []string `json:"nomatch"`
	}
	res := struct {
		Vim      string    `json:"vim"`
		Patterns []pattern `json:"patterns"`
	}{Vim: strings.SplitN(string(ver), "\n", 2)[0]}
	for i, p := range pats {
		pt := pattern{Glob: p, Match: []string{}, NoMatch: []string{}}
		for j, c := range rows[i] {
			switch c {
			case '1':
				pt.Match = append(pt.Match, names[j])
			case '0':
				// Keep the negatives that resemble the pattern.
				if r.Intn(sample) == 0 {
					pt.NoMatch = append(pt.NoMatch, names[j])
				}
			}
		}
		res.Patterns = append(res.Patterns, pt)
	}
	// One pattern per line keeps diffs readable.
	vim, err := json.Marshal(res.Vim)
	check(err)
	fmt.Printf("{\"vim\": %s, \"patterns\": [\n", vim)
	for i, p := range res.Patterns {
		b, err := json.Marshal(p)
		check(err)
		sep := ","
		if i == len(res.Patterns)-1 {
			sep = ""
		}
		fmt.Printf("%s%s\n", b, sep)
	}
	fmt.Println("]}")
}

func check(err error) {
	if err != nil {
		fmt.Fprintln(os.Stderr, "vimoracle:", err)
		os.Exit(1)
	}
}
