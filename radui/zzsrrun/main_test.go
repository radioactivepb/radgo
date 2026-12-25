package main

import (
	"regexp"
	"slices"
	"strings"
	"testing"
	"time"
)

func TestSteps(t *testing.T) {
	steps, err := parse(stepsText)
	if err != nil || len(steps) != 25 {
		t.Fatal(len(steps), err)
	}
	for _, s := range steps {
		if _, err := regexp.Compile("(?i)" + s.want); err != nil {
			t.Error(err)
		}
	}
	for i, said := range map[int]string{0: "Save file, button", 2: "checked", 11: "hidden", 19: "The answer is forty two."} {
		if ok, _ := regexp.MatchString("(?i)"+steps[i].want, said); ok == steps[i].not {
			t.Error(i, said)
		}
	}
	if ok, _ := regexp.MatchString("(?i)"+steps[11].want, "z"); !ok {
		t.Error("a password letter is not noticed")
	}
}

func TestRuns(t *testing.T) {
	rs, err := runs(false)
	var got []string
	for _, r := range rs {
		got = append(got, r.label+"/"+r.mode+"/"+r.try)
		if len(r.steps) != 9 {
			t.Error(r.label, len(r.steps))
		}
		for _, s := range r.steps {
			if s.want != "" || s.wait != 3*time.Second {
				t.Errorf("%+v", s)
			}
		}
	}
	if want := "native/native/ radgo base/probe/ radgo sel/probe/sel radgo focus/probe/focus radgo lct/probe/lct"; err != nil || strings.Join(got, " ") != want {
		t.Error(got, err)
	}
	old, err := runs(true)
	if err != nil || len(old) != 2 || len(old[0].steps)+len(old[1].steps) != 25 || old[1].steps[0].n != len(old[0].steps)+1 {
		t.Error(old, err)
	}
}

func TestChildEnv(t *testing.T) {
	env := []string{"=C:=C:\\x", "A=1", "Radgo_Try=sel"}
	if got := childEnv(env, ""); !slices.Equal(got, env[:2]) {
		t.Error(got)
	}
	if got := childEnv(env, "lct"); !slices.Equal(got, []string{env[0], env[1], "RADGO_TRY=lct"}) {
		t.Error(got)
	}
}
