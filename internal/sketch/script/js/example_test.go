package js_test

// The examples below are compile-checked now. They have no "// Output:"
// lines yet, because the engine is a sketch and its bodies panic; the
// first implementation branch that makes them run adds the Output lines,
// which turns them into tests.

import (
	"errors"
	"fmt"
	"time"

	"git.radon.win/radon/radlib-go/v2/internal/sketch/script/js"
)

// Example embeds the engine, exposes a Go function, runs a script and
// handles an exception.
func Example() {
	agent, err := js.NewAgent(js.AgentOptions{})
	if err != nil {
		fmt.Println(err)
		return
	}
	realm, err := agent.NewRealm(js.RealmOptions{})
	if err != nil {
		fmt.Println(err)
		return
	}

	add, err := realm.NewFunction(js.FunctionSpec{
		Name:   "add",
		Length: 2,
		Call: func(c *js.Call) (js.Value, error) {
			a, err := c.Realm().ToNumber(c.Arg(0))
			if err != nil {
				return js.Value{}, err
			}
			b, err := c.Realm().ToNumber(c.Arg(1))
			if err != nil {
				return js.Value{}, err
			}
			return js.Number(a + b), nil
		},
	})
	if err != nil {
		fmt.Println(err)
		return
	}
	if _, err := realm.Set(realm.GlobalObject(), js.Key("add"), add.Value()); err != nil {
		fmt.Println(err)
		return
	}

	v, err := realm.Eval(`add(1, 2)`, "sum.js")
	if err != nil {
		fmt.Println(err)
		return
	}
	n, _ := v.AsNumber()
	fmt.Println(n)

	_, err = realm.Eval(`throw new TypeError("no")`, "fail.js")
	var exc *js.Exception
	if errors.As(err, &exc) {
		fmt.Println(exc)
	}
	// Planned output:
	// 3
	// TypeError: no
}

// ExampleAgent_InterruptAfter bounds a script by wall-clock time and
// tells termination apart from a script error.
func ExampleAgent_InterruptAfter() {
	agent, _ := js.NewAgent(js.AgentOptions{Limits: js.Limits{Steps: js.NoLimit}})
	realm, _ := agent.NewRealm(js.RealmOptions{})

	stop := agent.InterruptAfter(100 * time.Millisecond)
	_, err := realm.Eval(`for (;;) {}`, "loop.js")
	stop()

	switch {
	case errors.Is(err, js.ErrInterrupted):
		fmt.Println("stopped")
		_ = agent.ClearInterrupt() // let the next script run
	case err != nil:
		fmt.Println("script failed:", err)
	}
	// Planned output:
	// stopped
}

// ExampleAgent_RunJobs drains promise jobs in an embedder without an
// event loop.
func ExampleAgent_RunJobs() {
	agent, _ := js.NewAgent(js.AgentOptions{})
	realm, _ := agent.NewRealm(js.RealmOptions{})

	_, _ = realm.Eval(`globalThis.out = []; Promise.resolve(1).then(v => out.push(v))`, "p.js")
	if err := agent.RunJobs(); err != nil {
		fmt.Println(err)
		return
	}
	agent.ClearKeptObjects()

	v, _ := realm.Eval(`out.join()`, "read.js")
	s, _ := v.AsString()
	fmt.Println(s)
	// Planned output:
	// 1
}
