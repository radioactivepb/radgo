package service

import (
	"context"
	"errors"
	"slices"
	"strings"
	"testing"
)

const testSID = "S-1-5-21-1-2-3-1001"

func TestLogonTaskXML(t *testing.T) {
	c := Config{Name: "org.example.Sync", Description: `Keeps <things> & "stuff"`,
		Exec: []string{`C:\Program Files\Sync\sync.exe`}, Args: []string{"--dir", `C:\My Files\`, "a&b"}, WorkingDir: `C:\Temp`}
	x, err := logonTaskXML(&c, testSID)
	if err != nil {
		t.Fatal(err)
	}
	for _, want := range []string{
		`<Source>` + taskMarker + `</Source>`,
		`<LogonTrigger><Enabled>true</Enabled><UserId>` + testSID + `</UserId></LogonTrigger>`,
		`<LogonType>InteractiveToken</LogonType><RunLevel>LeastPrivilege</RunLevel>`,
		`<ExecutionTimeLimit>PT0S</ExecutionTimeLimit>`,
		`<StopIfGoingOnBatteries>false</StopIfGoingOnBatteries>`,
		`<Command>C:\Program Files\Sync\sync.exe</Command>`,
		`--dir &#34;C:\My Files\\&#34; a&amp;b`,
		`&lt;things&gt; &amp;`,
	} {
		if !strings.Contains(x, want) {
			t.Errorf("no %s in\n%s", want, x)
		}
	}
	// The Task Scheduler hands the XML back with a UTF-16 declaration.
	r, err := parseTaskXML(`<?xml version="1.0" encoding="UTF-16"?>` + "\r\n" + x)
	if err != nil {
		t.Fatal(err)
	}
	words := append(append([]string(nil), c.Exec...), c.Args...)
	if !r.own || !r.autoStart || !slices.Equal(r.keys, []string{taskEventKey(words)}) {
		t.Errorf("read back %+v", r)
	}
	c.Start = StartManual
	x, err = logonTaskXML(&c, testSID)
	if err != nil {
		t.Fatal(err)
	}
	if r, err = parseTaskXML(x); err != nil || r.autoStart || !r.own {
		t.Errorf("StartManual reads back %+v, %v", r, err)
	}
}

func TestParseForeignTask(t *testing.T) {
	r, err := parseTaskXML(`<?xml version="1.0" encoding="UTF-16"?><Task version="1.2" xmlns="` + taskNamespace + `">` +
		`<RegistrationInfo><Author>someone</Author><Documentation>zz</Documentation></RegistrationInfo><Triggers><LogonTrigger/></Triggers></Task>`)
	if err != nil || r.own || !r.autoStart || len(r.keys) != 0 {
		t.Errorf("foreign task reads %+v, %v", r, err)
	}
}

func TestTaskEventKey(t *testing.T) {
	a := taskEventKey([]string{`C:\Apps\Sync.exe`, "--service"})
	if b := taskEventKey([]string{`c:/apps/sync.EXE`, "--service"}); b != a {
		t.Error("the program path's case and slashes changed the key")
	}
	if b := taskEventKey([]string{`C:\Other\..\Apps\.\\Sync.exe`, "--service"}); b != a {
		t.Error("a path that is not clean changed the key")
	}
	for _, words := range [][]string{{`C:\Apps\Sync.exe`}, {`C:\Apps\Sync.exe`, "--Service"}, {`C:\Apps\Sync.exe`, "--", "service"}} {
		if taskEventKey(words) == a {
			t.Errorf("%q has the same key", words)
		}
	}
}

func TestCheckTaskConfig(t *testing.T) {
	if err := checkTaskConfig(&Config{}); err != nil {
		t.Errorf("defaults: %v", err)
	}
	for name, c := range map[string]Config{
		"Env":     {Env: []string{"A=1"}},
		"Listen":  {Listen: []Listen{{Network: "tcp", Address: ":1"}}},
		"Restart": {Restart: RestartAlways},
	} {
		if err := checkTaskConfig(&c); !errors.Is(err, ErrUnsupported) || !strings.Contains(err.Error(), name) {
			t.Errorf("%s: %v", name, err)
		}
	}
	for field, c := range map[string]Config{
		"WorkingDir": {WorkingDir: `C:\%TEMP%`},
		"Exec[0]":    {Exec: []string{`C:\$(Arg0)\x.exe`}},
		"Args[1]":    {Exec: []string{`C:\x.exe`}, Args: []string{"$", "a$(Arg0)"}},
	} {
		var ce *ConfigError
		if err := checkTaskConfig(&c); !errors.As(err, &ce) || ce.Field != field {
			t.Errorf("%s: %v", field, err)
		}
	}
	if err := checkTaskConfig(&Config{WorkingDir: `C:\$(Arg0)`}); err == nil {
		t.Error("WorkingDir with $( passed")
	}
}

func TestRunRequests(t *testing.T) {
	stop := make(chan struct{}, 1)
	reload := make(chan struct{}, 1)
	reloaded := make(chan struct{})
	o := &RunOptions{OnReload: func() { reloaded <- struct{}{} }, StopTimeout: DefaultStopTimeout}
	err := runRequests(func(ctx context.Context, n *Notifier) error {
		reload <- struct{}{}
		<-reloaded
		stop <- struct{}{}
		<-ctx.Done()
		return ctx.Err()
	}, o, &Notifier{}, nil, nil, stop, reload)
	if err != nil {
		t.Errorf("run = %v, want a clean stop", err)
	}
}

// A task replaced while its program runs keeps that program's key, so
// that Stop and Reload still reach it.
func TestLogonTaskKeepsRunningKeys(t *testing.T) {
	read := func(args []string, running ...string) []string {
		t.Helper()
		c := Config{Name: "x", Exec: []string{`C:\x.exe`}, Args: args}
		x, err := logonTaskXML(&c, testSID, running...)
		if err != nil {
			t.Fatal(err)
		}
		r, err := parseTaskXML(x)
		if err != nil {
			t.Fatal(err)
		}
		return r.keys
	}
	first := read([]string{"one"})
	second := read([]string{"two"}, first...)
	if len(second) != 2 || second[0] == first[0] || second[1] != first[0] {
		t.Errorf("after a change of arguments: %v then %v", first, second)
	}
	if again := read([]string{"two"}, second...); !slices.Equal(again, second) {
		t.Errorf("installed again: %v", again)
	}
	keys := second
	for _, a := range "abcdefghijkl" {
		keys = read([]string{string(a)}, keys...)
	}
	if len(keys) != maxTaskKeys {
		t.Errorf("%d keys", len(keys))
	}
}

// A task's older keys count only while its own program has no events: one
// may have become another service's.
func TestRunningKey(t *testing.T) {
	keys := []string{"new", "old", "older"}
	for _, tt := range []struct {
		events []string
		want   string
	}{
		{[]string{"new"}, "new"},
		{[]string{"old"}, "old"},
		{[]string{"older", "new"}, "new"},
		{[]string{"other"}, ""},
		{nil, ""},
	} {
		exists := func(event string) bool {
			return slices.ContainsFunc(tt.events, func(k string) bool { return event == stopEventName(k) })
		}
		if got := runningKey(keys, exists); got != tt.want {
			t.Errorf("events of %v: key %q, want %q", tt.events, got, tt.want)
		}
	}
}
