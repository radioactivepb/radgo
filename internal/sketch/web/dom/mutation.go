package dom

import "weak"

// MutationType is a MutationRecord type.
type MutationType uint8

// Mutation record types. The zero value is invalid.
const (
	_ MutationType = iota
	MutationAttributes
	MutationCharacterData
	MutationChildList
)

// MutationRecord is a MutationRecord. Records are immutable once queued.
type MutationRecord struct {
	scriptSlot

	Type   MutationType
	Target *Node
	// Added and Removed are the childList nodes, in order.
	Added, Removed               []*Node
	PreviousSibling, NextSibling *Node
	// AttributeName and AttributeNamespace are set for attributes
	// records ("" namespace is null).
	AttributeName, AttributeNamespace string
	// OldValue is valid when HasOldValue is true (oldValue is not null).
	OldValue    string
	HasOldValue bool
}

// MutationObserverInit is the MutationObserverInit dictionary. Attributes
// and CharacterData are OptionalBool because their absence matters: the
// standard turns an absent attributes into true when attributeOldValue
// or attributeFilter is present.
type MutationObserverInit struct {
	ChildList             bool
	Attributes            OptionalBool
	CharacterData         OptionalBool
	Subtree               bool
	AttributeOldValue     OptionalBool
	CharacterDataOldValue OptionalBool
	// AttributeFilter is used when HasAttributeFilter is true; an empty
	// present filter matches no attribute.
	AttributeFilter    []string
	HasAttributeFilter bool
}

// MutationCallback is a MutationObserver callback. The bindings wrap
// the JS function; exceptions are reported by them.
type MutationCallback func(records []*MutationRecord, o *MutationObserver)

// MutationObserver is a MutationObserver. Observers belong to an
// [Agent]; records are delivered by [Agent.NotifyMutationObservers],
// normally from the mutation observer microtask. Records queue when a
// mutation algorithm runs ("queue a mutation record"), synchronously and
// in order; callbacks never run synchronously inside a mutation.
type MutationObserver struct {
	scriptSlot
	agent   *Agent
	cb      MutationCallback
	records []*MutationRecord
	// nodes is the standard's "node list": weak references, so an
	// observer held by script does not keep detached observed nodes alive.
	nodes []weak.Pointer[Node]
}

type registeredObserver struct {
	o         *MutationObserver
	opts      MutationObserverInit
	transient *registeredObserver // source registration for a transient one, else nil
}

// NewMutationObserver implements the MutationObserver constructor.
func (a *Agent) NewMutationObserver(cb MutationCallback) *MutationObserver {
	panic("unimplemented")
}

// Observe implements observe. It returns an *Error with Code
// [TypeError] (the bindings throw a TypeError) when, after the
// standard's defaulting, none of childList, attributes and
// characterData is true, when attributeOldValue or attributeFilter is
// present with attributes false, or when characterDataOldValue is
// present with characterData false. Observing the same node again
// replaces the options (and drops its transient registrations).
func (o *MutationObserver) Observe(target *Node, opts MutationObserverInit) error {
	panic("unimplemented")
}

// Disconnect implements disconnect: removes every registration and
// empties the record queue.
func (o *MutationObserver) Disconnect() { panic("unimplemented") }

// TakeRecords implements takeRecords.
func (o *MutationObserver) TakeRecords() []*MutationRecord { panic("unimplemented") }

// ChangeKind is the kind of a [Change].
type ChangeKind uint8

// Change kinds: the DOM Standard's hook points for live ranges and
// NodeIterator ("removing steps", "replace data", "split a Text node",
// normalize), plus attribute changes for observers that are not
// MutationObservers (accessibility, devtools).
const (
	_                 ChangeKind = iota
	ChangeInsert                 // Parent gained Count children starting at Index
	ChangeRemoving               // Node, child Index of Parent, is about to be removed (pre-removing steps)
	ChangeRemoved                // Node was removed from Parent at Index
	ChangeReplaceData            // Node's data: Count units at Offset replaced by Added units
	ChangeSplit                  // Node was split at Offset; New is the new Text node
	ChangeMerge                  // normalize: New's data was appended to Node, at Offset
	ChangeAttribute              // Element's attribute Namespace/Name changed (OldValue)
	ChangeAdopted                // Node (a subtree root) was adopted from OldDocument
)

// Change describes one primitive DOM change. It is passed by pointer and
// valid only during the hook call.
type Change struct {
	Kind          ChangeKind
	Node, Parent  *Node
	New           *Node
	Index, Count  int
	Offset, Added int // UTF-16 code units
	Namespace     string
	Name          string
	OldValue      string
	HasOldValue   bool
	OldDocument   *Document
}

// ChangeHook receives every primitive change of a document,
// synchronously, after the change (before, for ChangeRemoving). It must
// not mutate the tree. Live ranges (later), NodeIterator, the
// accessibility tree and devtools use it.
type ChangeHook func(c *Change)

type changeHook struct {
	id int
	fn ChangeHook
}

// AddChangeHook registers h for d and returns a function that removes
// it. Hooks run in registration order.
func (d *Document) AddChangeHook(h ChangeHook) (remove func()) { panic("unimplemented") }
