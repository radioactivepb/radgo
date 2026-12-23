package msgpack

import (
	"bytes"
	"reflect"
	"sort"
	"strconv"
	"strings"
	"sync"
)

type field struct {
	name      string
	isInt     bool
	intKey    int64
	index     []int
	typ       reflect.Type
	omitEmpty bool
	omitZero  bool
	tagged    bool
	keyEnc    []byte // the encoded map key
}

type structInfo struct {
	fields  []field // in declaration order (toarray uses this order)
	order   []int   // 0, 1, 2, ...: declaration order
	sorted  []int   // indexes into fields, by encoded key
	toArray bool
	byText  map[string]int
	byInt   map[int64]int
	byFold  map[string]int // case-insensitive fallback for text keys
}

var structCache sync.Map // reflect.Type -> *structInfo

func getStructInfo(t reflect.Type) *structInfo {
	if si, ok := structCache.Load(t); ok {
		return si.(*structInfo)
	}
	si := buildStructInfo(t)
	actual, _ := structCache.LoadOrStore(t, si)
	return actual.(*structInfo)
}

func parseTag(sf reflect.StructField) (name string, opts []string, ok bool) {
	tag, has := sf.Tag.Lookup("msgpack")
	if !has {
		tag, has = sf.Tag.Lookup("json")
	}
	if !has {
		return "", nil, false
	}
	parts := strings.Split(tag, ",")
	return parts[0], parts[1:], true
}

func hasOpt(opts []string, o string) bool {
	for _, x := range opts {
		if x == o {
			return true
		}
	}
	return false
}

func buildStructInfo(t reflect.Type) *structInfo {
	si := &structInfo{byText: map[string]int{}, byInt: map[int64]int{}, byFold: map[string]int{}}
	type cand struct {
		f     field
		depth int
	}
	var cands []cand
	var walk func(t reflect.Type, index []int, depth int, visited map[reflect.Type]bool)
	walk = func(t reflect.Type, index []int, depth int, visited map[reflect.Type]bool) {
		if visited[t] {
			return
		}
		visited[t] = true
		defer delete(visited, t)
		for i := 0; i < t.NumField(); i++ {
			sf := t.Field(i)
			name, opts, tagged := parseTag(sf)
			if sf.Name == "_" {
				if depth == 0 && hasOpt(opts, "toarray") {
					si.toArray = true
				}
				continue
			}
			if name == "-" && len(opts) == 0 {
				continue
			}
			idx := append(append([]int(nil), index...), i)
			ft := sf.Type
			if sf.Anonymous && !tagged {
				et := ft
				if et.Kind() == reflect.Pointer {
					et = et.Elem()
				}
				if et.Kind() == reflect.Struct {
					walk(et, idx, depth+1, visited)
					continue
				}
			}
			if !sf.IsExported() {
				continue
			}
			f := field{index: idx, typ: ft, omitEmpty: hasOpt(opts, "omitempty"), omitZero: hasOpt(opts, "omitzero"), tagged: tagged && name != ""}
			if name == "" {
				name = sf.Name
			}
			f.name = name
			if hasOpt(opts, "keyasint") {
				n, err := strconv.ParseInt(name, 10, 64)
				if err == nil {
					f.isInt, f.intKey = true, n
				}
			}
			cands = append(cands, cand{f, depth})
		}
	}
	walk(t, nil, 0, map[reflect.Type]bool{})

	// Resolve name conflicts like encoding/json: the shallowest wins, then a
	// tagged field, otherwise all conflicting fields are dropped.
	key := func(f field) string {
		if f.isInt {
			return "\x00" + strconv.FormatInt(f.intKey, 10)
		}
		return f.name
	}
	groups := map[string][]cand{}
	var order []string
	for _, c := range cands {
		k := key(c.f)
		if _, ok := groups[k]; !ok {
			order = append(order, k)
		}
		groups[k] = append(groups[k], c)
	}
	var chosen []field
	for _, k := range order {
		g := groups[k]
		min := g[0].depth
		for _, c := range g {
			if c.depth < min {
				min = c.depth
			}
		}
		var top []cand
		for _, c := range g {
			if c.depth == min {
				top = append(top, c)
			}
		}
		if len(top) > 1 {
			var tagged []cand
			for _, c := range top {
				if c.f.tagged {
					tagged = append(tagged, c)
				}
			}
			top = tagged
		}
		if len(top) == 1 {
			chosen = append(chosen, top[0].f)
		}
	}
	// Keep declaration order (by index path).
	sort.SliceStable(chosen, func(i, j int) bool {
		a, b := chosen[i].index, chosen[j].index
		for k := 0; k < len(a) && k < len(b); k++ {
			if a[k] != b[k] {
				return a[k] < b[k]
			}
		}
		return len(a) < len(b)
	})
	for i := range chosen {
		f := &chosen[i]
		if f.isInt {
			f.keyEnc = appendInt(nil, f.intKey)
		} else {
			f.keyEnc = append(appendStrHeader(nil, len(f.name), false), f.name...)
		}
		if f.isInt {
			si.byInt[f.intKey] = i
		} else {
			si.byText[f.name] = i
			if _, ok := si.byFold[strings.ToLower(f.name)]; !ok {
				si.byFold[strings.ToLower(f.name)] = i
			}
		}
	}
	si.fields = chosen
	si.order = make([]int, len(chosen))
	si.sorted = make([]int, len(chosen))
	for i := range si.sorted {
		si.order[i] = i
		si.sorted[i] = i
	}
	sort.Slice(si.sorted, func(i, j int) bool {
		return bytes.Compare(chosen[si.sorted[i]].keyEnc, chosen[si.sorted[j]].keyEnc) < 0
	})
	return si
}

// fieldByIndex returns the field value, allocating nil embedded pointers
// when alloc is set; ok is false if a nil embedded pointer blocks the way.
// A nil embedded pointer to an unexported struct type cannot be allocated
// (#443), so it blocks the way even with alloc.
func fieldByIndex(v reflect.Value, index []int, alloc bool) (reflect.Value, bool) {
	for i, x := range index {
		if i > 0 && v.Kind() == reflect.Pointer {
			if v.IsNil() {
				if !alloc || !v.CanSet() {
					return reflect.Value{}, false
				}
				v.Set(reflect.New(v.Type().Elem()))
			}
			v = v.Elem()
		}
		v = v.Field(x)
	}
	return v, true
}
