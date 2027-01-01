package main

import (
	"fmt"
	"go/token"
	"go/types"
	"sort"
	"strconv"
	"strings"
)

// objKind says what an API entry is.
type objKind int

const (
	kFunc    objKind = iota // package-level function
	kType                   // package-level type (defined or alias)
	kVar                    // package-level variable
	kConst                  // package-level constant
	kMethod                 // method of a non-interface type, including promoted ones
	kIMethod                // method of an interface type
	kField                  // struct field, including promoted ones
)

func (k objKind) String() string {
	return [...]string{"func", "type", "var", "const", "method", "interface method", "field"}[k]
}

// apiObj is one exported identifier of a package's API.
type apiObj struct {
	Key  string // "F", "T", "T.M" or "T.Field"
	Kind objKind
	Obj  types.Object
	// Type is the type compared for funcs, methods, vars, fields and
	// consts. For methods it is the method's signature as seen through
	// the receiver type (embedded generic types instantiated).
	Type types.Type
	// Parent is the receiver or struct type name for methods and fields.
	Parent string
	// ValueRecv reports, for a method, that it is in the method set of
	// the value type T (not only of *T).
	ValueRecv bool
	// Sealed reports, for an interface type, that no type outside the
	// module implements it (see seal.go).
	Sealed bool
	// internal holds the types of internal packages that the exported
	// methods of an interface name.
	internal map[*types.TypeName]bool
	// Marked reports that the name carries its own "Experimental:" mark,
	// or has it from its type or group (see collectMarks).
	Marked bool
	// Block reports that only the line heading its block marks it.
	Block bool
	// Direct reports that the name is declared on the package or on the
	// type itself: not promoted from an embedded field, not seen through
	// an alias.
	Direct bool
	// Via lists, for a promoted or aliased name, where a Stable package
	// lists the same declaration under its own name.
	Via []nameKey
}

// extractAPI lists the exported API of pkg: package-level funcs, types,
// vars and consts; for each exported type its exported methods (the method
// set of *T, promoted methods included) or, for an interface, its exported
// interface methods; and the exported fields of struct types, promoted
// fields included.
func extractAPI(pkg *types.Package, experimental bool, marks, block map[token.Pos]bool) *pkgAPI {
	api := &pkgAPI{Path: pkg.Path(), Pkg: pkg, Experimental: experimental, Objs: map[string]*apiObj{}}
	add := func(o *apiObj) { api.Objs[o.Key] = o }
	scope := pkg.Scope()
	for _, name := range scope.Names() {
		obj := scope.Lookup(name)
		if !obj.Exported() {
			continue
		}
		marked := marks[obj.Pos()]
		switch obj := obj.(type) {
		case *types.Func:
			add(&apiObj{Key: name, Kind: kFunc, Obj: obj, Type: obj.Type(), Marked: marked, Direct: true})
		case *types.Var:
			add(&apiObj{Key: name, Kind: kVar, Obj: obj, Type: obj.Type(), Marked: marked, Direct: true})
		case *types.Const:
			add(&apiObj{Key: name, Kind: kConst, Obj: obj, Type: obj.Type(), Marked: marked || ofMarkedType(obj, pkg, marks), Direct: true})
		case *types.TypeName:
			t := &apiObj{Key: name, Kind: kType, Obj: obj, Type: obj.Type(), Marked: marked, Direct: true}
			add(t)
			addMembers(api, t, obj, pkg, marks)
		}
	}
	for _, o := range api.Objs {
		// A mark of its own, or none at all, is not the block's doing.
		o.Block = o.Marked && block[o.Obj.Pos()]
		if t := api.Objs[o.Parent]; t != nil && t.Marked {
			o.Block = false
		}
	}
	return api
}

// ofMarkedType reports whether a constant is of a marked type of its own
// package (or a pointer to one), and so shares its status: it is one of the
// type's values. A variable is not, it has its own mark.
func ofMarkedType(o types.Object, pkg *types.Package, marks map[token.Pos]bool) bool {
	t := types.Unalias(o.Type())
	if p, ok := t.(*types.Pointer); ok {
		t = types.Unalias(p.Elem())
	}
	n, ok := t.(*types.Named)
	return ok && n.Obj().Pkg() == pkg && marks[n.Obj().Pos()]
}

// embeddedMark follows the embedded fields that index selects from t (all
// but its last element, which selects the member) and reports whether one
// of them is marked.
func embeddedMark(t types.Type, index []int, marks map[token.Pos]bool) bool {
	for _, i := range index[:len(index)-1] {
		t = types.Unalias(t)
		if p, ok := t.Underlying().(*types.Pointer); ok {
			t = p.Elem()
		}
		st, ok := t.Underlying().(*types.Struct)
		if !ok {
			return false
		}
		f := st.Field(i)
		if marks[f.Pos()] {
			return true
		}
		t = f.Type()
	}
	return false
}

// addMembers adds the methods and fields reachable through type name tn.
func addMembers(api *pkgAPI, t *apiObj, tn *types.TypeName, pkg *types.Package, marks map[token.Pos]bool) {
	typ := types.Unalias(tn.Type())
	if iface, ok := typ.Underlying().(*types.Interface); ok {
		for i := 0; i < iface.NumMethods(); i++ {
			m := iface.Method(i)
			if !m.Exported() {
				t.Sealed = true
				continue
			}
			if t.internal == nil {
				t.internal = map[*types.TypeName]bool{}
			}
			internalTypes(m.Type(), t.internal)
			key := tn.Name() + "." + m.Name()
			explicit := false
			for j := 0; j < iface.NumExplicitMethods(); j++ {
				explicit = explicit || iface.ExplicitMethod(j) == m
			}
			api.Objs[key] = &apiObj{
				Key: key, Kind: kIMethod, Obj: m, Type: m.Type(), Parent: tn.Name(),
				Marked: t.Marked || marks[m.Pos()], Direct: explicit && !tn.IsAlias(),
			}
		}
		return
	}
	if _, isPtr := typ.(*types.Pointer); !isPtr {
		mset := types.NewMethodSet(types.NewPointer(typ))
		vset := types.NewMethodSet(typ)
		for i := 0; i < mset.Len(); i++ {
			sel := mset.At(i)
			m := sel.Obj()
			if !m.Exported() {
				continue
			}
			key := tn.Name() + "." + m.Name()
			api.Objs[key] = &apiObj{
				Key: key, Kind: kMethod, Obj: m, Type: sel.Type(), Parent: tn.Name(),
				ValueRecv: vset.Lookup(m.Pkg(), m.Name()) != nil,
				Marked:    t.Marked || marks[m.Pos()] || embeddedMark(typ, sel.Index(), marks),
				Direct:    len(sel.Index()) == 1 && !tn.IsAlias(),
			}
		}
	}
	if _, ok := typ.Underlying().(*types.Struct); ok {
		for _, name := range fieldNames(typ) {
			key := tn.Name() + "." + name
			if _, dup := api.Objs[key]; dup {
				continue
			}
			obj, index, _ := types.LookupFieldOrMethod(typ, true, pkg, name)
			if f, ok := obj.(*types.Var); ok && f.IsField() {
				api.Objs[key] = &apiObj{
					Key: key, Kind: kField, Obj: f, Type: f.Type(), Parent: tn.Name(),
					Marked: t.Marked || marks[f.Pos()] || embeddedMark(typ, index, marks),
					Direct: len(index) == 1 && !tn.IsAlias(),
				}
			}
		}
	}
}

// markElsewhere sets Via on the promoted and aliased names whose
// declaration a Stable package also lists under its own name.
func markElsewhere(apis map[string]*pkgAPI) {
	listed := map[token.Pos][]nameKey{}
	for path, a := range apis {
		if !a.Stable {
			continue
		}
		for ident, o := range a.Objs {
			if o.Direct {
				listed[o.Obj.Pos()] = append(listed[o.Obj.Pos()], nameKey{path, ident})
			}
		}
	}
	for _, a := range apis {
		for _, o := range a.Objs {
			if !o.Direct {
				o.Via = listed[o.Obj.Pos()]
			}
		}
	}
}

// fieldNames returns the exported field names at any embedding depth of the
// struct type t, sorted. Which of them are really selectable (not hidden or
// ambiguous) is decided by types.LookupFieldOrMethod.
func fieldNames(t types.Type) []string {
	names := map[string]bool{}
	seen := map[types.Type]bool{}
	var walk func(t types.Type)
	walk = func(t types.Type) {
		t = types.Unalias(t)
		if p, ok := t.(*types.Pointer); ok {
			t = types.Unalias(p.Elem())
		}
		if seen[t] {
			return
		}
		seen[t] = true
		st, ok := t.Underlying().(*types.Struct)
		if !ok {
			return
		}
		for i := 0; i < st.NumFields(); i++ {
			f := st.Field(i)
			if f.Exported() {
				names[f.Name()] = true
			}
			if f.Embedded() {
				walk(f.Type())
			}
		}
	}
	walk(t)
	out := make([]string, 0, len(names))
	for n := range names {
		out = append(out, n)
	}
	sort.Strings(out)
	return out
}

// typeKey returns a canonical string for t used to compare types across the
// old and new trees, whose *types.Package objects are distinct. Named types
// are written as import path, name and type arguments (both trees use the
// same import paths), aliases are resolved, byte and rune are written as
// uint8 and int32, type parameters as $index, interface methods in Id
// order, and struct fields with names, embedding and tags. A named type is
// never expanded, so a change inside a named type is found by comparing
// that type's own entry, not every use of it.
func typeKey(t types.Type) string {
	var b strings.Builder
	writeKey(&b, t)
	return b.String()
}

func writeKey(b *strings.Builder, t types.Type) {
	switch t := t.(type) {
	case nil:
		b.WriteString("<nil>")
	case *types.Alias:
		writeKey(b, types.Unalias(t))
	case *types.Basic:
		b.WriteString(types.Typ[t.Kind()].Name())
	case *types.Named:
		obj := t.Obj()
		if obj.Pkg() != nil {
			b.WriteString(obj.Pkg().Path())
			b.WriteByte('.')
		}
		b.WriteString(obj.Name())
		if ta := t.TypeArgs(); ta.Len() > 0 {
			b.WriteByte('[')
			for i := 0; i < ta.Len(); i++ {
				if i > 0 {
					b.WriteByte(',')
				}
				writeKey(b, ta.At(i))
			}
			b.WriteByte(']')
		}
	case *types.TypeParam:
		b.WriteString("$" + strconv.Itoa(t.Index()))
	case *types.Pointer:
		b.WriteByte('*')
		writeKey(b, t.Elem())
	case *types.Slice:
		b.WriteString("[]")
		writeKey(b, t.Elem())
	case *types.Array:
		fmt.Fprintf(b, "[%d]", t.Len())
		writeKey(b, t.Elem())
	case *types.Map:
		b.WriteString("map[")
		writeKey(b, t.Key())
		b.WriteByte(']')
		writeKey(b, t.Elem())
	case *types.Chan:
		switch t.Dir() {
		case types.SendRecv:
			b.WriteString("chan ")
		case types.SendOnly:
			b.WriteString("chan<- ")
		case types.RecvOnly:
			b.WriteString("<-chan ")
		}
		writeKey(b, t.Elem())
	case *types.Signature:
		b.WriteString("func")
		writeSigKey(b, t)
	case *types.Struct:
		b.WriteString("struct{")
		for i := 0; i < t.NumFields(); i++ {
			f := t.Field(i)
			if i > 0 {
				b.WriteByte(';')
			}
			if f.Embedded() {
				b.WriteString("embed ")
			}
			// An embedded alias supplies the field name even when
			// writeKey resolves the alias to its target below.
			if !f.Exported() && f.Pkg() != nil {
				b.WriteString(f.Pkg().Path() + ".")
			}
			b.WriteString(f.Name() + " ")
			writeKey(b, f.Type())
			if tag := t.Tag(i); tag != "" {
				b.WriteString(" " + strconv.Quote(tag))
			}
		}
		b.WriteByte('}')
	case *types.Interface:
		b.WriteString("interface{")
		for i := 0; i < t.NumMethods(); i++ {
			m := t.Method(i)
			if i > 0 {
				b.WriteByte(';')
			}
			if !m.Exported() && m.Pkg() != nil {
				b.WriteString(m.Pkg().Path() + ".")
			}
			b.WriteString(m.Name())
			writeSigKey(b, m.Type().(*types.Signature))
		}
		if !t.IsMethodSet() {
			ts := typeSetOf(t)
			if ts.complex {
				b.WriteString("|complex:" + types.TypeString(t, func(p *types.Package) string { return p.Path() }))
			} else {
				if ts.comparable {
					b.WriteString("|comparable")
				}
				if !ts.all {
					b.WriteString("|terms:")
					for i, tm := range ts.terms {
						if i > 0 {
							b.WriteByte('|')
						}
						b.WriteString(tm.key())
					}
				}
			}
		}
		b.WriteByte('}')
	case *types.Union:
		for i := 0; i < t.Len(); i++ {
			if i > 0 {
				b.WriteByte('|')
			}
			tm := t.Term(i)
			if tm.Tilde() {
				b.WriteByte('~')
			}
			writeKey(b, tm.Type())
		}
	case *types.Tuple:
		writeTuple(b, t, false)
	default:
		b.WriteString(t.String())
	}
}

// writeSigKey writes parameters and results; the receiver and parameter
// names are not part of the key. Type parameters are compared separately.
func writeSigKey(b *strings.Builder, s *types.Signature) {
	writeTuple(b, s.Params(), s.Variadic())
	writeTuple(b, s.Results(), false)
}

func writeTuple(b *strings.Builder, t *types.Tuple, variadic bool) {
	b.WriteByte('(')
	for i := 0; i < t.Len(); i++ {
		if i > 0 {
			b.WriteByte(',')
		}
		typ := t.At(i).Type()
		if variadic && i == t.Len()-1 {
			b.WriteString("...")
			if s, ok := typ.(*types.Slice); ok {
				typ = s.Elem()
			}
		}
		writeKey(b, typ)
	}
	b.WriteByte(')')
}

// term is one term of a constraint's type set.
type term struct {
	tilde bool
	typ   types.Type
}

func (t term) key() string {
	if t.tilde {
		return "~" + typeKey(t.typ)
	}
	return typeKey(t.typ)
}

// typeSet is the part of an interface's type set apicompat compares: its
// type terms (all is true when there are none, so any type qualifies),
// whether it requires comparable, and its methods (by name, with signature
// keys). complex is set when the terms are an intersection of several
// unions, which is not analysed; such constraints are compared by key.
type typeSet struct {
	all        bool
	terms      []term
	comparable bool
	methods    map[string]string
	complex    bool
}

// typeSetOf flattens the embedded unions of iface. Embedded interfaces
// contribute their terms; two embedded elements that both restrict the
// terms make the set complex.
func typeSetOf(iface *types.Interface) typeSet {
	ts := typeSet{all: true, methods: map[string]string{}}
	for i := 0; i < iface.NumMethods(); i++ {
		m := iface.Method(i)
		name := m.Name()
		if !m.Exported() && m.Pkg() != nil {
			name = m.Pkg().Path() + "." + name
		}
		var b strings.Builder
		writeSigKey(&b, m.Type().(*types.Signature))
		ts.methods[name] = b.String()
	}
	restrict := func(terms []term) {
		if ts.all {
			ts.all = false
			ts.terms = terms
		} else {
			ts.complex = true
		}
	}
	var walk func(it *types.Interface)
	walk = func(it *types.Interface) {
		for i := 0; i < it.NumEmbeddeds(); i++ {
			e := it.EmbeddedType(i)
			if n, ok := types.Unalias(e).(*types.Named); ok && n.Obj().Pkg() == nil && n.Obj().Name() == "comparable" {
				continue // counted by IsComparable below
			}
			switch u := types.Unalias(e).Underlying().(type) {
			case *types.Union:
				var terms []term
				for j := 0; j < u.Len(); j++ {
					tm := u.Term(j)
					if _, isIface := tm.Type().Underlying().(*types.Interface); isIface {
						ts.complex = true
						continue
					}
					terms = append(terms, term{tm.Tilde(), tm.Type()})
				}
				restrict(terms)
			case *types.Interface:
				walk(u)
			default:
				restrict([]term{{false, e}})
			}
		}
	}
	walk(iface)
	// IsComparable covers the predeclared comparable however it is reached
	// (as the constraint itself, embedded, or through a named interface,
	// whose underlying interface has no embedded element to see) and a
	// term list whose types are all strictly comparable.
	ts.comparable = iface.IsComparable()
	sort.Slice(ts.terms, func(i, j int) bool { return ts.terms[i].key() < ts.terms[j].key() })
	return ts
}

// covers reports whether term n's type set includes term o's: the same
// type, ~U covering ~U and U, and ~U covering a type whose underlying type
// is U.
func covers(n, o term) bool {
	nk := typeKey(n.typ)
	if nk == typeKey(o.typ) {
		return n.tilde || !o.tilde
	}
	return n.tilde && !o.tilde && typeKey(o.typ.Underlying()) == nk
}

// termsSuperset reports whether every type allowed by o is allowed by n.
func termsSuperset(n, o typeSet) bool {
	if n.all {
		return true
	}
	if o.all {
		return false
	}
	for _, ot := range o.terms {
		ok := false
		for _, nt := range n.terms {
			if covers(nt, ot) {
				ok = true
				break
			}
		}
		if !ok {
			return false
		}
	}
	return true
}

func methodsSubset(a, b map[string]string) bool {
	for name, sig := range a {
		if b[name] != sig {
			return false
		}
	}
	return true
}

// constraintChange is how a type parameter's constraint changed.
type constraintChange int

const (
	cSame    constraintChange = iota
	cLooser                   // every old type argument is still accepted
	cTighter                  // some old type arguments are rejected now
	cChanged                  // neither, or too complex to tell
)

// compareConstraint compares an old and a new constraint. The new one is
// looser when it requires a subset of the old methods, allows a superset of
// the old terms and does not newly require comparable; tighter in the
// opposite case.
//
// A named constraint (type parameter "T Num") is compared by its type set,
// not its name, unless named(n) reports that the named type's own entry is
// diffed (an exported type of a checked package): then a change to Num is
// reported once, at Num, instead of again at every function using it.
func compareConstraint(o, n types.Type, named func(*types.Named) bool) constraintChange {
	if typeKey(o) == typeKey(n) {
		nn, isNamed := types.Unalias(n).(*types.Named)
		if !isNamed || named == nil || named(nn) {
			return cSame
		}
	}
	oi, ok1 := o.Underlying().(*types.Interface)
	ni, ok2 := n.Underlying().(*types.Interface)
	if !ok1 || !ok2 {
		return cChanged
	}
	if typeKey(oi) == typeKey(ni) {
		return cSame
	}
	ot, nt := typeSetOf(oi), typeSetOf(ni)
	if ot.complex || nt.complex {
		return cChanged
	}
	looser := methodsSubset(nt.methods, ot.methods) && termsSuperset(nt, ot) && (!nt.comparable || ot.comparable)
	tighter := methodsSubset(ot.methods, nt.methods) && termsSuperset(ot, nt) && (!ot.comparable || nt.comparable)
	switch {
	case looser && tighter:
		return cSame
	case looser:
		return cLooser
	case tighter:
		return cTighter
	}
	return cChanged
}

// comparableT reports whether values of t support == with every type
// parameter in t assumed comparable. For a generic type's declaration this
// asks "is some instantiation comparable": Box[T any]{v T} is comparable
// when T is, so loosening Box[T comparable] to Box[T any] is not a break,
// while adding a func or slice field is. For a non-generic type it is
// types.Comparable.
func comparableT(t types.Type) bool {
	if _, ok := types.Unalias(t).(*types.TypeParam); ok {
		return true
	}
	switch u := t.Underlying().(type) {
	case *types.Struct:
		for i := 0; i < u.NumFields(); i++ {
			if !comparableT(u.Field(i).Type()) {
				return false
			}
		}
		return true
	case *types.Array:
		return comparableT(u.Elem())
	case *types.Slice, *types.Map, *types.Signature:
		return false
	}
	return types.Comparable(t)
}
