package url

import (
	"sort"
	"strings"
	"unicode/utf16"
)

// Param is one name-value pair of a query.
type Param struct{ Name, Value string }

// Params is an ordered list of name-value pairs, as in URLSearchParams.
type Params []Param

// ParseQuery parses application/x-www-form-urlencoded input. A leading
// '?' is not stripped; remove it first when parsing a URL's search.
func ParseQuery(s string) Params {
	var out Params
	for _, seq := range strings.Split(s, "&") {
		if seq == "" {
			continue
		}
		name, value, _ := strings.Cut(seq, "=")
		name = strings.ReplaceAll(name, "+", " ")
		value = strings.ReplaceAll(value, "+", " ")
		out = append(out, Param{decodeUTF8(PercentDecode(name)), decodeUTF8(PercentDecode(value))})
	}
	return out
}

// String serializes the list as application/x-www-form-urlencoded.
func (ps Params) String() string {
	var b []byte
	for i, p := range ps {
		if i > 0 {
			b = append(b, '&')
		}
		b = appendEncoded(b, strings.ToValidUTF8(p.Name, "�"), FormSet, true)
		b = append(b, '=')
		b = appendEncoded(b, strings.ToValidUTF8(p.Value, "�"), FormSet, true)
	}
	return string(b)
}

// Get returns the first value for name.
func (ps Params) Get(name string) (string, bool) {
	for _, p := range ps {
		if p.Name == name {
			return p.Value, true
		}
	}
	return "", false
}

// GetAll returns every value for name.
func (ps Params) GetAll(name string) []string {
	var out []string
	for _, p := range ps {
		if p.Name == name {
			out = append(out, p.Value)
		}
	}
	return out
}

// Has reports whether name is present.
func (ps Params) Has(name string) bool {
	_, ok := ps.Get(name)
	return ok
}

// Append adds a pair at the end.
func (ps *Params) Append(name, value string) { *ps = append(*ps, Param{name, value}) }

// Delete removes every pair with the given name.
func (ps *Params) Delete(name string) {
	out := (*ps)[:0]
	for _, p := range *ps {
		if p.Name != name {
			out = append(out, p)
		}
	}
	*ps = out
}

// Set replaces the first pair named name with value and removes the
// others, or appends the pair if there is none.
func (ps *Params) Set(name, value string) {
	found := false
	out := (*ps)[:0]
	for _, p := range *ps {
		if p.Name == name {
			if found {
				continue
			}
			found = true
			p.Value = value
		}
		out = append(out, p)
	}
	*ps = out
	if !found {
		ps.Append(name, value)
	}
}

// Sort sorts pairs by name in UTF-16 code unit order, keeping the
// relative order of pairs with equal names.
func (ps Params) Sort() {
	sort.SliceStable(ps, func(i, j int) bool { return lessUTF16(ps[i].Name, ps[j].Name) })
}

func lessUTF16(a, b string) bool {
	ua, ub := utf16.Encode([]rune(a)), utf16.Encode([]rune(b))
	for i := 0; i < len(ua) && i < len(ub); i++ {
		if ua[i] != ub[i] {
			return ua[i] < ub[i]
		}
	}
	return len(ua) < len(ub)
}

// SearchParams returns the URL's query parsed as Params.
func (u *URL) SearchParams() Params {
	if u.Query == nil {
		return nil
	}
	return ParseQuery(*u.Query)
}

// SetSearchParams replaces the URL's query with ps, as URLSearchParams
// does when modified: an empty list sets the query to null.
func (u *URL) SetSearchParams(ps Params) {
	s := ps.String()
	if s == "" {
		u.Query = nil
		return
	}
	u.Query = &s
}
