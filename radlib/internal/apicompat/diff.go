package main

import (
	"fmt"
	"go/types"
	"sort"
	"strings"
)

// Change kinds. Breaking kinds fail the check unless allowed or in an
// experimental package; compatible kinds are reported for information.
const (
	// Breaking.
	KindPackageRemoved = "package-removed" // the package is gone (on some platforms)
	KindRemoved        = "removed"         // identifier, method, interface method or field gone or unexported
	KindKind           = "kind"            // func became var, struct became interface, ...
	KindSignature      = "signature"       // func, method or interface method parameters/results changed
	KindType           = "type"            // var type changed
	KindFieldType      = "field-type"      // struct field type changed
	KindReceiver       = "receiver"        // method left the value method set (value -> pointer receiver)
	KindMethodAdded    = "method-added"    // interface gained a method outside code could have to implement
	KindUnderlying     = "underlying"      // defined type's underlying type changed (non-struct, non-interface)
	KindAlias          = "alias"           // alias target changed, or alias <-> defined type
	KindComparable     = "comparable"      // type no longer comparable
	KindConstType      = "const-type"      // constant's type changed
	KindConstValue     = "const-value"     // constant's value changed
	KindTypeParams     = "type-params"     // number of type parameters changed
	KindConstraint     = "constraint"      // type parameter constraint tightened or changed
	KindSealed         = "sealed"          // interface became sealed
	KindDemoted        = "demoted"         // released without a mark, "Experimental:" now

	// Compatible.
	KindPackageAdded      = "package-added"
	KindAdded             = "added"               // identifier, method or field added
	KindSealedMethodAdded = "sealed-method-added" // method added to a sealed interface
	KindLoosened          = "constraint-loosened"
	KindGraduated         = "graduated" // lost its "Experimental:" mark
)

// Change statuses.
const (
	StatusBreak        = "break"        // fails the check
	StatusAllowed      = "allowed"      // break listed in the allowlist
	StatusExperimental = "experimental" // break of an experimental package or name
	StatusNew          = "new"          // new unmarked name not yet accepted; fails the check
	StatusAccepted     = "accepted"     // new unmarked name listed in api-new.txt
	StatusCompatible   = "compatible"   // compatible addition
)

// Change is one API difference between the old and new trees.
type Change struct {
	Package    string   `json:"package"`
	Ident      string   `json:"ident"` // "-" for a change to the package itself
	Kind       string   `json:"kind"`
	Compatible bool     `json:"compatible"`
	Message    string   `json:"message"`
	Platforms  []string `json:"platforms"` // where the change applies, in -platforms order
	Status     string   `json:"status"`
	Reason     string   `json:"reason,omitempty"`  // allowlist reason
	Release    string   `json:"release,omitempty"` // allowlist release
	AllowLine  int      `json:"allowLine,omitempty"`
	// BehaviourLine is a behaviour-only allowlist line naming the
	// identifier of a break no API line allows.
	BehaviourLine int `json:"behaviourLine,omitempty"`

	marked bool // a new name that is listed and marked at once
}

// differ collects the changes found on one platform.
type differ struct {
	plat string
	// named reports whether a named type's own API entry is diffed: an
	// exported type of a package in either tree's API.
	named   func(*types.Named) bool
	changes []Change
}

func (d *differ) emit(pkg, ident, kind string, compatible bool, format string, args ...any) {
	d.changes = append(d.changes, Change{
		Package: pkg, Ident: ident, Kind: kind, Compatible: compatible,
		Message: fmt.Sprintf(format, args...), Platforms: []string{d.plat},
	})
}

// diffAPIs compares the old and new APIs of one platform.
func diffAPIs(plat string, old, new map[string]*pkgAPI) []Change {
	d := &differ{plat: plat}
	d.named = func(n *types.Named) bool {
		obj := n.Obj()
		if obj.Pkg() == nil || !obj.Exported() {
			return false
		}
		return old[obj.Pkg().Path()] != nil || new[obj.Pkg().Path()] != nil
	}
	paths := map[string]bool{}
	for p := range old {
		paths[p] = true
	}
	for p := range new {
		paths[p] = true
	}
	for _, p := range sortedKeys(paths) {
		o, n := old[p], new[p]
		switch {
		case n == nil:
			d.emit(p, "-", KindPackageRemoved, false, "package removed")
		case o == nil:
			d.emit(p, "-", KindPackageAdded, true, "package added")
		default:
			d.diffPkg(o, n)
		}
	}
	return d.changes
}

// qualifier writes other packages by name; the package being reported is
// left unqualified.
func qualifier(path string) types.Qualifier {
	return func(p *types.Package) string {
		if p.Path() == path {
			return ""
		}
		return p.Name()
	}
}

func (d *differ) diffPkg(o, n *pkgAPI) {
	path := o.Path
	q := qualifier(path)
	// quiet holds types whose members are not reported one by one: removed
	// types and types whose kind changed (the type's own change says it),
	// and constraint interfaces (compared as constraints).
	quiet := map[string]bool{}
	var tops, members []string
	for k, obj := range o.Objs {
		if obj.Parent == "" {
			tops = append(tops, k)
		} else {
			members = append(members, k)
		}
	}
	sort.Strings(tops)
	sort.Strings(members)
	for _, k := range tops {
		oo, no := o.Objs[k], n.Objs[k]
		if no == nil {
			d.emit(path, k, KindRemoved, false, "%s removed", describe(oo, q))
			if oo.Kind == kType {
				quiet[k] = true
			}
			continue
		}
		if oo.Kind != no.Kind {
			d.emit(path, k, KindKind, false, "%s became %s", describe(oo, q), describe(no, q))
			quiet[k] = true
			continue
		}
		switch oo.Kind {
		case kFunc:
			os, ns := oo.Type.(*types.Signature), no.Type.(*types.Signature)
			if d.typeParams(path, k, os.TypeParams(), ns.TypeParams(), q) {
				d.signature(path, k, os, ns, q)
			}
		case kVar:
			if typeKey(oo.Type) != typeKey(no.Type) {
				d.emit(path, k, KindType, false, "var type changed: %s -> %s",
					types.TypeString(oo.Type, q), types.TypeString(no.Type, q))
			}
		case kConst:
			d.constant(path, k, oo.Obj.(*types.Const), no.Obj.(*types.Const), q)
		case kType:
			d.typeDecl(path, k, oo, no, q, quiet)
		}
	}
	for _, k := range members {
		oo, no := o.Objs[k], n.Objs[k]
		if quiet[oo.Parent] {
			continue
		}
		if no == nil {
			what := "removed"
			if oo.Kind == kField && hasUnexportedField(n, oo) {
				what = "unexported"
			}
			d.emit(path, k, KindRemoved, false, "%s %s", describe(oo, q), what)
			continue
		}
		if oo.Kind != no.Kind {
			d.emit(path, k, KindKind, false, "%s became %s", describe(oo, q), describe(no, q))
			continue
		}
		switch oo.Kind {
		case kMethod, kIMethod:
			d.signature(path, k, oo.Type.(*types.Signature), no.Type.(*types.Signature), q)
			if oo.ValueRecv && !no.ValueRecv {
				d.emit(path, k, KindReceiver, false, "method %s is no longer in the method set of %s (pointer receiver now)", oo.Obj.Name(), oo.Parent)
			}
		case kField:
			if typeKey(oo.Type) != typeKey(no.Type) {
				d.emit(path, k, KindFieldType, false, "field type changed: %s -> %s",
					types.TypeString(oo.Type, q), types.TypeString(no.Type, q))
			}
		}
	}
	var added []string
	for k := range n.Objs {
		if o.Objs[k] == nil {
			added = append(added, k)
		}
	}
	sort.Strings(added)
	for _, k := range added {
		no := n.Objs[k]
		if no.Parent != "" {
			op := o.Objs[no.Parent]
			if op == nil || quiet[no.Parent] {
				continue // a new type: its members are part of that addition
			}
			if no.Kind == kIMethod {
				if n.Objs[no.Parent].Sealed {
					d.emit(path, k, KindSealedMethodAdded, true, "%s added; %s is sealed, so no type outside the module implements it", describe(no, q), no.Parent)
				} else {
					d.emit(path, k, KindMethodAdded, false, "%s added; types outside the package that implement %s no longer do", describe(no, q), no.Parent)
				}
				continue
			}
		}
		d.emit(path, k, KindAdded, true, "%s added", describe(no, q))
	}
}

// hasUnexportedField reports whether the new struct has a field spelled
// like the removed exported one but unexported (Name -> name).
func hasUnexportedField(n *pkgAPI, oo *apiObj) bool {
	tn, ok := n.Pkg.Scope().Lookup(oo.Parent).(*types.TypeName)
	if !ok {
		return false
	}
	st, ok := types.Unalias(tn.Type()).Underlying().(*types.Struct)
	if !ok {
		return false
	}
	want := strings.ToLower(oo.Obj.Name()[:1]) + oo.Obj.Name()[1:]
	for i := 0; i < st.NumFields(); i++ {
		if st.Field(i).Name() == want {
			return true
		}
	}
	return false
}

// typeParams compares type parameter lists and reports whether they have
// the same length (so the signature or type can be compared further).
func (d *differ) typeParams(path, k string, o, n *types.TypeParamList, q types.Qualifier) bool {
	if o.Len() != n.Len() {
		d.emit(path, k, KindTypeParams, false, "type parameters changed: %s -> %s", tparamString(o, q), tparamString(n, q))
		return false
	}
	for i := 0; i < o.Len(); i++ {
		oc, nc := o.At(i).Constraint(), n.At(i).Constraint()
		ocs, ncs := types.TypeString(oc, q), types.TypeString(nc, q)
		if ocs == ncs { // a named constraint whose definition changed
			ocs += " (" + types.TypeString(oc.Underlying(), q) + ")"
			ncs += " (" + types.TypeString(nc.Underlying(), q) + ")"
		}
		switch compareConstraint(oc, nc, d.named) {
		case cTighter:
			d.emit(path, k, KindConstraint, false, "type parameter %s: constraint tightened: %s -> %s", n.At(i).Obj().Name(), ocs, ncs)
		case cChanged:
			d.emit(path, k, KindConstraint, false, "type parameter %s: constraint changed: %s -> %s", n.At(i).Obj().Name(), ocs, ncs)
		case cLooser:
			d.emit(path, k, KindLoosened, true, "type parameter %s: constraint loosened: %s -> %s", n.At(i).Obj().Name(), ocs, ncs)
		}
	}
	return true
}

func tparamString(l *types.TypeParamList, q types.Qualifier) string {
	if l.Len() == 0 {
		return "none"
	}
	var parts []string
	for i := 0; i < l.Len(); i++ {
		tp := l.At(i)
		parts = append(parts, tp.Obj().Name()+" "+types.TypeString(tp.Constraint(), q))
	}
	return "[" + strings.Join(parts, ", ") + "]"
}

func (d *differ) signature(path, k string, o, n *types.Signature, q types.Qualifier) {
	var ob, nb strings.Builder
	writeSigKey(&ob, o)
	writeSigKey(&nb, n)
	if ob.String() != nb.String() {
		d.emit(path, k, KindSignature, false, "signature changed: %s -> %s", types.TypeString(o, q), types.TypeString(n, q))
	}
}

func (d *differ) constant(path, k string, o, n *types.Const, q types.Qualifier) {
	if typeKey(o.Type()) != typeKey(n.Type()) {
		d.emit(path, k, KindConstType, false, "constant type changed: %s -> %s", types.TypeString(o.Type(), q), types.TypeString(n.Type(), q))
	}
	if o.Val().ExactString() != n.Val().ExactString() {
		d.emit(path, k, KindConstValue, false, "constant value changed: %s -> %s", o.Val().ExactString(), n.Val().ExactString())
	}
}

func aliasParams(t *types.TypeName) *types.TypeParamList {
	if a, ok := t.Type().(*types.Alias); ok {
		return a.TypeParams()
	}
	return nil // go/types can represent a non-generic alias by its target
}

func (d *differ) typeDecl(path, k string, oo, no *apiObj, q types.Qualifier, quiet map[string]bool) {
	ot, nt := oo.Obj.(*types.TypeName), no.Obj.(*types.TypeName)
	switch {
	case ot.IsAlias() && nt.IsAlias():
		// Unalias drops the alias's own parameters, including constraints
		// and any parameters unused by the target.
		if !d.typeParams(path, k, aliasParams(ot), aliasParams(nt), q) {
			return
		}
		ou, nu := types.Unalias(ot.Type()), types.Unalias(nt.Type())
		if typeKey(ou) != typeKey(nu) {
			d.emit(path, k, KindAlias, false, "alias target changed: %s -> %s", types.TypeString(ou, q), types.TypeString(nu, q))
		}
		return
	case ot.IsAlias():
		d.emit(path, k, KindAlias, false, "alias of %s became a defined type (%s); it is no longer identical to %s",
			types.TypeString(types.Unalias(ot.Type()), q), typeKind(nt.Type().Underlying()), types.TypeString(types.Unalias(ot.Type()), q))
		return
	case nt.IsAlias():
		d.emit(path, k, KindAlias, false, "defined type became an alias of %s", types.TypeString(types.Unalias(nt.Type()), q))
		return
	}
	on, nn := ot.Type().(*types.Named), nt.Type().(*types.Named)
	if !d.typeParams(path, k, on.TypeParams(), nn.TypeParams(), q) {
		return
	}
	ou, nu := on.Underlying(), nn.Underlying()
	okind, nkind := typeKind(ou), typeKind(nu)
	if okind != nkind {
		d.emit(path, k, KindKind, false, "type kind changed: %s -> %s", okind, nkind)
		quiet[k] = true
		return
	}
	switch okind {
	case "struct":
		if comparableT(on) && !comparableT(nn) {
			d.emit(path, k, KindComparable, false, "struct is no longer comparable (== and map keys break)")
		}
	case "interface":
		// Compared method by method; an unexported method is not listed,
		// so check for one appearing here (#307).
		if !oo.Sealed && no.Sealed {
			d.emit(path, k, KindSealed, false, "interface became sealed (an unexported method, or one that names an internal type); types outside the module no longer implement it")
		}
	case "constraint interface":
		quiet[k] = true
		switch compareConstraint(ou, nu, nil) {
		case cTighter:
			d.emit(path, k, KindConstraint, false, "constraint tightened: %s -> %s", types.TypeString(ou, q), types.TypeString(nu, q))
		case cChanged:
			d.emit(path, k, KindConstraint, false, "constraint changed: %s -> %s", types.TypeString(ou, q), types.TypeString(nu, q))
		case cLooser:
			d.emit(path, k, KindLoosened, true, "constraint loosened: %s -> %s", types.TypeString(ou, q), types.TypeString(nu, q))
		}
	default:
		if typeKey(ou) != typeKey(nu) {
			d.emit(path, k, KindUnderlying, false, "underlying type changed: %s -> %s", types.TypeString(ou, q), types.TypeString(nu, q))
		}
	}
}

// typeKind names the category of an underlying type.
func typeKind(u types.Type) string {
	switch u := u.(type) {
	case *types.Struct:
		return "struct"
	case *types.Interface:
		if !u.IsMethodSet() {
			return "constraint interface"
		}
		return "interface"
	case *types.Pointer:
		return "pointer"
	case *types.Signature:
		return "func"
	case *types.Slice:
		return "slice"
	case *types.Array:
		return "array"
	case *types.Map:
		return "map"
	case *types.Chan:
		return "chan"
	case *types.Basic:
		return "basic"
	}
	return fmt.Sprintf("%T", u)
}

// describe writes an API entry for a message.
func describe(o *apiObj, q types.Qualifier) string {
	switch o.Kind {
	case kFunc, kVar:
		return types.ObjectString(o.Obj, q)
	case kConst:
		c := o.Obj.(*types.Const)
		return fmt.Sprintf("const %s %s = %s", c.Name(), types.TypeString(c.Type(), q), c.Val().ExactString())
	case kType:
		tn := o.Obj.(*types.TypeName)
		if tn.IsAlias() {
			return fmt.Sprintf("type %s = %s", tn.Name(), types.TypeString(types.Unalias(tn.Type()), q))
		}
		return fmt.Sprintf("type %s %s", tn.Name(), typeKind(tn.Type().Underlying()))
	case kMethod, kIMethod:
		return fmt.Sprintf("%s %s%s", o.Kind, o.Obj.Name(), strings.TrimPrefix(types.TypeString(o.Type, q), "func"))
	case kField:
		return fmt.Sprintf("field %s %s", o.Obj.Name(), types.TypeString(o.Type, q))
	}
	return o.Key
}

// mergeChanges merges per-platform changes that are identical apart from
// the platform, listing platforms in the order given.
func mergeChanges(perPlat [][]Change, plats []string) []Change {
	type mkey struct {
		pkg, ident, kind, msg string
		compat                bool
	}
	order := map[string]int{}
	for i, p := range plats {
		order[p] = i
	}
	idx := map[mkey]int{}
	var out []Change
	for _, cs := range perPlat {
		for _, c := range cs {
			k := mkey{c.Package, c.Ident, c.Kind, c.Message, c.Compatible}
			if i, ok := idx[k]; ok {
				out[i].Platforms = append(out[i].Platforms, c.Platforms...)
				continue
			}
			idx[k] = len(out)
			c.Platforms = append([]string(nil), c.Platforms...)
			out = append(out, c)
		}
	}
	for i := range out {
		sort.Slice(out[i].Platforms, func(a, b int) bool {
			return order[out[i].Platforms[a]] < order[out[i].Platforms[b]]
		})
	}
	return out
}

func sortedKeys[V any](m map[string]V) []string {
	out := make([]string, 0, len(m))
	for k := range m {
		out = append(out, k)
	}
	sort.Strings(out)
	return out
}
