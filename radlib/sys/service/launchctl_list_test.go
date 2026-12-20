package service

import (
	"strings"
	"testing"
)

const listRunning = `{
	"StandardOutPath" = "/Users/u/Library/Logs/org.radgo.qasvc.log";
	"LimitLoadToSessionType" = "Aqua";
	"StandardErrorPath" = "/Users/u/Library/Logs/org.radgo.qasvc.log";
	"Label" = "org.radgo.qasvc";
	"OnDemand" = false;
	"LastExitStatus" = 768;
	"PID" = 4321;
	"Program" = "/Users/u/qasvc";
	"ProgramArguments" = (
		"/Users/u/qasvc";
		"run";
		"\"PID\" = 1;";
	);
	"MachServices" = {
		"PID" = 7;
	};
};
`

func TestParseLaunchctlList(t *testing.T) {
	l, err := parseLaunchctlList([]byte(listRunning))
	if err != nil || l != (launchctlList{PID: 4321, HasPID: true, LastExit: 768, HasLastExit: true}) {
		t.Fatalf("parse = %+v, %v", l, err)
	}
	stopped := strings.Replace(listRunning, "\t\"PID\" = 4321;\n", "", 1)
	l, err = parseLaunchctlList([]byte(stopped))
	if err != nil || l.HasPID || l.LastExit != 768 {
		t.Fatalf("parse stopped = %+v, %v", l, err)
	}
	for _, bad := range []string{"{", "}", `{ "a" = "unterminated; };`, strings.Repeat("{", 70) + strings.Repeat("}", 70), strings.Repeat(" ", maxLaunchctlList+1)} {
		if _, err := parseLaunchctlList([]byte(bad)); err == nil {
			t.Errorf("parse(%.20q) = nil error", bad)
		}
	}
}

func FuzzParseLaunchctlList(f *testing.F) {
	f.Add([]byte(listRunning))
	f.Add([]byte(`{ "PID" = 1; };`))
	f.Fuzz(func(t *testing.T, b []byte) {
		l, err := parseLaunchctlList(b)
		if err == nil && l.HasPID && !strings.Contains(string(b), "PID") {
			t.Fatal("PID from nowhere")
		}
	})
}

func TestPrintedPath(t *testing.T) {
	out := "system/org.example.SyncD = {\n\tactive count = 1\n\tpath = /Library/LaunchDaemons/org.example.SyncD.plist\n\tendpoints = {\n\t\tpath = /elsewhere\n\t}\n}\n"
	if got := printedPath(out); got != "/Library/LaunchDaemons/org.example.SyncD.plist" {
		t.Errorf("printedPath = %q", got)
	}
	if got := printedPath("x = {\n\t\tpath = /nested\n}\n"); got != "" {
		t.Errorf("printedPath of nested only = %q", got)
	}
}
