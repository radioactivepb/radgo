// Package js runs JavaScript (ECMAScript 2026) inside a Go program. It is
// radlib's own engine: a bytecode interpreter in pure Go, with limits for
// hostile code and an embedding API built for web browsers.
//
// EXPERIMENTAL, WORK IN PROGRESS: unimplemented API sketch; function bodies panic or return an error until built, so do not use it in applications.
//
// # Status
//
// Experimental. This is an API sketch: every exported identifier is
// documented, and the bodies panic with "unimplemented". DESIGN.md in this
// directory holds the design under review. Nothing here runs JavaScript
// yet.
//
// # When to use it
//
// Use js to:
//   - run scripts or modules from users or web pages, with bounded CPU,
//     memory and stack (see Limits);
//   - give scripts access to Go functions and Go objects;
//   - build a browser: the API has what WebIDL bindings need (platform
//     objects with stable identity, indexed and named properties, a
//     WindowProxy, host-driven jobs and module loading).
//
// Do not use it:
//   - for CPU-heavy JavaScript where speed matters. There is no JIT, so
//     expect interpreter speed;
//   - for Node.js programs. There is no require, fs, process or npm.
//     Scripts see only ECMAScript built-ins and what the host defines;
//   - to read or write JSON from Go (use encoding/json), or to parse
//     JavaScript without running it (use script/js/parser);
//   - for TypeScript, or for Intl, Temporal and stage 3 proposals, which
//     are not in the first release.
//
// # Quick start
//
// Make an agent and a realm, expose a Go function, run a script, and
// handle the exception it throws:
//
//	agent, err := js.NewAgent(js.AgentOptions{}) // default limits
//	if err != nil {
//		return err
//	}
//	realm, err := agent.NewRealm(js.RealmOptions{})
//	if err != nil {
//		return err
//	}
//
//	// add(a, b) in Go. Arguments are converted with the realm's ToNumber,
//	// which may run script (valueOf), so it returns an error.
//	add, err := realm.NewFunction(js.FunctionSpec{
//		Name:   "add",
//		Length: 2,
//		Call: func(c *js.Call) (js.Value, error) {
//			a, err := c.Realm().ToNumber(c.Arg(0))
//			if err != nil {
//				return js.Value{}, err
//			}
//			b, err := c.Realm().ToNumber(c.Arg(1))
//			if err != nil {
//				return js.Value{}, err
//			}
//			return js.Number(a + b), nil
//		},
//	})
//	if err != nil {
//		return err
//	}
//	if _, err := realm.Set(realm.GlobalObject(), js.Key("add"), add.Value()); err != nil {
//		return err
//	}
//
//	v, err := realm.Eval(`add(1, 2)`, "sum.js")
//	if err != nil {
//		return err
//	}
//	n, _ := v.AsNumber() // 3
//
//	_, err = realm.Eval(`throw new TypeError("no")`, "fail.js")
//	var exc *js.Exception
//	if errors.As(err, &exc) {
//		fmt.Println(exc) // "TypeError: no", made without running script
//	}
//
// To throw from Go, a native returns c.Realm().ThrowError(js.ErrorKindType,
// "message"), or js.Throw(v) for any value.
//
// # Agents and realms
//
// This section is the canonical description of these two concepts. Other
// packages (web/dom, web/eventloop, the bindings) link here.
//
// An [Agent] is one thread of JavaScript execution, as ECMA-262 §9.7
// defines it. It holds the frame stack, the job queue, the limits, the
// symbol registry and the interrupt flag. An HTML "similar-origin window
// agent" (web/dom's Agent) pairs with exactly one js.Agent.
//
// A [Realm] is one global environment inside an agent: its own global
// object, its own built-in objects (each realm has its own Array and
// Object.prototype) and its own global variables. A browser makes one
// realm per Window (per document, iframe or worker). Realms of one agent
// can hold each other's objects, as same-origin frames do.
//
// Every [Object], [Class], [Module], [Job] and heap-backed [Value]
// belongs to exactly one agent. Passing one to another agent fails with
// [ErrWrongAgent]. Objects, realms and agents have no Close: they are
// garbage-collected when unreachable, like any Go value. A running agent
// is stopped with [Agent.Interrupt].
//
// Code is compiled without a realm. [CompileScript] and [CompileModule]
// return an immutable [Script] or [ModuleSource] that any number of
// realms and agents may run, so a host can cache compiled code.
//
// # Concurrency
//
// An agent is used by one goroutine at a time: the agent goroutine. A
// browser uses the goroutine of its event loop (web/eventloop). Unless a
// doc comment says otherwise, every function and method in this package
// that takes or returns agent-owned values may only be called on that
// goroutine. An agent may move to another goroutine only with a
// happens-before edge, such as a channel send.
//
// These are safe from any goroutine:
//   - [Agent.Interrupt] and [Agent.Interrupted];
//   - [CompileScript] and [CompileModule], and the *Script and
//     *ModuleSource values they return;
//   - [NewInterface] and *Interface;
//   - Values of kind undefined, null, boolean, number and BigInt.
//
// Natives, host hooks and every callback the engine makes run on the
// agent goroutine, except AgentOptions.Wake.
//
// # Errors and termination
//
// Every operation that may run JavaScript returns an error:
//   - [*Exception]: a JavaScript throw. Script could have caught it; Go
//     sees it when nothing did.
//   - [ErrStepLimit], [ErrInterrupted]: the entry was stopped. Script
//     cannot catch these, and no finally block runs. The agent stays
//     usable.
//   - [ErrOutOfMemory], [*InternalError]: the agent is dead. Every later
//     call returns the same error.
//   - [*HostError]: a native returned an error that is neither of the
//     above. The entry is stopped, and the error text is never shown to
//     script.
//
// A native that calls back into JavaScript and gets a termination error
// must return it unchanged ([IsTermination]).
//
// # Jobs and the event loop
//
// Promise reactions and FinalizationRegistry callbacks run as jobs, and
// the host decides when. A browser sets [HostHooks.EnqueuePromiseJob] and
// queues each [Job] on its event loop's microtask queue. web/eventloop's
// Loop.QueueMicrotask does that, and its checkpoint calls
// [Agent.ClearKeptObjects]. A simple embedder leaves the hooks nil and
// calls [Agent.RunJobs] after each Eval. Nothing runs jobs behind the
// host's back.
//
// # Limits
//
// [Limits] bound steps (units of interpreter work, per entry), heap bytes
// (per agent, cumulative) and call depth (frames). The zero Limits gives
// finite defaults, never "unlimited". Wall-clock time is bounded by
// [Agent.Interrupt], for example through [Agent.InterruptAfter].
//
// # Wrapper identity
//
// This section is the canonical description of the wrapper slot. web/dom
// links here.
//
// A Go object that script sees, such as a DOM node, has exactly one
// JavaScript object (its wrapper) for its whole life, so `node === node`
// holds and properties that script adds to it (expandos) are kept. The
// wrapper is stored on the Go object itself through [Wrappable]
// (ScriptWrapper and SetScriptWrapper), not in a map in the realm, and
// [Realm.Wrap] makes it on first use. The slot is set once and never
// replaced, so adoption into another document keeps the same wrapper. The
// Go object and its wrapper reference each other, and Go's garbage
// collector frees both together. See [Wrappable] for the full contract.
//
// # WebIDL bindings
//
// [Interface], [ClassSpec], [Class], [ExoticHooks], [HostData] and [This]
// carry the WebIDL rules (brand checks, constructors, indexed and named
// properties, [LegacyUnforgeable], [Global]), so generated bindings stay
// thin. A ClassSpec is plain data and can be generated as a package
// variable.
//
// # Conventions
//
//   - Strings crossing the API are Go strings in WTF-8: UTF-8 that may
//     also encode the lone surrogates JavaScript strings can hold. Lengths
//     and offsets seen by script count UTF-16 code units.
//   - A nil *Object stands for null (prototypes, Get and Set results).
//   - Zero values fail closed. The zero [PropertyKey] is invalid, the zero
//     [Value] is undefined, and a zero options struct means documented
//     safe defaults.
package js
