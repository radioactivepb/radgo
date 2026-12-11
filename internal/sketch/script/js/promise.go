package js

// PromiseState is a promise's [[PromiseState]].
type PromiseState uint8

// Promise states.
const (
	PromisePending PromiseState = iota
	PromiseFulfilled
	PromiseRejected
)

// PromiseResolvers is a promise made from Go with its resolving functions
// (NewPromiseCapability(%Promise%)), for host APIs that return promises
// (WebIDL "a new promise"). Holding it keeps the promise alive. Agent
// goroutine only. The zero value is not usable: make it with
// Realm.NewPromise.
type PromiseResolvers struct {
	Promise *Object

	resolve, reject *Object
}

// NewPromise returns a new pending promise of r with its resolvers.
func (r *Realm) NewPromise() *PromiseResolvers { panic("unimplemented") }

// Resolve calls the resolve function with v. A thenable v is followed
// through a NewPromiseResolveThenableJob, as in script. After the first
// Resolve or Reject, both do nothing. Agent goroutine only: a host that
// learns the result elsewhere (a fetch) queues a task first. The error is
// only for termination.
func (p *PromiseResolvers) Resolve(v Value) error { panic("unimplemented") }

// Reject calls the reject function with v. As Resolve.
func (p *PromiseResolvers) Reject(v Value) error { panic("unimplemented") }

// PromiseResolve is %Promise%.resolve(v) of r (WebIDL "a promise resolved
// with").
func (r *Realm) PromiseResolve(v Value) (*Object, error) { panic("unimplemented") }

// Then is WebIDL "react to a promise": PerformPromiseThen on p with
// native reactions, returning the derived promise. A nil reaction passes
// the value or reason through. A reaction's *Exception rejects the derived
// promise. Reactions run as jobs.
func (r *Realm) Then(p *Object, onFulfilled, onRejected func(c *Call, v Value) (Value, error)) (*Object, error) {
	panic("unimplemented")
}

// MarkPromiseHandled sets [[PromiseIsHandled]] (WebIDL "mark as
// handled"), without telling the rejection tracker.
func (r *Realm) MarkPromiseHandled(p *Object) error { panic("unimplemented") }

// PromiseStateOf returns p's state and its result (undefined while
// pending). ok is false if p is not a promise. It never runs JavaScript.
func PromiseStateOf(p *Object) (state PromiseState, result Value, ok bool) { panic("unimplemented") }
