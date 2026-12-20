package yaml

import (
	"reflect"
	"sort"
	"strings"
	"sync"
)

type field struct {
	name      string
	index     []int
	typ       reflect.Type
	tagged    bool
	omitEmpty bool
	omitZero  bool
	inline    bool // ",inline" on a struct or map field
	flow      bool
}

type structFields struct {
	list   []field
	inline *field // a ",inline" map field that takes unknown keys
	byName map[string]*field
	byFold map[string]*field
}

var fieldCache sync.Map // reflect.Type -> *structFields

func cachedFields(t reflect.Type) *structFields {
	if f, ok := fieldCache.Load(t); ok {
		return f.(*structFields)
	}
	f, _ := fieldCache.LoadOrStore(t, typeFields(t))
	return f.(*structFields)
}

// typeFields lists the fields of t that YAML encodes, flattening embedded
// structs with encoding/json's rules: the shallowest field wins, a tagged
// field beats untagged ones at the same depth, and other ties drop the name.
func typeFields(t reflect.Type) *structFields {
	type entry struct {
		t     reflect.Type
		index []int
	}
	var all []field
	visited := map[reflect.Type]bool{}
	next := []entry{{t, nil}}
	for len(next) > 0 {
		cur := next
		next = nil
		for _, e := range cur {
			if visited[e.t] {
				continue
			}
			visited[e.t] = true
			for i := 0; i < e.t.NumField(); i++ {
				sf := e.t.Field(i)
				ft := sf.Type
				if sf.Anonymous {
					if ft.Kind() == reflect.Pointer {
						ft = ft.Elem()
					}
					if !sf.IsExported() && ft.Kind() != reflect.Struct {
						continue
					}
				} else if !sf.IsExported() {
					continue
				}
				tag := sf.Tag.Get("yaml")
				if tag == "-" {
					continue
				}
				name, opts, _ := strings.Cut(tag, ",")
				index := append(e.index[:len(e.index):len(e.index)], i)
				inline := false
				for _, o := range strings.Split(opts, ",") {
					inline = inline || o == "inline"
				}
				st := sf.Type
				if st.Kind() == reflect.Pointer {
					st = st.Elem()
				}
				if (sf.Anonymous && name == "" || inline) && st.Kind() == reflect.Struct {
					next = append(next, entry{st, index})
					continue
				}
				f := field{name: name, index: index, typ: sf.Type, tagged: name != ""}
				if f.name == "" {
					f.name = strings.ToLower(sf.Name)
				}
				for _, o := range strings.Split(opts, ",") {
					switch o {
					case "omitempty":
						f.omitEmpty = true
					case "omitzero":
						f.omitZero = true
					case "inline":
						f.inline = true
					case "flow":
						f.flow = true
					}
				}
				all = append(all, f)
			}
		}
	}
	sort.SliceStable(all, func(i, j int) bool {
		if all[i].name != all[j].name {
			return all[i].name < all[j].name
		}
		if len(all[i].index) != len(all[j].index) {
			return len(all[i].index) < len(all[j].index)
		}
		return all[i].tagged && !all[j].tagged
	})
	var out []field
	for i := 0; i < len(all); {
		j := i + 1
		for j < len(all) && all[j].name == all[i].name {
			j++
		}
		group := all[i:j]
		i = j
		if len(group) > 1 && len(group[0].index) == len(group[1].index) && group[0].tagged == group[1].tagged {
			continue // ambiguous
		}
		out = append(out, group[0])
	}
	sort.Slice(out, func(i, j int) bool {
		a, b := out[i].index, out[j].index
		for k := 0; k < len(a) && k < len(b); k++ {
			if a[k] != b[k] {
				return a[k] < b[k]
			}
		}
		return len(a) < len(b)
	})
	fs := &structFields{list: out, byName: map[string]*field{}, byFold: map[string]*field{}}
	for i := range fs.list {
		f := &fs.list[i]
		if f.inline && f.typ.Kind() == reflect.Map && fs.inline == nil {
			fs.inline = f
			continue
		}
		fs.byName[f.name] = f
		k := strings.ToLower(f.name)
		if _, ok := fs.byFold[k]; !ok {
			fs.byFold[k] = f
		}
	}
	return fs
}
