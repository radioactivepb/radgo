// Package psl answers Public Suffix List questions: the public suffix
// ("effective TLD") of a domain and its registrable domain (eTLD+1), as
// used for cookie scoping and same-site checks.
//
// The list is embedded (see data/) and parsed on first use. To update it:
//
//	curl -s https://raw.githubusercontent.com/publicsuffix/list/main/public_suffix_list.dat | gzip -9 > data/public_suffix_list.dat.gz
//
// Domains may be
// given in Unicode or ASCII (Punycode) form; results keep the form of the
// input, lowercased.
//
// # Quick start
//
//	suffix, icann, _ := psl.PublicSuffix("www.example.co.uk") // "co.uk", true
//	site, _ := psl.RegistrableDomain("www.example.co.uk")     // "example.co.uk"
//
// # Status
//
// Stable: inside the v2 compatibility promise (API.md, "Stability and
// experimental packages").
package psl

import (
	"bufio"
	"bytes"
	"compress/gzip"
	_ "embed"
	"errors"
	"strings"
	"sync"

	"git.radon.win/radon/radlib-go/v2/net/idna"
)

//go:embed data/public_suffix_list.dat.gz
var listGz []byte

type rule struct {
	exception bool
	icann     bool
}

var (
	once  sync.Once
	rules map[string]rule // ASCII rule text ("*.ck", "www.ck" for "!www.ck")
	// maxRuleLabels is the label count of the longest rule. No rule can
	// match more trailing labels than this, so a lookup costs the same
	// however many labels the domain has.
	maxRuleLabels int
)

func load() {
	once.Do(func() {
		z, err := gzip.NewReader(bytes.NewReader(listGz))
		if err != nil {
			panic("psl: corrupt embedded list")
		}
		rules = make(map[string]rule, 10000)
		sc := bufio.NewScanner(z)
		icann := true
		for sc.Scan() {
			line := strings.TrimSpace(sc.Text())
			switch {
			case strings.Contains(line, "===BEGIN PRIVATE DOMAINS==="):
				icann = false
				continue
			case line == "" || strings.HasPrefix(line, "//"):
				continue
			}
			if i := strings.IndexAny(line, " \t"); i >= 0 {
				line = line[:i]
			}
			r := rule{icann: icann}
			if strings.HasPrefix(line, "!") {
				r.exception = true
				line = line[1:]
			}
			rules[toASCII(line)] = r
			maxRuleLabels = max(maxRuleLabels, strings.Count(line, ".")+1)
		}
	})
}

func toASCII(name string) string {
	labels := strings.Split(strings.ToLower(name), ".")
	for i, l := range labels {
		if l == "*" || isASCII(l) {
			continue
		}
		if a, err := idna.WHATWG.ToASCII(l); err == nil {
			labels[i] = a
		}
	}
	return strings.Join(labels, ".")
}

func isASCII(s string) bool {
	for i := 0; i < len(s); i++ {
		if s[i] >= 0x80 {
			return false
		}
	}
	return true
}

// suffixLabels returns how many trailing labels of the ASCII domain
// labels form the public suffix, and whether the rule is in the ICANN
// section.
func suffixLabels(labels []string) (int, bool) {
	load()
	best, icann, found := 1, false, false
	for i := len(labels) - 1; i >= 0 && len(labels)-i <= maxRuleLabels; i-- {
		n := len(labels) - i
		name := strings.Join(labels[i:], ".")
		if r, ok := rules[name]; ok {
			if r.exception {
				return n - 1, r.icann
			}
			if n > best || !found {
				best, icann, found = n, r.icann, true
			}
		}
		wild := "*"
		if i+1 < len(labels) {
			wild = "*." + strings.Join(labels[i+1:], ".")
		}
		if r, ok := rules[wild]; ok && !r.exception {
			if n > best || !found {
				best, icann, found = n, r.icann, true
			}
		}
	}
	return best, icann
}

// ErrInvalid is returned for domains that are empty, start with a dot or
// contain an empty label.
var ErrInvalid = errors.New("psl: invalid domain")

func split(domain string) (orig, ascii []string, err error) {
	if domain == "" || strings.HasPrefix(domain, ".") || strings.Contains(domain, "..") {
		return nil, nil, ErrInvalid
	}
	domain = strings.TrimSuffix(domain, ".")
	orig = strings.Split(strings.ToLower(domain), ".")
	ascii = strings.Split(toASCII(domain), ".")
	if len(orig) != len(ascii) {
		return nil, nil, ErrInvalid
	}
	return orig, ascii, nil
}

// PublicSuffix returns the public suffix of domain and whether it comes
// from the ICANN section of the list (false for private suffixes such as
// "github.io" and for the implicit "*" rule).
func PublicSuffix(domain string) (suffix string, icann bool, err error) {
	orig, ascii, err := split(domain)
	if err != nil {
		return "", false, err
	}
	n, icann := suffixLabels(ascii)
	return strings.Join(orig[len(orig)-n:], "."), icann, nil
}

// RegistrableDomain returns the public suffix of domain plus one more
// label (eTLD+1). It returns "" with no error when domain is itself a
// public suffix.
func RegistrableDomain(domain string) (string, error) {
	orig, ascii, err := split(domain)
	if err != nil {
		return "", err
	}
	n, _ := suffixLabels(ascii)
	if n >= len(orig) {
		return "", nil
	}
	return strings.Join(orig[len(orig)-n-1:], "."), nil
}

// IsPublicSuffix reports whether domain is exactly a public suffix.
func IsPublicSuffix(domain string) bool {
	s, _, err := PublicSuffix(domain)
	return err == nil && s == strings.TrimSuffix(strings.ToLower(domain), ".")
}
