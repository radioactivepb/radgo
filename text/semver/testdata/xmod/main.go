// Command xmod records what golang.org/x/mod/semver answers for the
// versions in corpus.txt (one per line, our own list), for text/semver's
// GoModule dialect test (xmod_test.go). It is a separate module so that
// text/semver itself has no dependency.
//
// Regenerate with: cd testdata/xmod && go run . > ../xmod.json
package main

import (
	"bufio"
	"encoding/json"
	"os"

	"golang.org/x/mod/semver"
)

type result struct {
	In        string `json:"in"`
	Valid     bool   `json:"valid"`
	Canonical string `json:"canonical"`
	Major     string `json:"major"`
	Prerel    string `json:"prerelease"`
	Build     string `json:"build"`
}

func main() {
	f, err := os.Open("corpus.txt")
	if err != nil {
		panic(err)
	}
	var vs []string
	sc := bufio.NewScanner(f)
	for sc.Scan() {
		vs = append(vs, sc.Text())
	}
	var out struct {
		Module  string   `json:"module"`
		Results []result `json:"results"`
		Compare [][3]any `json:"compare"`
	}
	out.Module = "golang.org/x/mod v0.22.0"
	for _, v := range vs {
		out.Results = append(out.Results, result{v, semver.IsValid(v), semver.Canonical(v), semver.Major(v), semver.Prerelease(v), semver.Build(v)})
	}
	for _, a := range vs {
		for _, b := range vs {
			if semver.IsValid(a) && semver.IsValid(b) {
				out.Compare = append(out.Compare, [3]any{a, b, semver.Compare(a, b)})
			}
		}
	}
	enc := json.NewEncoder(os.Stdout)
	if err := enc.Encode(out); err != nil {
		panic(err)
	}
}
