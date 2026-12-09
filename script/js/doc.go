// Package js is radlib's ECMAScript engine: a bytecode interpreter in pure
// Go for the ES2026 language and built-ins, with an embedding API for
// browsers (WebIDL bindings, DOM wrappers, a host-driven job queue) and
// limits for hostile code.
//
// # Status
//
// Experimental. This is an API sketch: exported identifiers are documented
// and every body panics with "unimplemented". DESIGN.md in this directory
// states the design under review. Nothing here runs JavaScript yet.
//
// # Model
//
// An [Agent] is one ECMAScript agent: an execution thread with its own
// frame stack, job queue, limits and symbol registry. It owns one or more
// [Realm] values, each with its own global object and intrinsics. Every
// [Object], [Module], [Class] and heap-backed [Value] belongs to exactly
// one agent.
//
// Code is compiled without a realm: [CompileScript] and [CompileModule]
// return immutable [Script] and [ModuleSource] values that any number of
// realms and agents may run, from any goroutine.
//
// # Concurrency
//
// An agent is used by one goroutine at a time. Nothing it owns may be
// touched from another goroutine while it is in use, and handing an agent
// to another goroutine needs a happens-before edge (a channel send, a
// mutex). The only methods that may be called from any goroutine at any
// time are [Agent.Interrupt] and [Agent.Interrupted]. Package-level
// compile functions, [Script], [ModuleSource] and [Interface] are safe for
// concurrent use.
//
// # Errors
//
// Every operation that can run JavaScript returns an error. A JavaScript
// throw is an [*Exception] holding the thrown value. Termination (the step
// budget, [Agent.Interrupt], memory) is one of the sentinel errors below
// and cannot be caught by script. Native functions return errors too and
// never panic: see [NativeFunc].
package js
