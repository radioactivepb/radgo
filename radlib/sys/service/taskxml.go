package service

import (
	"crypto/sha256"
	"encoding/hex"
	"encoding/xml"
	"errors"
	"path"
	"slices"
	"strconv"
	"strings"
)

// A User scope service on Windows is a task of the Task Scheduler with a
// logon trigger. This file builds and reads its XML, and builds on every
// platform so that it is tested everywhere.

// taskMarker is the task's RegistrationInfo/Source. Install and Uninstall
// change only tasks that carry it.
const taskMarker = "radgo sys/service (git.radon.win/radon/radgo/radlib/sys/service)"

// taskKeyPrefix precedes the event keys in RegistrationInfo/Documentation.
const taskKeyPrefix = "urn:radgo:service:"

// maxTaskKeys bounds the keys a task carries: its own and those of the
// registrations it replaced while the program ran.
const maxTaskKeys = 8

const taskNamespace = "http://schemas.microsoft.com/windows/2004/02/mit/task"

type taskDef struct {
	XMLName          xml.Name        `xml:"Task"`
	Version          string          `xml:"version,attr"`
	Namespace        string          `xml:"xmlns,attr,omitempty"`
	RegistrationInfo taskInfo        `xml:"RegistrationInfo"`
	Triggers         taskTriggers    `xml:"Triggers"`
	Principals       []taskPrincipal `xml:"Principals>Principal"`
	Settings         taskSettings    `xml:"Settings"`
	Actions          taskActions     `xml:"Actions"`
}

type taskInfo struct {
	Source      string `xml:"Source,omitempty"`
	Description string `xml:"Description,omitempty"`
	// Documentation is free text to the Task Scheduler, meant for a URI:
	// here taskKeyPrefix and the keys, separated by commas, of the events
	// that ask the running program to stop or reload. (The task's Data
	// element takes only an XML element, not text.)
	Documentation string `xml:"Documentation,omitempty"`
}

type taskTriggers struct {
	Logon []taskLogon `xml:"LogonTrigger"`
}

type taskLogon struct {
	Enabled string `xml:"Enabled,omitempty"` // empty means true
	UserID  string `xml:"UserId,omitempty"`
}

type taskPrincipal struct {
	ID        string `xml:"id,attr"`
	UserID    string `xml:"UserId"`
	LogonType string `xml:"LogonType"`
	RunLevel  string `xml:"RunLevel"`
}

type taskSettings struct {
	MultipleInstancesPolicy    string `xml:"MultipleInstancesPolicy"`
	DisallowStartIfOnBatteries bool   `xml:"DisallowStartIfOnBatteries"`
	StopIfGoingOnBatteries     bool   `xml:"StopIfGoingOnBatteries"`
	AllowHardTerminate         bool   `xml:"AllowHardTerminate"`
	AllowStartOnDemand         bool   `xml:"AllowStartOnDemand"`
	Enabled                    string `xml:"Enabled,omitempty"`
	// ExecutionTimeLimit PT0S is no limit; the default ends a task after
	// three days.
	ExecutionTimeLimit string `xml:"ExecutionTimeLimit"`
	// Priority 4 to 6 is the normal priority class; the default of 7 is
	// below normal.
	Priority int `xml:"Priority"`
}

type taskActions struct {
	Context string     `xml:"Context,attr,omitempty"`
	Exec    []taskExec `xml:"Exec"`
}

type taskExec struct {
	Command          string `xml:"Command"`
	Arguments        string `xml:"Arguments,omitempty"`
	WorkingDirectory string `xml:"WorkingDirectory,omitempty"`
}

// checkTaskConfig refuses what a logon task cannot do.
func checkTaskConfig(c *Config) error {
	switch {
	case len(c.Env) > 0:
		return errTaskField("Env: a logon task cannot set environment variables")
	case len(c.Listen) > 0:
		return errTaskField("Listen is for systemd and launchd")
	case c.Restart == RestartAlways:
		return errTaskField("Restart: a logon task is not restarted")
	}
	if strings.ContainsRune(c.WorkingDir, '%') {
		return cfgErr("WorkingDir", "holds a '%', which the Task Scheduler would expand")
	}
	// $(Arg0) and the like stand for the parameters of a run. validate
	// refuses '%' in Exec and Args.
	const vars = "holds \"$(\", which the Task Scheduler would expand"
	if strings.Contains(c.WorkingDir, "$(") {
		return cfgErr("WorkingDir", vars)
	}
	for i, w := range c.Exec {
		if strings.Contains(w, "$(") {
			return cfgErr("Exec["+strconv.Itoa(i)+"]", vars)
		}
	}
	for i, w := range c.Args {
		if strings.Contains(w, "$(") {
			return cfgErr("Args["+strconv.Itoa(i)+"]", vars)
		}
	}
	return nil
}

func errTaskField(what string) error {
	return &taskFieldError{what}
}

type taskFieldError struct{ what string }

func (e *taskFieldError) Error() string {
	return "service: not supported for a User service on Windows: Config." + e.what
}

func (e *taskFieldError) Unwrap() error { return ErrUnsupported }

// taskName is the task's name in the root folder. Tasks of all users share
// that folder, so the user's SID keeps two users' tasks apart.
func taskName(name, sid string) string { return name + "-" + sid }

// taskEventKey names the events of the program started with words (its
// path, then its arguments). Run works out the same key from its own, for
// which Windows gives the path in full: without "." or "..".
func taskEventKey(words []string) string {
	s := strings.ToLower(path.Clean(strings.ReplaceAll(words[0], `\`, "/")))
	for _, w := range words[1:] {
		s += "\x00" + w
	}
	h := sha256.Sum256([]byte(s))
	return hex.EncodeToString(h[:16])
}

// runningKey returns the first of a task's keys whose stop event exists, or
// "". The newest key comes first. The others are signalled only without it:
// they may be out of date, and by now name another service's program.
func runningKey(keys []string, exists func(event string) bool) string {
	for _, k := range keys {
		if exists(stopEventName(k)) {
			return k
		}
	}
	return ""
}

// The events through which Stop and Reload reach Run. Local names are per
// logon session, and an event made without a security descriptor opens
// only to its user, the system and (from an elevated program)
// administrators: other users cannot signal it. A call from another
// session of the same user does not reach it either.
func stopEventName(key string) string   { return `Local\radgo-service-stop-` + key }
func reloadEventName(key string) string { return `Local\radgo-service-reload-` + key }

// logonTaskXML is the definition of c's task for the user sid. c has
// passed validate and checkTaskConfig. running holds the keys of the task
// this one replaces while its program runs: that program listens under
// the path and arguments it was started with, not the new ones.
func logonTaskXML(c *Config, sid string, running ...string) (string, error) {
	words := append(append([]string(nil), c.Exec...), c.Args...)
	var args []string
	for _, w := range words[1:] {
		args = append(args, escapeArg(w))
	}
	keys := []string{taskEventKey(words)}
	for _, k := range running {
		if len(keys) < maxTaskKeys && !slices.Contains(keys, k) {
			keys = append(keys, k)
		}
	}
	t := taskDef{
		Version:          "1.2",
		Namespace:        taskNamespace,
		RegistrationInfo: taskInfo{Source: taskMarker, Description: c.Description, Documentation: taskKeyPrefix + strings.Join(keys, ",")},
		Principals:       []taskPrincipal{{ID: "Author", UserID: sid, LogonType: "InteractiveToken", RunLevel: "LeastPrivilege"}},
		Settings: taskSettings{
			MultipleInstancesPolicy: "IgnoreNew",
			AllowHardTerminate:      true,
			AllowStartOnDemand:      true,
			Enabled:                 "true",
			ExecutionTimeLimit:      "PT0S",
			Priority:                5,
		},
		Actions: taskActions{Context: "Author", Exec: []taskExec{{
			Command:          words[0],
			Arguments:        strings.Join(args, " "),
			WorkingDirectory: c.WorkingDir,
		}}},
	}
	if c.Start == StartAuto {
		t.Triggers.Logon = []taskLogon{{Enabled: "true", UserID: sid}}
	}
	b, err := xml.Marshal(t)
	if err != nil {
		return "", err
	}
	// The text goes to the Task Scheduler as UTF-16, so it declares no
	// encoding.
	return string(b), nil
}

// readTask is what a registered task's XML says.
type readTask struct {
	own       bool     // written by this package
	autoStart bool     // has an enabled logon trigger
	keys      []string // of the stop and reload events
}

func parseTaskXML(s string) (readTask, error) {
	// The Task Scheduler declares UTF-16, which describes the string it
	// came from, not the UTF-8 it has become here.
	if i := strings.Index(s, "?>"); strings.HasPrefix(s, "<?xml") && i >= 0 {
		s = s[i+2:]
	}
	var t taskDef
	if err := xml.Unmarshal([]byte(s), &t); err != nil {
		return readTask{}, errors.New("service: reading the task: " + err.Error())
	}
	r := readTask{own: t.RegistrationInfo.Source == taskMarker}
	for _, l := range t.Triggers.Logon {
		if l.Enabled != "false" {
			r.autoStart = true
		}
	}
	if list, ok := strings.CutPrefix(t.RegistrationInfo.Documentation, taskKeyPrefix); ok {
		for _, key := range strings.Split(list, ",") {
			if k, err := hex.DecodeString(key); err == nil && len(k) == 16 && len(r.keys) < maxTaskKeys {
				r.keys = append(r.keys, key)
			}
		}
	}
	return r, nil
}
