package js

// Job is one queued ECMAScript job: a promise reaction, a
// promise-resolve-thenable job, a FinalizationRegistry cleanup or an
// Atomics.waitAsync timeout. The engine makes jobs and hands them to the
// HostHooks.Enqueue* hooks, or keeps them on its own queue (see
// Agent.RunJobs). The zero Job is not usable.
//
// A Job belongs to its agent and is used on the agent goroutine. It holds
// the values it needs, so an unrun Job keeps them alive; dropping it
// without running it is allowed (HTML does so for documents that are not
// fully active) and simply never runs it.
type Job struct {
	_ [0]func()
}

// Realm returns the job's realm (the realm argument of
// HostEnqueuePromiseJob), or nil when the spec gives none (a reaction
// whose handler is not a function, or a revoked Proxy). HTML uses it to
// find the settings object for "prepare to run script".
func (j *Job) Realm() *Realm { panic("unimplemented") }

// Run runs the job as an outermost entry with its own step budget. It
// returns nil or a termination error; script exceptions are handled
// inside the job (they reject a promise or are reported to the host
// through the promise rejection tracker). Run may be called once: later
// calls return ErrJobDone. It returns ErrAgentBusy if JavaScript is
// running, since jobs run only on an empty execution context stack.
// Agent goroutine only.
func (j *Job) Run() error { panic("unimplemented") }
