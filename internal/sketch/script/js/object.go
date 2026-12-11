package js

// Object is an ECMAScript object: ordinary, a function, an exotic object
// (Array, Proxy, TypedArray, String, arguments, module namespace, bound
// function), or a platform object made from a Class. It belongs to one
// agent. Only the agent creates objects; the zero Object is not usable.
//
// Operations that can run JavaScript are methods of Realm, which supplies
// the current realm; see Realm. An object is garbage-collected when
// unreachable; objects reachable from a live wrapper slot (Wrappable) live
// as long as that Go object. All methods follow the agent rule.
type Object struct {
	_ [0]func()
}

// Value returns o as a Value. A nil o gives null, the Go mapping of "no
// object" used throughout this package (prototypes, Get and Set).
func (o *Object) Value() Value { panic("unimplemented") }

// IsCallable reports whether o has [[Call]].
func (o *Object) IsCallable() bool { panic("unimplemented") }

// IsConstructor reports whether o has [[Construct]].
func (o *Object) IsConstructor() bool { panic("unimplemented") }

// IsArray reports whether o is an Array exotic object. Unlike the spec's
// IsArray it does not look through a Proxy, so it never throws.
func (o *Object) IsArray() bool { panic("unimplemented") }

// Class returns the Class o was made from, or nil if o is not a platform
// object.
func (o *Object) Class() *Class { panic("unimplemented") }

// Attr is a set of property attributes. The zero Attr is none of them:
// non-writable, non-enumerable, non-configurable.
type Attr uint8

// Property attributes.
const (
	Writable Attr = 1 << iota
	Enumerable
	Configurable

	// AttrsDefault is what assignment and CreateDataProperty give a new
	// property: writable, enumerable, configurable.
	AttrsDefault = Writable | Enumerable | Configurable
	// AttrsBuiltin is what ECMA-262 and WebIDL give methods and
	// accessors: writable (data only) and configurable, not enumerable.
	// WebIDL members are enumerable; ClassSpec handles that.
	AttrsBuiltin = Writable | Configurable
)

// Field records which fields of a PropertyDescriptor are present. The zero
// Field is none.
type Field uint8

// Descriptor fields.
const (
	HasValue Field = 1 << iota
	HasWritable
	HasGet
	HasSet
	HasEnumerable
	HasConfigurable
)

// PropertyDescriptor is the spec's Property Descriptor. Fields says which
// fields are present; an absent field keeps its current value in
// DefineOwnProperty, or the spec default (undefined, false) for a new
// property.
//
// The zero value is the empty descriptor. Defining it on a new key makes
// a non-writable, non-enumerable, non-configurable data property holding
// undefined, which is the spec's default and fails closed.
type PropertyDescriptor struct {
	Value  Value
	Get    Value // undefined or a callable object
	Set    Value // undefined or a callable object
	Attrs  Attr  // the true ones among Writable, Enumerable, Configurable
	Fields Field
}

// DataDescriptor returns a complete data descriptor.
func DataDescriptor(v Value, attrs Attr) PropertyDescriptor {
	return PropertyDescriptor{Value: v, Attrs: attrs, Fields: HasValue | HasWritable | HasEnumerable | HasConfigurable}
}

// AccessorDescriptor returns a complete accessor descriptor; a nil get
// or set is undefined. Writable in attrs is ignored.
func AccessorDescriptor(get, set *Object, attrs Attr) PropertyDescriptor {
	panic("unimplemented")
}

// IsAccessor reports whether d has Get or Set.
func (d PropertyDescriptor) IsAccessor() bool { return d.Fields&(HasGet|HasSet) != 0 }

// IsData reports whether d has Value or Writable.
func (d PropertyDescriptor) IsData() bool { return d.Fields&(HasValue|HasWritable) != 0 }

// --- Objects from Go.

// NewObject returns a new ordinary object whose prototype is
// %Object.prototype% of r.
func (r *Realm) NewObject() *Object { panic("unimplemented") }

// NewObjectWithProto returns a new ordinary object with prototype proto;
// nil gives a null prototype. It returns ErrWrongAgent if proto belongs to
// another agent.
func (r *Realm) NewObjectWithProto(proto *Object) (*Object, error) { panic("unimplemented") }

// NewArray returns a new Array of r holding a copy of vals.
func (r *Realm) NewArray(vals ...Value) (*Object, error) { panic("unimplemented") }

// GetPrototypeFromConstructor is the spec's GetPrototypeFromConstructor:
// newTarget's "prototype" if it is an object, else fallback from
// newTarget's realm. Constructors written in Go use it for subclassing.
func (r *Realm) GetPrototypeFromConstructor(newTarget *Object, fallback IntrinsicID) (*Object, error) {
	panic("unimplemented")
}

// FunctionRealm is GetFunctionRealm. A revoked Proxy throws TypeError.
func (r *Realm) FunctionRealm(f *Object) (*Realm, error) { panic("unimplemented") }

// --- Internal methods and the operations built on them. Every one
// returns ErrNilObject for a nil object, ErrInvalidKey for the zero key
// and ErrWrongAgent for an object of another agent.

// GetPrototypeOf is o.[[GetPrototypeOf]](). A nil result is null.
func (r *Realm) GetPrototypeOf(o *Object) (*Object, error) { panic("unimplemented") }

// SetPrototypeOf is o.[[SetPrototypeOf]](proto); false means refused.
func (r *Realm) SetPrototypeOf(o, proto *Object) (bool, error) { panic("unimplemented") }

// IsExtensible is o.[[IsExtensible]]().
func (r *Realm) IsExtensible(o *Object) (bool, error) { panic("unimplemented") }

// PreventExtensions is o.[[PreventExtensions]]().
func (r *Realm) PreventExtensions(o *Object) (bool, error) { panic("unimplemented") }

// GetOwnProperty is o.[[GetOwnProperty]](k). ok is false if there is no
// such own property.
func (r *Realm) GetOwnProperty(o *Object, k PropertyKey) (d PropertyDescriptor, ok bool, err error) {
	panic("unimplemented")
}

// DefineOwnProperty is o.[[DefineOwnProperty]](k, d); false means
// refused (DefinePropertyOrThrow would throw).
func (r *Realm) DefineOwnProperty(o *Object, k PropertyKey, d PropertyDescriptor) (bool, error) {
	panic("unimplemented")
}

// DefineLazyProperty defines a data property whose value is made by init
// on first observation by [[Get]], [[GetOwnProperty]], [[Set]] or
// [[DefineOwnProperty]] on that key (OwnPropertyKeys lists the key
// without making the value). It is observably the same as defining the value now:
// script cannot tell, except through init's own side effects. init must
// not run JavaScript; a call into JavaScript from init fails with a
// TypeError. Hosts use it for the hundreds of interface objects
// on a Window. If init fails the property holds undefined and the error is
// returned from the operation that observed it. It returns false if the
// property could not be defined (the key exists and is not configurable,
// or o is not extensible).
func (r *Realm) DefineLazyProperty(o *Object, k PropertyKey, attrs Attr, init func() (Value, error)) (bool, error) {
	panic("unimplemented")
}

// HasProperty is o.[[HasProperty]](k).
func (r *Realm) HasProperty(o *Object, k PropertyKey) (bool, error) { panic("unimplemented") }

// HasOwnProperty is the spec's HasOwnProperty.
func (r *Realm) HasOwnProperty(o *Object, k PropertyKey) (bool, error) { panic("unimplemented") }

// Get is o.[[Get]](k, o).
func (r *Realm) Get(o *Object, k PropertyKey) (Value, error) { panic("unimplemented") }

// GetV is the spec's GetV: property lookup on any value, using the
// wrapper prototype for primitives. undefined and null throw TypeError.
func (r *Realm) GetV(v Value, k PropertyKey) (Value, error) { panic("unimplemented") }

// Set is o.[[Set]](k, v, o); false means refused (strict code would throw).
func (r *Realm) Set(o *Object, k PropertyKey, v Value) (bool, error) { panic("unimplemented") }

// CreateDataProperty is the spec's CreateDataProperty.
func (r *Realm) CreateDataProperty(o *Object, k PropertyKey, v Value) (bool, error) {
	panic("unimplemented")
}

// Delete is o.[[Delete]](k).
func (r *Realm) Delete(o *Object, k PropertyKey) (bool, error) { panic("unimplemented") }

// OwnKeys is o.[[OwnPropertyKeys]](), in spec order.
func (r *Realm) OwnKeys(o *Object) ([]PropertyKey, error) { panic("unimplemented") }

// Call is the spec's Call(f, this, args). A non-callable f throws
// TypeError. args is not retained.
func (r *Realm) Call(f, this Value, args ...Value) (Value, error) { panic("unimplemented") }

// Construct is the spec's Construct(f, args, newTarget). A nil newTarget
// means f.
func (r *Realm) Construct(f *Object, args []Value, newTarget *Object) (*Object, error) {
	panic("unimplemented")
}

// Invoke is the spec's Invoke: GetV(v, k) then Call.
func (r *Realm) Invoke(v Value, k PropertyKey, args ...Value) (Value, error) { panic("unimplemented") }
