package settings

import (
	"reflect"
	"slices"
)

// A change is one key whose value differs between two documents: a
// value to set, del for a key that is gone, or table for a table that is
// there though it has no keys.
type change struct {
	path  []string
	val   any
	del   bool
	table bool
}

// diff appends to out the keys whose values differ between old and new.
// Tables are compared key by key, anything else (arrays included) as a
// whole.
func diff(old, new map[string]any, path []string, out *[]change) {
	for k, nv := range new {
		p := append(slices.Clone(path), k)
		ov, ok := old[k]
		nsub, nIsMap := nv.(map[string]any)
		if nIsMap {
			osub, wasMap := ov.(map[string]any)
			if !ok || osub == nil {
				osub = map[string]any{}
				if ok {
					// A value became a table: drop the value first.
					*out = append(*out, change{path: p, del: true})
				}
			}
			diff(osub, nsub, p, out)
			if len(nsub) == 0 && (!wasMap || len(osub) > 0) {
				// After the keys that went, which take an empty table along.
				*out = append(*out, change{path: p, table: true})
			}
			continue
		}
		if !ok || !reflect.DeepEqual(ov, nv) {
			*out = append(*out, change{path: p, val: nv})
		}
	}
	for k := range old {
		if _, ok := new[k]; !ok {
			*out = append(*out, change{path: append(slices.Clone(path), k), del: true})
		}
	}
}

func getPath(m map[string]any, path []string) (any, bool) {
	var v any = m
	for _, k := range path {
		t, ok := v.(map[string]any)
		if !ok {
			return nil, false
		}
		if v, ok = t[k]; !ok {
			return nil, false
		}
	}
	return v, true
}

// setPath sets the key at path, making or replacing tables on the way.
func setPath(m map[string]any, path []string, v any) {
	for _, k := range path[:len(path)-1] {
		t, ok := m[k].(map[string]any)
		if !ok {
			t = map[string]any{}
			m[k] = t
		}
		m = t
	}
	m[path[len(path)-1]] = v
}

// makeTable makes the table at path if there is none.
func makeTable(m map[string]any, path []string) {
	v, _ := getPath(m, path)
	if _, ok := v.(map[string]any); !ok {
		setPath(m, path, map[string]any{})
	}
}

// delPath removes the key at path and any table it leaves empty.
func delPath(m map[string]any, path []string) {
	if len(path) == 1 {
		delete(m, path[0])
		return
	}
	t, ok := m[path[0]].(map[string]any)
	if !ok {
		return
	}
	delPath(t, path[1:])
	if len(t) == 0 {
		delete(m, path[0])
	}
}

// maxCopyDepth bounds deepCopy, so a cycle of pointers ends; below it
// values are shared.
const maxCopyDepth = 64

// deepCopy returns a copy of v that shares no maps, slices or pointed-to
// values with it (unexported fields are copied as they are).
func deepCopy[T any](v T) T {
	rv := reflect.ValueOf(&v).Elem()
	out := reflect.New(rv.Type()).Elem()
	copyValue(out, rv, 0)
	return out.Interface().(T)
}

func copyValue(dst, src reflect.Value, depth int) {
	if depth > maxCopyDepth {
		dst.Set(src)
		return
	}
	switch src.Kind() {
	case reflect.Pointer:
		if src.IsNil() {
			dst.SetZero()
			return
		}
		p := reflect.New(src.Type().Elem())
		copyValue(p.Elem(), src.Elem(), depth+1)
		dst.Set(p)
	case reflect.Interface:
		if src.IsNil() {
			dst.SetZero()
			return
		}
		e := reflect.New(src.Elem().Type()).Elem()
		copyValue(e, src.Elem(), depth+1)
		dst.Set(e)
	case reflect.Map:
		if src.IsNil() {
			dst.SetZero()
			return
		}
		m := reflect.MakeMapWithSize(src.Type(), src.Len())
		it := src.MapRange()
		for it.Next() {
			e := reflect.New(src.Type().Elem()).Elem()
			copyValue(e, it.Value(), depth+1)
			m.SetMapIndex(it.Key(), e)
		}
		dst.Set(m)
	case reflect.Slice:
		if src.IsNil() {
			dst.SetZero()
			return
		}
		sl := reflect.MakeSlice(src.Type(), src.Len(), src.Len())
		for i := range src.Len() {
			copyValue(sl.Index(i), src.Index(i), depth+1)
		}
		dst.Set(sl)
	case reflect.Array:
		for i := range src.Len() {
			copyValue(dst.Index(i), src.Index(i), depth+1)
		}
	case reflect.Struct:
		dst.Set(src) // unexported fields, shallow
		for i := range src.NumField() {
			if dst.Field(i).CanSet() {
				copyValue(dst.Field(i), src.Field(i), depth+1)
			}
		}
	default:
		dst.Set(src)
	}
}

// cloneDoc copies the tables of a TOML document; other values are shared.
func cloneDoc(m map[string]any) map[string]any {
	c := make(map[string]any, len(m))
	for k, v := range m {
		if t, ok := v.(map[string]any); ok {
			v = cloneDoc(t)
		}
		c[k] = v
	}
	return c
}
