package main

import "go/types"

// An interface is sealed when no type outside the module can implement it:
// it has an unexported method, or an exported method whose signature names a
// type of an internal package, which nobody outside can write down (short
// of generics tricks). Such an interface may gain methods. A type that a
// public alias names can be written down, and seals nothing.

// internalTypes adds to out the named types of internal packages that
// writing t down names.
func internalTypes(t types.Type, out map[*types.TypeName]bool) {
	switch t := t.(type) {
	case *types.Named:
		if p := t.Obj().Pkg(); p != nil && isInternal(p.Path()) {
			out[t.Obj()] = true
		}
		for a := range t.TypeArgs().Types() {
			internalTypes(a, out)
		}
	case *types.Alias:
		internalTypes(types.Unalias(t), out)
	case *types.Pointer:
		internalTypes(t.Elem(), out)
	case *types.Slice:
		internalTypes(t.Elem(), out)
	case *types.Array:
		internalTypes(t.Elem(), out)
	case *types.Chan:
		internalTypes(t.Elem(), out)
	case *types.Map:
		internalTypes(t.Key(), out)
		internalTypes(t.Elem(), out)
	case *types.Signature:
		internalTypes(t.Params(), out)
		internalTypes(t.Results(), out)
	case *types.Tuple:
		for v := range t.Variables() {
			internalTypes(v.Type(), out)
		}
	case *types.Struct:
		for f := range t.Fields() {
			internalTypes(f.Type(), out)
		}
	}
}

// sealByInternal marks as sealed the interfaces that name a type of an
// internal package that no alias of apis makes public.
func sealByInternal(apis map[string]*pkgAPI) {
	public := map[*types.TypeName]bool{}
	for _, a := range apis {
		for _, o := range a.Objs {
			if tn, ok := o.Obj.(*types.TypeName); ok && o.Kind == kType && tn.IsAlias() {
				if n, ok := types.Unalias(tn.Type()).(*types.Named); ok {
					public[n.Obj()] = true
				}
			}
		}
	}
	for _, a := range apis {
		for _, o := range a.Objs {
			for tn := range o.internal {
				if !public[tn] {
					o.Sealed = true
				}
			}
		}
	}
}
