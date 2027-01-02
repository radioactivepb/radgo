package highlight

import (
	"bytes"
	"encoding/json"
	"encoding/xml"
	"errors"
	"fmt"
	"io"
	"sort"
	"strconv"
	"strings"
)

// The raw grammar is decoded into ordered objects first, because the order
// of keys matters in a few places (injections), and both JSON and plist
// files go through the same tree.

type object struct {
	keys []string
	vals map[string]any
}

func (o *object) get(k string) (any, bool) {
	if o == nil {
		return nil, false
	}
	v, ok := o.vals[k]
	return v, ok
}

func (o *object) str(k string) string {
	v, _ := o.get(k)
	s, _ := v.(string)
	return s
}

func (o *object) obj(k string) *object {
	v, _ := o.get(k)
	x, _ := v.(*object)
	return x
}

func decodeJSON(data []byte) (any, error) {
	dec := json.NewDecoder(bytes.NewReader(data))
	dec.UseNumber()
	v, err := jsonValue(dec, 0)
	if err != nil {
		return nil, err
	}
	if _, err := dec.Token(); err != io.EOF {
		return nil, errors.New("highlight: trailing data after JSON value")
	}
	return v, nil
}

// maxNest bounds how deep arrays and objects nest in a grammar or theme
// file, so a hostile file cannot overflow the stack (#260). Real grammars
// nest a few dozen levels at most.
const maxNest = 1000

var errTooDeep = errors.New("highlight: nesting too deep")

func jsonValue(dec *json.Decoder, depth int) (any, error) {
	t, err := dec.Token()
	if err != nil {
		return nil, err
	}
	switch t := t.(type) {
	case json.Delim:
		if depth >= maxNest {
			return nil, errTooDeep
		}
		switch t {
		case '{':
			o := &object{vals: map[string]any{}}
			for dec.More() {
				kt, err := dec.Token()
				if err != nil {
					return nil, err
				}
				k := kt.(string)
				v, err := jsonValue(dec, depth+1)
				if err != nil {
					return nil, err
				}
				if _, dup := o.vals[k]; !dup {
					o.keys = append(o.keys, k)
				}
				o.vals[k] = v
			}
			_, err := dec.Token()
			return o, err
		case '[':
			var a []any
			for dec.More() {
				v, err := jsonValue(dec, depth+1)
				if err != nil {
					return nil, err
				}
				a = append(a, v)
			}
			_, err := dec.Token()
			return a, err
		}
	case json.Number:
		f, _ := t.Float64()
		return f, nil
	}
	return t, nil
}

// decodePlist reads an XML property list (.tmLanguage, .tmTheme).
func decodePlist(data []byte) (any, error) {
	dec := xml.NewDecoder(bytes.NewReader(data))
	dec.Strict = false
	for {
		tok, err := dec.Token()
		if err != nil {
			return nil, fmt.Errorf("highlight: plist: %w", err)
		}
		if se, ok := tok.(xml.StartElement); ok {
			if se.Name.Local == "plist" {
				continue
			}
			return plistValue(dec, se, 0)
		}
	}
}

func plistValue(dec *xml.Decoder, se xml.StartElement, depth int) (any, error) {
	if depth >= maxNest {
		return nil, errTooDeep
	}
	switch se.Name.Local {
	case "dict":
		o := &object{vals: map[string]any{}}
		var key string
		haveKey := false
		for {
			tok, err := dec.Token()
			if err != nil {
				return nil, err
			}
			switch t := tok.(type) {
			case xml.StartElement:
				if t.Name.Local == "key" {
					var s string
					if err := dec.DecodeElement(&s, &t); err != nil {
						return nil, err
					}
					key, haveKey = s, true
					continue
				}
				v, err := plistValue(dec, t, depth+1)
				if err != nil {
					return nil, err
				}
				if haveKey {
					if _, dup := o.vals[key]; !dup {
						o.keys = append(o.keys, key)
					}
					o.vals[key] = v
					haveKey = false
				}
			case xml.EndElement:
				return o, nil
			}
		}
	case "array":
		var a []any
		for {
			tok, err := dec.Token()
			if err != nil {
				return nil, err
			}
			switch t := tok.(type) {
			case xml.StartElement:
				v, err := plistValue(dec, t, depth+1)
				if err != nil {
					return nil, err
				}
				a = append(a, v)
			case xml.EndElement:
				return a, nil
			}
		}
	case "true", "false":
		if err := dec.Skip(); err != nil {
			return nil, err
		}
		return se.Name.Local == "true", nil
	default: // string, integer, real, date, data
		var s string
		if err := dec.DecodeElement(&s, &se); err != nil {
			return nil, err
		}
		switch se.Name.Local {
		case "integer", "real":
			f, err := strconv.ParseFloat(strings.TrimSpace(s), 64)
			if err != nil {
				return nil, err
			}
			return f, nil
		}
		return s, nil
	}
}

func decodeAny(data []byte) (*object, error) {
	trim := bytes.TrimLeft(data, " \t\r\n\xef\xbb\xbf")
	var v any
	var err error
	if len(trim) > 0 && trim[0] == '<' {
		v, err = decodePlist(data)
	} else {
		v, err = decodeJSON(data)
	}
	if err != nil {
		return nil, err
	}
	o, ok := v.(*object)
	if !ok {
		return nil, errors.New("highlight: grammar is not an object")
	}
	return o, nil
}

// rawRule mirrors a rule of a TextMate grammar.
type rawRule struct {
	include     string
	name        string
	contentName string
	match       string
	hasMatch    bool
	begin       string
	hasBegin    bool
	end         string
	while       string
	hasWhile    bool

	captures, beginCaptures, endCaptures, whileCaptures rawCaptures

	patterns    []*rawRule
	hasPatterns bool
	repository  map[string]*rawRule

	applyEndPatternLast bool
}

// rawCaptures is nil when absent; an empty, non-nil value when present but
// empty (which JavaScript treats as true, so it hides "captures").
type rawCaptures map[int]*rawRule

type rawGrammar struct {
	scopeName         string
	name              string
	fileTypes         []string
	firstLineMatch    string
	injectionSelector string
	injectTo          []string
	patterns          []*rawRule
	repository        map[string]*rawRule
	injections        []rawInjection
	// source is set while the grammar is not parsed yet; then only
	// scopeName, fileTypes and firstLineMatch are.
	source func() ([]byte, error)
}

type rawInjection struct {
	selector string
	rule     *rawRule
}

func truthy(v any) bool {
	switch v := v.(type) {
	case nil:
		return false
	case bool:
		return v
	case float64:
		return v != 0
	case string:
		return v != ""
	}
	return true
}

func toRule(v any) *rawRule {
	o, ok := v.(*object)
	if !ok {
		return &rawRule{}
	}
	r := &rawRule{
		include:     o.str("include"),
		name:        o.str("name"),
		contentName: o.str("contentName"),
	}
	if m, ok := o.get("match"); ok && truthy(m) {
		r.match, r.hasMatch = toString(m), true
	}
	if b, ok := o.get("begin"); ok && b != nil {
		r.begin, r.hasBegin = toString(b), true
	}
	if e, ok := o.get("end"); ok {
		r.end = toString(e)
	}
	if w, ok := o.get("while"); ok && truthy(w) {
		r.while, r.hasWhile = toString(w), true
	}
	r.captures = toCaptures(o, "captures")
	r.beginCaptures = toCaptures(o, "beginCaptures")
	r.endCaptures = toCaptures(o, "endCaptures")
	r.whileCaptures = toCaptures(o, "whileCaptures")
	if p, ok := o.get("patterns"); ok && p != nil {
		r.hasPatterns = true
		if a, ok := p.([]any); ok {
			for _, x := range a {
				r.patterns = append(r.patterns, toRule(x))
			}
		}
	}
	if repo := o.obj("repository"); repo != nil {
		r.repository = toRepository(repo)
	}
	if a, ok := o.get("applyEndPatternLast"); ok {
		r.applyEndPatternLast = truthy(a)
	}
	return r
}

func toString(v any) string {
	switch v := v.(type) {
	case string:
		return v
	case float64:
		return strconv.FormatFloat(v, 'f', -1, 64)
	case bool:
		return strconv.FormatBool(v)
	}
	return ""
}

func toCaptures(o *object, key string) rawCaptures {
	v, ok := o.get(key)
	if !ok || v == nil {
		return nil
	}
	c := rawCaptures{}
	switch v := v.(type) {
	case *object:
		for _, k := range v.keys {
			n, err := strconv.Atoi(k)
			if err != nil || n < 0 {
				continue
			}
			c[n] = toRule(v.vals[k])
		}
	case []any: // plist arrays of captures are rare but allowed
		for i, x := range v {
			c[i] = toRule(x)
		}
	}
	return c
}

func toRepository(o *object) map[string]*rawRule {
	m := make(map[string]*rawRule, len(o.keys))
	for _, k := range o.keys {
		m[k] = toRule(o.vals[k])
	}
	return m
}

func parseGrammar(data []byte) (*rawGrammar, error) {
	o, err := decodeAny(data)
	if err != nil {
		return nil, err
	}
	g := &rawGrammar{
		scopeName:         o.str("scopeName"),
		name:              o.str("name"),
		firstLineMatch:    o.str("firstLineMatch"),
		injectionSelector: o.str("injectionSelector"),
	}
	if g.scopeName == "" {
		return nil, errors.New("highlight: grammar has no scopeName")
	}
	if a, ok := o.get("fileTypes"); ok {
		for _, x := range asList(a) {
			g.fileTypes = append(g.fileTypes, toString(x))
		}
	}
	if a, ok := o.get("injectTo"); ok {
		for _, x := range asList(a) {
			g.injectTo = append(g.injectTo, toString(x))
		}
	}
	if p, ok := o.get("patterns"); ok {
		for _, x := range asList(p) {
			g.patterns = append(g.patterns, toRule(x))
		}
	}
	if repo := o.obj("repository"); repo != nil {
		g.repository = toRepository(repo)
	}
	if inj := o.obj("injections"); inj != nil {
		for _, k := range inj.keys {
			g.injections = append(g.injections, rawInjection{k, toRule(inj.vals[k])})
		}
	}
	return g, nil
}

func asList(v any) []any {
	if a, ok := v.([]any); ok {
		return a
	}
	return nil
}

// sortedCaptureKeys returns the capture numbers in ascending order.
func sortedCaptureKeys(c rawCaptures) []int {
	ks := make([]int, 0, len(c))
	for k := range c {
		ks = append(ks, k)
	}
	sort.Ints(ks)
	return ks
}
