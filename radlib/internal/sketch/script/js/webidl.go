package js

// Interface is a WebIDL interface identity, independent of realms and
// agents. Brand checks compare interfaces, never Go types: an object
// implements I if its class's interface is I or inherits from I, in any
// realm (a node from an iframe passed to a method of the parent's
// Node.prototype passes).
//
// Interfaces are made once, usually as package variables of the
// (generated) bindings, and are immutable and safe for concurrent use. The
// zero Interface is not usable: DefineClass rejects it and Inherits
// reports false for it.
type Interface struct {
	name   string
	parent *Interface
	chain  []*Interface // chain[i] is the ancestor at depth i; chain[len-1] is the interface itself
}

// NewInterface returns an interface named name inheriting from parent
// (nil for none). Depth is not limited, but WebIDL chains are short.
func NewInterface(name string, parent *Interface) *Interface {
	i := &Interface{name: name, parent: parent}
	if parent != nil {
		i.chain = append(i.chain, parent.chain...)
	}
	i.chain = append(i.chain, i)
	return i
}

// Name returns the interface name.
func (i *Interface) Name() string { return i.name }

// Parent returns the inherited interface, or nil.
func (i *Interface) Parent() *Interface { return i.parent }

// Inherits reports whether i is other or inherits from it. It is O(1).
// A nil other gives false.
func (i *Interface) Inherits(other *Interface) bool {
	if i == nil || other == nil {
		return false
	}
	d := len(other.chain) - 1
	return d >= 0 && d < len(i.chain) && i.chain[d] == other
}

// MethodSpec is a regular or static operation. Exactly one of Name and
// Symbol must be set and Fn must be non-nil, or DefineClass fails; so the
// zero MethodSpec is rejected.
type MethodSpec struct {
	Name   string
	Symbol WellKnown // instead of Name, e.g. SymIterator for iterable<>
	Length int
	Fn     NativeFunc
}

// AttributeSpec is an attribute: an accessor property. Exactly one of
// Name and Symbol and a non-nil Get are required, as for MethodSpec. [PutForwards],
// [Replaceable] and [LegacyLenientThis] are written into Get and Set by
// the bindings.
type AttributeSpec struct {
	Name   string
	Symbol WellKnown
	Get    NativeFunc
	Set    NativeFunc // nil: readonly (the setter is undefined)
}

// ConstantSpec is a constant: a read-only, non-configurable data property
// on both the interface object and the prototype. Name is required.
type ConstantSpec struct {
	Name  string
	Value Value // a primitive; objects are rejected by DefineClass
}

// ClassSpec describes one interface's JavaScript objects per WebIDL
// §3.7 ("interface object", "interface prototype object", members). It is
// plain data with no realm or agent in it, so generated bindings can keep
// one as a package variable and define it in every realm. It must not be
// changed after its first DefineClass.
type ClassSpec struct {
	Interface *Interface // required

	// Construct runs for new I(...); Call.NewTarget is set. Create the
	// instance with Realm.NewPlatformObject so subclassing works. nil: the
	// interface object throws TypeError ("Illegal constructor") for both
	// [[Call]] and [[Construct]].
	Construct NativeFunc
	Length    int // the interface object's "length"

	Methods    []MethodSpec    // on the prototype, enumerable, writable, configurable
	Attributes []AttributeSpec // on the prototype, enumerable, configurable
	Constants  []ConstantSpec

	StaticMethods    []MethodSpec
	StaticAttributes []AttributeSpec

	// Unforgeable members ([LegacyUnforgeable]) become own,
	// non-configurable properties of every instance. The engine builds
	// them into the instance's initial shape, so they cost one shape per
	// class and realm, not one define per instance.
	UnforgeableMethods    []MethodSpec
	UnforgeableAttributes []AttributeSpec

	// Exotic makes instances legacy platform objects with indexed and/or
	// named properties (WebIDL §3.9). nil: ordinary instances.
	Exotic *ExoticHooks

	// Global marks a [Global] interface (Window): members go on the
	// instance, the instance's [[SetPrototypeOf]] is immutable, and it may
	// be the global object of RealmOptions.CreateGlobal.
	Global bool
	// NamedProperties, for a [Global] interface with a named getter, makes
	// the named properties object (WebIDL §3.7.4, HTML's
	// WindowProperties) between the prototype and the parent prototype.
	NamedProperties *ExoticHooks

	// IsHTMLDDA gives instances [[IsHTMLDDA]] (document.all): typeof is
	// "undefined", ToBoolean is false, == null and == undefined are true.
	IsHTMLDDA bool
	// LegacyCaller makes instances callable ([LegacyCallable];
	// HTMLAllCollection).
	LegacyCaller NativeFunc

	// CrossOrigin, for Window and Location, applies HTML 7.2.3's
	// cross-origin [[GetOwnProperty]], [[Get]], [[Set]], [[Delete]],
	// [[DefineOwnProperty]] and [[OwnPropertyKeys]] when SameOrigin says
	// so. nil: no cross-origin checks.
	CrossOrigin *CrossOriginSpec
}

// ExoticHooks supply a legacy platform object's supported indices and
// names. The engine implements WebIDL's [[GetOwnProperty]], [[Set]],
// [[DefineOwnProperty]], [[Delete]], [[PreventExtensions]] and
// [[OwnPropertyKeys]] from them, so the bindings never reimplement those
// algorithms. Hooks run on the agent goroutine with r as the current realm
// and may return an *Exception. The zero ExoticHooks has no indexed or
// named properties, the same as a nil *ExoticHooks.
type ExoticHooks struct {
	// Length gives the supported property indices 0..Length-1, and
	// Item returns the indexed getter's value for one of them. Both nil:
	// no indexed properties.
	Length func(r *Realm, self *Object) (uint32, error)
	Item   func(r *Realm, self *Object, index uint32) (Value, error)
	// SetItem is the indexed setter; nil means none.
	SetItem func(r *Realm, self *Object, index uint32, v Value) error

	// Names returns the supported property names in order, and Named
	// the named getter's value for one (ok false if not supported, which
	// lets the hook skip a Names call). Both nil: no named properties.
	Names func(r *Realm, self *Object) ([]string, error)
	Named func(r *Realm, self *Object, name string) (v Value, ok bool, err error)
	// SetNamed and DeleteNamed are the named setter and deleter; nil
	// means none.
	SetNamed    func(r *Realm, self *Object, name string, v Value) error
	DeleteNamed func(r *Realm, self *Object, name string) (deleted bool, err error)

	// OverrideBuiltins is [LegacyOverrideBuiltIns]; UnenumerableNames is
	// [LegacyUnenumerableNamedProperties].
	OverrideBuiltins  bool
	UnenumerableNames bool
}

// CrossOriginSpec is the cross-origin behaviour of Window and Location.
// SameOrigin is required; DefineClass rejects a spec without it.
type CrossOriginSpec struct {
	// Properties is CrossOriginProperties: the members visible across
	// origins.
	Properties []CrossOriginProperty
	// SameOrigin is IsPlatformObjectSameOrigin(self) for the current
	// realm. Required.
	SameOrigin func(current *Realm, self *Object) bool
}

// CrossOriginProperty is one entry of CrossOriginProperties.
type CrossOriginProperty struct {
	Name           string
	NeedsGet       bool
	NeedsSet       bool
	IsMethodOrAttr bool // false for Window's indexed/named child browsing contexts
}

// Class is an interface defined in one realm: its interface object and
// prototype object. It lives as long as its realm and follows the agent
// rule. The zero Class is not usable.
type Class struct {
	_ [0]func()
}

// DefineClass defines spec in r and returns its class. The parent
// interface's class must already be defined in r. The interface object is
// not put on the global object: the bindings do that, usually with
// DefineLazyProperty, to respect [Exposed] and keep realms cheap. It
// returns an error for a second definition of the same interface, a
// missing parent, or an invalid spec.
func (r *Realm) DefineClass(spec *ClassSpec) (*Class, error) { panic("unimplemented") }

// ClassOf returns the class of iface in r, or nil if not defined.
func (r *Realm) ClassOf(iface *Interface) *Class { panic("unimplemented") }

// Interface returns the class's interface.
func (c *Class) Interface() *Interface { panic("unimplemented") }

// Realm returns the class's realm.
func (c *Class) Realm() *Realm { panic("unimplemented") }

// Constructor returns the interface object.
func (c *Class) Constructor() *Object { panic("unimplemented") }

// Prototype returns the interface prototype object.
func (c *Class) Prototype() *Object { panic("unimplemented") }

// NewPlatformObject creates an instance of cls holding data as its host
// data. The prototype comes from newTarget (GetPrototypeFromConstructor,
// with cls's prototype as the fallback), so class X extends HTMLElement
// works; a nil newTarget means cls's own prototype. It does not touch any
// wrapper slot: use Wrap for objects with identity.
func (r *Realm) NewPlatformObject(cls *Class, newTarget *Object, data any) (*Object, error) {
	panic("unimplemented")
}

// Wrappable is a Go object with a JS wrapper slot: one wrapper per Go
// object for its whole life, holding expandos. web/dom's Node, Event,
// NodeList, HTMLCollection, TokenList, NamedNodeMap, MutationObserver,
// MutationRecord and AbortSignal implement it with an unexported embedded
// slot, without importing this package.
//
// The contract (agreed with the web/dom sketch):
//   - The slot holds nil or a *js.Object made by Wrap; web/dom treats it
//     as opaque.
//   - SetScriptWrapper panics on nil and when the slot already holds a
//     different value; setting the same value again does nothing. Wrap
//     reads the slot first, so it never sets twice.
//   - Nothing clears or replaces the slot: adoption, moves between
//     documents or realms, and removal leave it. document.adoptNode(n)
//     === n holds.
//   - The node holds its wrapper strongly and the wrapper holds the node;
//     Go's GC collects the cycle. There is no realm-side map.
//   - The slot is used on the DOM's owning goroutine, which is the
//     agent's goroutine; it is not synchronised.
type Wrappable interface {
	ScriptWrapper() any
	SetScriptWrapper(w any)
}

// Wrap returns w's wrapper: the object in its slot, or, if the slot is
// empty, a new instance of cls (with cls's prototype) stored into the
// slot. cls must be a class of r. The caller picks cls (the most derived
// interface) and r (the object's relevant realm, e.g. its node
// document's). An existing wrapper is returned as is, whatever cls or r
// is passed: identity wins.
//
// It returns ErrWrongAgent if the slot holds an object of another agent,
// and an error if cls is not a class of r or the slot holds anything that
// is not a *Object (fail closed: a corrupt slot is never overwritten).
func (r *Realm) Wrap(cls *Class, w Wrappable) (*Object, error) { panic("unimplemented") }

// HostData returns the host data of a platform object v and true if v is
// an object whose class's interface inherits iface (a brand check along
// the interface chain) and whose data is a T. A WindowProxy is looked
// through to its Window. Anything else gives the zero T and false; it
// never runs JavaScript.
func HostData[T any](v Value, iface *Interface) (T, bool) { panic("unimplemented") }

// This implements the this-value steps of WebIDL operations and
// attribute getters and setters: undefined or null becomes the global
// object of c's realm, a WindowProxy becomes its Window, and a value that
// fails the brand check of iface throws TypeError from c's realm.
func This[T any](c *Call, iface *Interface) (T, error) { panic("unimplemented") }
